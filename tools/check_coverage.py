#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Go 覆盖率预算：按包 ratchet，报告「比基线更低」，默认只提示，不追求绝对阈值。

口径：`go test ./cmd/... ./internal/... -coverprofile` 的 profile 只统计「包内自测」覆盖，
跨包调用不算（core 里很多函数显示 0%，其实被 httpapi 大量调用）。
所以这里不设统一阈值，而是给每个包记一条基线，避免有人顺手删断言。

用法：
    go test ./cmd/... ./internal/... -coverprofile=coverage.out
    python3 tools/check_coverage.py coverage.out                    # 报告（默认只提示，不阻塞）
    python3 tools/check_coverage.py coverage.out --strict           # 严格校验（发版前复核）
    python3 tools/check_coverage.py coverage.out --write            # 基线只降不升（跨环境取更保守值）
    python3 tools/check_coverage.py coverage.out --write --raise-floors  # 确认要上调时
    python3 tools/check_coverage.py coverage.out --baseline-diff origin/main  # 打印基线下降摘要

新增包不能「零测试进主干」：有非测试 .go 却完全没进 profile（没有任何测试文件）
始终失败；新包覆盖率不足 NEW_PACKAGE_MIN 默认只提示，--strict 下失败。
纯常量包在 NO_TEST_PACKAGES 里白名单说明。
基线里的包在本次 profile 里消失则视为失败（要么包被删了，要么测试被删了，
两种情况都该人工确认后 --write）。

跨环境：同一份代码在 Windows 本机和 Linux CI 上跑出的数字会不同，因为部分用例依赖
可选外部工具（`internal/cue`、`internal/lossless` 需要 ffmpeg，缺了就 skip，覆盖率会
低一截；有 ffmpeg 的实测值见 baseline 的 targets）。
所以基线按「各环境最小值」维护：CI 偏高照常通过，本机偏低也能提前发现。

floor 与 target 分工：`packages` 是跨环境最小值，负责报告倒退；
`targets` 是「我想锁住的数字」，只告警不阻塞（加了 --targets 才校验）。
本机明显高于 floor 的包先记 target，等 CI 也稳定到同一水平再手工改成正式 floor，
不要拿 --raise-floors 把本机数字一次性推给所有包。

环境本身变了（比如给 CI 装了 ffmpeg）要重建基线：删掉 tools/coverage_baseline.json，
再分别用有/无 ffmpeg 的 profile 各跑一次 --write（顺序无关，每次都取更小值），
有 ffmpeg 的数字另外记进 targets。
"""

import argparse
import json
import subprocess
import sys
from pathlib import Path

for _stream in (sys.stdout, sys.stderr):
    try:
        _stream.reconfigure(encoding="utf-8")
    except (AttributeError, ValueError):
        pass

ROOT = Path(__file__).resolve().parent.parent
BASELINE = ROOT / "tools" / "coverage_baseline.json"
DEFAULT_TOLERANCE = 0.5
# 新包（profile 里有、基线里没有）的最低覆盖率。ratchet 只拦「比基线更低」，
# 不设这条的话，新拆出来的包删掉全部断言也能通过。
NEW_PACKAGE_MIN = 40.0
# 重点包硬门槛：不套 tolerance，直接按包级实际覆盖率判定（--strict 下失败）。
# internal/store/repo 承担 schema 迁移、FTS、损坏恢复与分页缓存，本轮从 76% 起步，
# 后续补测试提高实测值后再逐步上调这里，避免整体覆盖率掩盖该包倒退。
PACKAGE_HARD_FLOORS = {
    "internal/store/repo": 76.0,
}
# 纯常量包：没有可执行语句，写测试没有意义。
NO_TEST_PACKAGES = {"internal/envkeys", "internal/model/presence"}
# node_modules 里的 Go 代码（flatted 自带的替换实现）不属于本仓库，不纳入门禁；
# tmp/ 是本机临时草稿目录（.gitignore 里已忽略，CI 上根本不存在），
# 里面的探针包没有测试，放进门禁只会让本机跑出「CI 不会出现的失败」。
EXCLUDED_PARTS = ("node_modules", "tmp")


def module_path() -> str:
    gomod = ROOT / "go.mod"
    if not gomod.is_file():
        return ""
    for line in gomod.read_text(encoding="utf-8").splitlines():
        if line.startswith("module "):
            return line.split(None, 1)[1].strip()
    return ""


def package_of(file_path: str, module: str) -> str:
    """把 profile 里的文件路径归到包：<module>/internal/core/x.go -> internal/core。"""
    if module and file_path.startswith(module + "/"):
        file_path = file_path[len(module) + 1:]
    if "/" not in file_path:
        return "."
    return file_path.rsplit("/", 1)[0]


def source_packages() -> set:
    """仓库里所有含非测试 .go 文件的包目录，用来发现「一个测试文件都没有」的包。

    profile 只记录跑过测试的包：没有 _test.go 的包不会出现在里面，
    单看 profile 会把它当成「不存在这个包」，等于默认放行。
    """
    out = set()
    for path in ROOT.rglob("*.go"):
        if path.name.endswith("_test.go"):
            continue
        rel = path.relative_to(ROOT).as_posix()
        if any(part in rel.split("/") for part in EXCLUDED_PARTS):
            continue
        out.add(rel.rsplit("/", 1)[0] if "/" in rel else ".")
    return out


def read_profile(path: Path, module: str) -> dict:
    """解析 profile，按包聚合 (covered, total) 语句数。

    行格式：<file>:<startLine>.<startCol>,<endLine>.<endCol> <numStmts> <count>
    """
    if not path.is_file():
        print(f"找不到覆盖率文件：{path}", file=sys.stderr)
        print("先运行：go test ./cmd/... ./internal/... -coverprofile=coverage.out", file=sys.stderr)
        raise SystemExit(1)

    packages = {}
    for raw in path.read_text(encoding="utf-8").splitlines():
        line = raw.strip()
        if not line or line.startswith("mode:"):
            continue
        try:
            loc, stmts, count = line.rsplit(None, 2)
            stmts, count = int(stmts), int(count)
        except ValueError:
            print(f"无法解析覆盖率行：{raw}", file=sys.stderr)
            raise SystemExit(1)
        # 按路径段匹配，不能对整行做子串匹配：路径里含 tmp 字样的正常文件会被误排除。
        if any(part in loc.replace("\\", "/").split("/") for part in EXCLUDED_PARTS):
            continue
        pkg = package_of(loc.rsplit(":", 1)[0], module)
        covered, total = packages.get(pkg, (0, 0))
        packages[pkg] = (covered + (stmts if count > 0 else 0), total + stmts)

    if not packages:
        print("覆盖率文件里没有任何语句记录，go test 可能没真正跑测试", file=sys.stderr)
        raise SystemExit(1)
    return packages


def percent(covered: int, total: int) -> float:
    return 100.0 * covered / total if total else 0.0


def load_baseline() -> dict:
    if not BASELINE.is_file():
        print(f"缺少基线文件 {BASELINE}，先运行：python tools/check_coverage.py coverage.out --write",
              file=sys.stderr)
        raise SystemExit(1)
    # utf-8-sig：手工用 PowerShell 改过基线时会被写上 BOM，别让它变成崩溃。
    data = json.loads(BASELINE.read_text(encoding="utf-8-sig"))
    return {
        "tolerance": float(data.get("tolerance", DEFAULT_TOLERANCE)),
        "packages": {str(k): float(v) for k, v in (data.get("packages") or {}).items()},
        "targets": {str(k): float(v) for k, v in (data.get("targets") or {}).items()},
    }


def write_baseline(packages: dict, tolerance: float, previous: dict, raise_floors: bool,
                   targets: dict) -> None:
    """默认只降不升：基线取「观察到的各环境最小值」。

    ffmpeg 相关用例（internal/cue、internal/lossless）在缺 ffmpeg 的机器上会 skip，
    覆盖率明显更低；如果拿带 ffmpeg 的数字覆盖 floor，无 ffmpeg 的机器就会一直红。
    反过来只取低值也安全：有 ffmpeg 的环境高于 floor 时照常通过，带 ffmpeg 的目标
    记在 targets 里只告警。确实需要上调 floor 时加 --raise-floors。
    """
    merged = {}
    changes = []
    for pkg, (covered, total) in packages.items():
        measured = round(percent(covered, total), 2)
        old = previous.get(pkg)
        if old is None:
            changes.append(f"  + {pkg}: {measured:.2f}%")
            merged[pkg] = measured
        elif raise_floors:
            if abs(old - measured) >= 0.01:
                changes.append(f"  ~ {pkg}: {old:.2f}% -> {measured:.2f}%")
            merged[pkg] = measured
        else:
            if measured < old - 0.01:
                changes.append(f"  ~ {pkg}: {old:.2f}% -> {measured:.2f}%")
            merged[pkg] = min(old, measured)

    dropped = sorted(set(previous) - set(packages))
    for pkg in dropped:
        changes.append(f"  - {pkg}: 已从基线移除（本次 profile 里没有这个包）")

    payload = {"tolerance": tolerance, "packages": dict(sorted(merged.items()))}
    if targets:
        # --write 不能把 target 抹掉：它是「想锁住的数字」，只由人工维护。
        payload["targets"] = dict(sorted(targets.items()))
    BASELINE.write_text(json.dumps(payload, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print(f"已写入基线：{BASELINE}（{len(payload['packages'])} 个包，容差 {tolerance}）")
    if changes:
        print("基线变化：")
        print("\n".join(changes))
    else:
        print("基线无变化（默认只降不升，跨环境取更保守值）")


def load_baseline_from_git(rev: str) -> dict | None:
    """从指定 git 修订读取基线里的 packages，失败返回 None（只提示不阻断）。"""
    try:
        raw = subprocess.check_output(
            ["git", "show", f"{rev}:tools/coverage_baseline.json"],
            cwd=ROOT, stderr=subprocess.DEVNULL)
    except (OSError, subprocess.CalledProcessError) as exc:
        print(f"提示：无法读取基线对比版本 {rev} 的 tools/coverage_baseline.json，跳过下降摘要：{exc}",
              file=sys.stderr)
        return None
    try:
        data = json.loads(raw.decode("utf-8-sig"))
        return {str(k): float(v) for k, v in (data.get("packages") or {}).items()}
    except (UnicodeDecodeError, ValueError, TypeError) as exc:
        print(f"提示：基线对比版本 {rev} 的 tools/coverage_baseline.json 无法解析，跳过下降摘要：{exc}",
              file=sys.stderr)
        return None


def print_baseline_drop_summary(rev: str, current: dict) -> None:
    """单人仓库也需要一眼看到基线被下调了哪些包；这里只打印，不改退出码。"""
    old = load_baseline_from_git(rev)
    if old is None:
        return
    drops = [(pkg, old[pkg], current[pkg]) for pkg in sorted(old)
             if pkg in current and current[pkg] < old[pkg] - 0.01]
    removed = sorted(set(old) - set(current))
    short = rev[:12]
    if not drops and not removed:
        print(f"基线下降摘要（相对 {short}）：无下降")
        return
    print(f"基线下降摘要（相对 {short}，请在 review 时确认）：")
    for pkg, before, after in drops:
        print(f"  - {pkg}: {before:.2f}% -> {after:.2f}%")
    for pkg in removed:
        print(f"  - {pkg}: 已从基线移除（原 {old[pkg]:.2f}%）")


def main() -> int:
    parser = argparse.ArgumentParser(description="Go 覆盖率不倒退门禁")
    parser.add_argument("profile", nargs="?", default="coverage.out",
                        help="go test -coverprofile 生成的文件，默认 coverage.out")
    parser.add_argument("--write", action="store_true", help="按当前 profile 更新基线（默认只降不升）")
    parser.add_argument("--raise-floors", action="store_true",
                        help="配合 --write：允许上调基线，不做跨环境取小")
    parser.add_argument("--targets", action="store_true",
                        help="额外校验 targets（只告警，不影响退出码）")
    parser.add_argument("--strict", action="store_true",
                        help="覆盖率低于基线时失败；发版前复核用")
    parser.add_argument("--advisory", action="store_true",
                        help="兼容旧参数：默认即只提示，不阻塞")
    parser.add_argument("--baseline-diff", default="", metavar="REV",
                        help="对比指定 git 修订的 tools/coverage_baseline.json，打印基线下降摘要（不改变退出码）")
    args = parser.parse_args()
    advisory = not args.strict

    module = module_path()
    packages = read_profile(Path(args.profile), module)

    baseline = {"tolerance": DEFAULT_TOLERANCE, "packages": {}, "targets": {}}
    if BASELINE.is_file():
        baseline = load_baseline()

    if args.baseline_diff:
        print_baseline_drop_summary(args.baseline_diff, baseline["packages"])

    if args.write:
        write_baseline(packages, baseline["tolerance"], baseline["packages"],
                       args.raise_floors, baseline["targets"])
        return 0

    tolerance = baseline["tolerance"]
    floors = baseline["packages"]
    hard_failures = []
    budget_failures = []
    rows = []

    for pkg, (covered, total) in packages.items():
        actual = percent(covered, total)
        floor = floors.get(pkg)
        if floor is None:
            rows.append((actual, pkg, covered, total, None))
            if actual < NEW_PACKAGE_MIN:
                budget_failures.append(
                    f"{pkg} 是新包但覆盖率只有 {actual:.1f}%（新包下限 {NEW_PACKAGE_MIN:.0f}%）："
                    f"补测试后再 --write 收编，别让零测试的包绕过 ratchet")
            continue
        if actual + tolerance < floor:
            budget_failures.append(
                f"{pkg} 覆盖率 {actual:.1f}% 低于基线 {floor:.1f}%（容差 {tolerance}%，多为删了断言或漏跑测试）")
        rows.append((actual, pkg, covered, total, floor))

    for pkg, hard_floor in sorted(PACKAGE_HARD_FLOORS.items()):
        stat = packages.get(pkg)
        if stat is None:
            continue
        actual = percent(*stat)
        if actual < hard_floor:
            budget_failures.append(
                f"{pkg} 重点包覆盖率 {actual:.2f}% 低于包级硬门槛 {hard_floor:.1f}%"
                f"（不套容差；请补高风险分支测试或经确认后调整门槛）")

    for pkg, floor in sorted(floors.items()):
        if pkg not in packages:
            hard_failures.append(
                f"{pkg} 在基线里（{floor:.1f}%）但本次 profile 没有它的测试覆盖：包或测试被删了？")

    for pkg in sorted(source_packages() - set(packages) - NO_TEST_PACKAGES):
        hard_failures.append(
            f"{pkg} 有 Go 源码但本次 profile 里没有任何覆盖记录（没有任何测试文件）："
            f"补测试，或确认是纯常量包后加入 tools/check_coverage.py 的 NO_TEST_PACKAGES")

    rows.sort(key=lambda r: (r[0], r[1]))
    for actual, pkg, covered, total, floor in rows:
        note = "" if floor is not None else "  [新增包，已过下限，确认后用 --write 收编]"
        print(f"{pkg:<42} {actual:6.1f}%  ({covered}/{total}){note}")

    if args.targets:
        actual_of = {pkg: actual for actual, pkg, _, _, _ in rows}
        for pkg, target in sorted(baseline["targets"].items()):
            actual = actual_of.get(pkg)
            if actual is not None and actual < target:
                print(f"提示：{pkg} 覆盖率 {actual:.1f}% 低于 target {target:.1f}%"
                      f"（只告警：floor 是跨环境最小值，target 等 CI 稳定后再转正）",
                      file=sys.stderr)

    if budget_failures:
        print("", file=sys.stderr)
        label = "提示" if advisory else "FAIL"
        for f in budget_failures:
            print(f"{label}: {f}", file=sys.stderr)
        print("如确属重构导致的分母变化，确认无误后运行 --write 刷新基线。", file=sys.stderr)
        if advisory:
            print("覆盖率预算：以上为提示，不阻塞；发版前用 --strict 复核。", file=sys.stderr)

    if hard_failures:
        print("", file=sys.stderr)
        for f in hard_failures:
            print(f"FAIL: {f}", file=sys.stderr)
        print("零测试包或基线包消失不是覆盖率波动，必须补测试或 --write 确认。", file=sys.stderr)
        return 1

    if budget_failures:
        if advisory:
            print(f"\n覆盖率报告完成：{len(packages)} 个包，{len(budget_failures)} 项预算提示（不阻塞）")
            return 0
        return 1

    print(f"\n覆盖率检查通过：{len(packages)} 个包均不低于基线（容差 {tolerance}%）")
    return 0


if __name__ == "__main__":
    sys.exit(main())
