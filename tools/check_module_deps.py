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
    "internal/artistkey": 0,
    "internal/naming": 0,
    "internal/atomicfs": 0,
    "internal/auditmeta": 0,
    "internal/envkeys": 0,
    # 扫描运行统计叶子包：扫描流程写入，/debug/metrics 只读快照，避免 HTTP 依赖扫描流程
    "internal/scanstats": 0,
    "internal/sysids": 0,
    "internal/tagio": 0,
    "internal/trimapi": 0,
    "internal/fswalk": 0,
    # 路径解析原语：供业务包通过统一入口解析符号链接，不直接调用 filepath.EvalSymlinks
    "internal/pathguard": 0,
    "internal/filetx": 0,
    "internal/config": 1,
    "internal/jobruntime": 0,
    # 文件/清单/音频原语
    "internal/storage": 1,
    "internal/seed": 1,
    "internal/avio": 1,
    "internal/lyrics": 1,
    # 在线平台配置键静态目录：store 与 provider 共用，避免 store 反向依赖 provider
    "internal/providerkeys": 1,
    "internal/model": 1,
    # 专辑展示纯规则：曲目排序与单曲判定，供 scan 与 app 共用，不依赖流程包
    "internal/albumview": 1,
    # 槽位映射算法叶子包：只依赖 core/model，供 albummeta 与 match 共用，避免流程包互引
    "internal/albumslot": 1,
    # 出现位等纯常量叶子包：model 与 codec 共享定义，不反向依赖任何业务包
    "internal/model/presence": 1,
    # 状态值类型与分组嵌入：只依赖 core/presence，供 model 与 codec 共用
    "internal/model/state": 1,
    # 持久化 codec 边界：可依赖 model 与核心领域/叶子状态类型，不依赖流程/编排包
    "internal/model/codec": 2,
    # 状态与媒体
    "internal/store": 2,
    # 目录可读/可写探测引擎：纯文件系统遍历与探测，无全局状态
    "internal/dirprobe": 1,
    # 曲目签名匹配纯函数：只依赖 core/model，供扫描与任务共用
    "internal/tracksig": 2,
    # 人工标记/核对结论重新挂回曲目：只依赖模型/问题/签名/文件事务，供扫描与修复共用
    "internal/trackstate": 2,
    # 曲目问题列表读写、标签映射与状态重算：依赖模型与配置快照，供 scan/app 共用
    "internal/trackissue": 2,
    "internal/media": 2,
    "internal/library": 2,
    "internal/intake": 3,
    "internal/intent": 3,
    # 歌手解析、别名归一与专辑分组元数据：扫描与 app 共用，不依赖流程包
    "internal/artistmeta": 3,
    # 封面缓存、内容寻址哈希、封面 URL 与旧库封面引用批写：扫描/HTTP/app 共用
    "internal/coverlib": 3,
    # 扫描/匹配/处理
    "internal/scan": 3,
    "internal/provider": 3,
    "internal/playback": 3,
    "internal/notify": 3,
    "internal/lossless": 3,
    "internal/cue": 3,
    "internal/match": 4,
    "internal/albumdetail": 4,
    # 业务编排
    "internal/albummeta": 5,
    "internal/fix": 5,
    "internal/organize": 5,
    # 纯读模型投影：可依赖 model/core/codec/intake/organize/provider，禁止回引应用/存储/任务/传输
    "internal/readmodel": 5,
    "internal/jobs": 6,
    "internal/app": 6,
    # 传输
    "internal/httpkit": 7,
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
    "internal/app": {"internal/jobs", "internal/scan"},
    "internal/readmodel": {"internal/app", "internal/httpapi", "internal/jobs", "internal/store", "internal/scan"},
}


# 已存在的跨层外部测试（package xxx_test）依赖清单：这些是集成式测试，外部
# 测试包不会形成生产 import 环。新增跨层测试依赖必须迁移到高层包或在此逐项
# 登记理由，不能静默放宽门禁。值为 {包: {允许的外部测试依赖: 说明}}。
XTEST_ALLOW = {
    "internal/core": {
        "internal/model": "core 外部测试校验模型转换",
        "internal/model/codec": "core 外部测试校验模型记录往返与任务链路",
        "internal/provider": "core 外部测试校验平台歌词解析/匹配规则",
        "internal/scan": "core 外部测试校验扫描判定端到端结果",
        "internal/match": "core 外部测试校验在线匹配归并",
        "internal/albummeta": "core 外部测试校验专辑元数据回归",
        "internal/albumdetail": "core 外部测试校验在线匹配的平台详情缓存",
        "internal/fix": "core 外部测试校验歌词修复写回",
        "internal/jobs": "core 外部测试校验任务链路回归",
    },
    "internal/fix": {
        "internal/jobs": "fix 外部测试校验修复任务落盘与回滚",
    },
    "internal/media": {
        "internal/playback": "media 外部测试校验试听缓存",
        "internal/scan": "media 外部测试校验标签与扫描协作",
    },
}


def package_imports() -> tuple[dict[str, set[str]], dict[str, set[str]]]:
    # 三种 import 都要纳入：生产 import、同包测试（TestImports）、外部测试包
    # （XTestImports）。之前漏了 XTestImports，外部测试包可以无门禁地反向依赖
    # 上层包。这里分别返回生产依赖与测试依赖，供豁免规则按来源精确放行。
    out = subprocess.run(
        [
            "go",
            "list",
            "-f",
            '{{.ImportPath}}|{{join .Imports " "}}|{{join .TestImports " "}}|{{join .XTestImports " "}}',
            "./internal/...",
        ],
        check=True,
        capture_output=True,
        text=True,
    ).stdout
    prod: dict[str, set[str]] = {}
    tests: dict[str, set[str]] = {}
    for line in out.splitlines():
        parts = line.split("|", 3)
        if len(parts) != 4:
            continue
        path, imports, test_imports, xtest_imports = parts
        short = path[len(MODULE):] if path.startswith(MODULE) else path
        to_short = lambda raw: {
            p[len(MODULE):]
            for p in raw.split()
            if p.startswith(MODULE) and "/internal/" in p
        }
        prod[short] = to_short(imports)
        tests[short] = to_short(test_imports) | to_short(xtest_imports)
    return prod, tests


def layer_of(pkg: str) -> int | None:
    if pkg in LAYERS:
        return LAYERS[pkg]
    # 允许以后用 internal/jobs/xxx 这类子包继承父层。
    for prefix, layer in LAYERS.items():
        if pkg.startswith(prefix + "/"):
            return layer
    return None


def main() -> int:
    prod, tests = package_imports()
    graph = {pkg: prod.get(pkg, set()) | tests.get(pkg, set()) for pkg in prod.keys() | tests.keys()}
    failures: list[str] = []
    for pkg, forbidden in FORBIDDEN.items():
        for dep in sorted(graph.get(pkg, set()) & forbidden):
            # 外部/同包测试的既有跨层集成测试按清单豁免；生产依赖一律不放行。
            if dep not in prod.get(pkg, set()) and dep in XTEST_ALLOW.get(pkg, {}):
                continue
            failures.append(f"{pkg} 不允许依赖 {dep}")

    def reused_test_allow(pkg: str, dep: str) -> bool:
        # 豁免只对「仅测试依赖」生效：生产 import 即使落在 XTEST_ALLOW 里也不能放行。
        return dep not in prod.get(pkg, set()) and dep in XTEST_ALLOW.get(pkg, {})

    for pkg, deps in sorted(graph.items()):
        pkg_layer = layer_of(pkg)
        if pkg_layer is None:
            failures.append(f"{pkg} 没有在 LAYERS 声明层")
            continue
        for dep in sorted(deps):
            dep_layer = layer_of(dep)
            if dep_layer is None:
                if not reused_test_allow(pkg, dep):
                    failures.append(f"{pkg} 依赖了未声明层的 {dep}")
            elif dep_layer > pkg_layer:
                if not reused_test_allow(pkg, dep):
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
