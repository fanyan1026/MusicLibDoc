#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""跑 Go 全量测试并生成覆盖率报告（一条命令，Windows/POSIX 都可用）。

为什么不是直接在 npm script 里写 `go test ... $(go list ... | grep -v node_modules)`：
Windows 上 npm 用 cmd.exe，没有 `$( )` 也没有 grep，同一条命令写不通用。这里用
Python 拼参数，`npm run check:go` 与 CI 的 bash 版本行为一致。

包列表固定取 `./cmd/... ./internal/...`：node_modules 里的 Go 代码（flatted 自带的
替换实现）不属于本仓库，用 `./...` 会把它拉进来并让 `go test` 卡住。EXCLUDED_PARTS
只是兜底，防止以后有人把 go.mod 目录下别的东西挂进这两棵树。

用法：
    python tools/run_go_coverage.py            # 跑测试 + 覆盖率报告（默认只提示，不阻塞）
    python tools/run_go_coverage.py --strict   # 覆盖率低于基线时失败（发版前复核）
    python tools/run_go_coverage.py --write    # 顺便刷新基线（默认只降不升，跨环境取小）
    python tools/run_go_coverage.py --write --raise-floors  # 允许上调基线（如 CI 有 ffmpeg）
"""
from __future__ import annotations

import subprocess
import sys
from pathlib import Path

for _stream in (sys.stdout, sys.stderr):
    try:
        _stream.reconfigure(encoding="utf-8")
    except (AttributeError, ValueError):
        pass

ROOT = Path(__file__).resolve().parent.parent
PROFILE = ROOT / "coverage.out"
EXCLUDED_PARTS = ("node_modules",)


def go_list() -> list[str]:
    # 只列本仓库的包：`go list ./...` 会把 webapp/node_modules 里第三方自带的
    # Go 代码（flatted 的 pkg/flatted）也算进来，那不是我们的代码。
    out = subprocess.run(["go", "list", "./cmd/...", "./internal/..."], cwd=ROOT, capture_output=True,
                         text=True, check=True).stdout
    pkgs = [line.strip() for line in out.splitlines() if line.strip()]
    kept = [p for p in pkgs if not any(part in p.split("/") for part in EXCLUDED_PARTS)]
    if not kept:
        raise SystemExit("go list 没返回任何包，检查 go.mod / 目录结构")
    return kept


def main() -> int:
    allowed = {"--targets", "--write", "--strict", "--raise-floors"}
    unknown = [a for a in sys.argv[1:] if a not in allowed]
    if unknown:
        print(f"未知参数：{' '.join(unknown)}（可用：--targets / --strict / --write / --raise-floors）", file=sys.stderr)
        return 2
    if "--write" in sys.argv and "--strict" in sys.argv:
        print("--write 与 --strict 不能同时使用", file=sys.stderr)
        return 2
    if "--raise-floors" in sys.argv and "--write" not in sys.argv:
        print("--raise-floors 只能与 --write 一起使用", file=sys.stderr)
        return 2
    pkgs = go_list()
    print(f"go test：{len(pkgs)} 个包（已排除 {EXCLUDED_PARTS[0]}）")
    rc = subprocess.run(["go", "test", "-count=1", f"-coverprofile={PROFILE}", *pkgs],
                        cwd=ROOT).returncode
    if rc != 0:
        print("测试失败，先修测试再看覆盖率", file=sys.stderr)
        return rc

    args = [sys.executable, str(ROOT / "tools" / "check_coverage.py"), str(PROFILE), "--targets"]
    if "--write" in sys.argv:
        args.append("--write")
        if "--raise-floors" in sys.argv:
            args.append("--raise-floors")
    elif "--strict" in sys.argv:
        # 日常跑测试默认只报告覆盖率变化；发版前用 --strict 复核。
        args.append("--strict")
    return subprocess.run(args, cwd=ROOT).returncode


if __name__ == "__main__":
    sys.exit(main())
