#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""模块依赖门禁：每个包声明层级，只允许依赖同层或更低层。

规则来自 docs/ARCHITECTURE.md 的分层约定。新包不声明层、依赖更高层都会失败；
先调整设计或补声明，不要用业务分支绕过。
"""

from __future__ import annotations

import subprocess
import sys

MODULE = "github.com/fanyan1026/MusicLibDoc/"

# 包只能依赖同层或更低层；同层允许（Go 编译器仍会拒绝环）。
# 新包必须在这里声明层，否则门禁失败；不要用“以后可能复用”当理由。
LAYERS = {
    # 纯算法 / 平台原语
    "internal/core": 0,
    "internal/naming": 0,
    "internal/atomicfs": 0,
    "internal/auditmeta": 0,
    "internal/envkeys": 0,
    "internal/sysids": 0,
    "internal/tagio": 0,
    "internal/trimapi": 0,
    # 文件/清单/音频原语
    "internal/storage": 1,
    "internal/seed": 1,
    "internal/avio": 1,
    "internal/lyrics": 1,
    "internal/model": 1,
    # 状态与媒体
    "internal/store": 2,
    "internal/media": 2,
    "internal/library": 2,
    "internal/intake": 3,
    # 扫描/匹配/处理
    "internal/scan": 3,
    "internal/provider": 3,
    "internal/playback": 3,
    "internal/notify": 3,
    "internal/lossless": 3,
    "internal/cue": 3,
    "internal/match": 4,
    # 业务编排
    "internal/albummeta": 5,
    "internal/fix": 5,
    "internal/organize": 5,
    "internal/jobs": 6,
    "internal/app": 6,
    # 传输
    "internal/httpapi": 7,
}

# 已收口、必须保持的硬规则。值里的包一旦被 import 就直接失败。
FORBIDDEN = {
    "internal/provider": {"internal/scan"},
    "internal/scan": {"internal/organize"},
    "internal/store": {"internal/scan", "internal/jobs", "internal/httpapi"},
    "internal/core": {"internal/scan", "internal/jobs", "internal/httpapi"},
    "internal/naming": {"internal/scan", "internal/jobs", "internal/httpapi"},
    "internal/atomicfs": {"internal/scan", "internal/jobs", "internal/httpapi"},
    "internal/seed": {"internal/scan", "internal/jobs", "internal/httpapi"},
    "internal/library": {"internal/scan", "internal/jobs", "internal/httpapi"},
    "internal/storage": {"internal/store", "internal/scan", "internal/jobs", "internal/httpapi"},
    "internal/playback": {"internal/store", "internal/scan", "internal/jobs", "internal/httpapi"},
    "internal/lyrics": {"internal/store", "internal/scan", "internal/jobs", "internal/httpapi"},
    "internal/jobs": {"internal/httpapi"},
    "internal/app": {"internal/jobs"},
}


def package_imports() -> dict[str, set[str]]:
    # 测试文件同样会把包重新绑回上层：只查生产 import 的话，app 的测试
    # 再 import jobs 也能绕过门禁。这里把 TestImports 一并合入。
    out = subprocess.run(
        ["go", "list", "-f", "{{.ImportPath}}|{{join .Imports \" \"}}|{{join .TestImports \" \"}}", "./internal/..."],
        check=True,
        capture_output=True,
        text=True,
    ).stdout
    graph: dict[str, set[str]] = {}
    for line in out.splitlines():
        path, imports, test_imports = line.split("|", 2)
        short = path[len(MODULE):] if path.startswith(MODULE) else path
        graph[short] = {
            p[len(MODULE):]
            for p in (imports + " " + test_imports).split()
            if p.startswith(MODULE) and "/internal/" in p
        }
    return graph


def layer_of(pkg: str) -> int | None:
    if pkg in LAYERS:
        return LAYERS[pkg]
    # 允许以后用 internal/jobs/xxx 这类子包继承父层。
    for prefix, layer in LAYERS.items():
        if pkg.startswith(prefix + "/"):
            return layer
    return None


def main() -> int:
    graph = package_imports()
    failures: list[str] = []
    for pkg, forbidden in FORBIDDEN.items():
        for dep in sorted(graph.get(pkg, set()) & forbidden):
            failures.append(f"{pkg} 不允许依赖 {dep}")

    for pkg, deps in sorted(graph.items()):
        pkg_layer = layer_of(pkg)
        if pkg_layer is None:
            failures.append(f"{pkg} 没有在 LAYERS 声明层")
            continue
        for dep in sorted(deps):
            dep_layer = layer_of(dep)
            if dep_layer is None:
                failures.append(f"{pkg} 依赖了未声明层的 {dep}")
            elif dep_layer > pkg_layer:
                failures.append(
                    f"{pkg}（层 {pkg_layer}）不允许依赖更高层 {dep}（层 {dep_layer}）"
                )

    if failures:
        print("模块依赖门禁失败：")
        for f in failures:
            print(f"  {f}")
        return 1
    print("模块依赖门禁通过：所有包只依赖同层或更低层")
    return 0


if __name__ == "__main__":
    sys.exit(main())
