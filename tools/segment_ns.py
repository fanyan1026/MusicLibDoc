#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""分段文件名 -> MLD 命名空间 / 导出清单，来源是每段头部的 @export 行。

这一段映射只在「把 .esm.js 源文件包回 IIFE」时才需要：ES module 里写
`import { esc } from "./01-core.js"`，而产物里必须变成
`const { esc } = MLD.core;`，所以要能从文件名反查命名空间。
"""
import re
from pathlib import Path

HEADER_EXPORT = re.compile(
    r"^[ \t]*\*[ \t]*@export[ \t]+([A-Za-z_$][\w$.]*)[ \t]*:[ \t]*(.+?)[ \t]*$", re.M)
HEADER_IMPORT = re.compile(
    r"^[ \t]*\*[ \t]*@import[ \t]+([A-Za-z_$][\w$.]*)[ \t]*:[ \t]*(.+?)[ \t]*$", re.M)


def parse_header(text):
    """返回 (命名空间, 导出成员列表, {命名空间: 导入成员列表})。"""
    ns, exports, imports = None, [], {}
    for m in HEADER_EXPORT.finditer(text):
        if ns is None:
            ns = m.group(1).strip()
        for name in m.group(2).split(","):
            name = name.strip()
            if name:
                exports.append(name)
    for m in HEADER_IMPORT.finditer(text):
        members = [x.strip() for x in m.group(2).split(",") if x.strip()]
        if members:
            imports.setdefault(m.group(1).strip(), []).extend(members)
    return ns, exports, imports


def namespace_map(src_dir=None):
    """分段文件名（含后缀） -> 命名空间。"""
    src = Path(src_dir) if src_dir else Path(__file__).resolve().parent.parent / "cmd" / "musiclibdoc" / "web-src"
    out = {}
    for p in sorted(Path(src).glob("*.js")):
        ns, _, _ = parse_header(p.read_text(encoding="utf-8", errors="replace"))
        if ns:
            out[p.name] = ns
    return out


if __name__ == "__main__":
    for name, ns in namespace_map().items():
        print(f"{name} -> {ns}")
