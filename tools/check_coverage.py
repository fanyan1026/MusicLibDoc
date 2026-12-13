#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Go 覆盖率不倒退门禁：按包 ratchet，只拦「比基线更低」，不追求绝对阈值。

口径：`go test ./... -coverprofile` 的 profile 只统计「包内自测」覆盖，
跨包调用不算（core 里很多函数显示 0%，其实被 httpapi 大量调用）。
所以这里不设统一阈值，而是给每个包记一条基线，避免有人顺手删断言。

用法：
    go test ./... -coverprofile=coverage.out
    python3 tools/check_coverage.py coverage.out          # 校验
    python3 tools/check_coverage.py coverage.out --write  # 测试增加后刷新基线

新增包只提示、不拦截；基线里的包在本次 profile 里消失则视为失败
（要么包被删了，要么测试被删了，两种情况都该人工确认后 --write）。
"""

import argparse
import json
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
# node_modules 里的 Go 代码（flatted 自带的替换实现）不属于本仓库，不纳入门禁。
EXCLUDED_PARTS = ("node_modules",)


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


def read_profile(path: Path, module: str) -> dict:
    """解析 profile，按包聚合 (covered, total) 语句数。

    行格式：<file>:<startLine>.<startCol>,<endLine>.<endCol> <numStmts> <count>
    """
    if not path.is_file():
        print(f"找不到覆盖率文件：{path}", file=sys.stderr)
        print("先运行：go test ./... -coverprofile=coverage.out", file=sys.stderr)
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
        if any(part in loc for part in EXCLUDED_PARTS):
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
    }


def write_baseline(packages: dict, tolerance: float) -> None:
    payload = {
        "tolerance": tolerance,
        "packages": {
            pkg: round(percent(c, t), 2)
            for pkg, (c, t) in sorted(packages.items())
        },
    }
    BASELINE.write_text(json.dumps(payload, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print(f"已写入基线：{BASELINE}（{len(payload['packages'])} 个包，容差 {tolerance}）")


def main() -> int:
    parser = argparse.ArgumentParser(description="Go 覆盖率不倒退门禁")
    parser.add_argument("profile", nargs="?", default="coverage.out",
                        help="go test -coverprofile 生成的文件，默认 coverage.out")
    parser.add_argument("--write", action="store_true", help="按当前 profile 重新生成基线")
    args = parser.parse_args()

    module = module_path()
    packages = read_profile(Path(args.profile), module)

    baseline = {"tolerance": DEFAULT_TOLERANCE, "packages": {}}
    if BASELINE.is_file():
        baseline = load_baseline()

    if args.write:
        write_baseline(packages, baseline["tolerance"])
        return 0

    tolerance = baseline["tolerance"]
    floors = baseline["packages"]
    failures = []
    rows = []

    for pkg, (covered, total) in packages.items():
        actual = percent(covered, total)
        floor = floors.get(pkg)
        if floor is None:
            rows.append((actual, pkg, covered, total, None))
            continue
        if actual + tolerance < floor:
            failures.append(
                f"{pkg} 覆盖率 {actual:.1f}% 低于基线 {floor:.1f}%（容差 {tolerance}%，多为删了断言或漏跑测试）")
        rows.append((actual, pkg, covered, total, floor))

    for pkg, floor in sorted(floors.items()):
        if pkg not in packages:
            failures.append(
                f"{pkg} 在基线里（{floor:.1f}%）但本次 profile 没有它的测试覆盖：包或测试被删了？")

    rows.sort(key=lambda r: (r[0], r[1]))
    for actual, pkg, covered, total, floor in rows:
        note = "" if floor is not None else "  [新增包，未入基线，确认后用 --write 收编]"
        print(f"{pkg:<42} {actual:6.1f}%  ({covered}/{total}){note}")

    if failures:
        print("", file=sys.stderr)
        for f in failures:
            print(f"FAIL: {f}", file=sys.stderr)
        print("如确属重构导致的分母变化，确认无误后运行 --write 刷新基线。", file=sys.stderr)
        return 1

    print(f"\n覆盖率门禁通过：{len(packages)} 个包均不低于基线（容差 {tolerance}%）")
    return 0


if __name__ == "__main__":
    sys.exit(main())
