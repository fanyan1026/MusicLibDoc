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


def parse_member(spec):
    """`main=bindMainEvents` -> ("main", "bindMainEvents")。

    不带等号时公共名与本地名相同。公共名是挂在命名空间上的键，本地名是段内标识符——
    允许两者不同，是为了那些「对外叫 main、内部叫 bindMainEvents」的老段不用改函数名。
    """
    public, _, local = spec.partition("=")
    public = public.strip()
    return public, (local.strip() or public)


def export_groups(text):
    """返回 [(命名空间, [成员...])]：一个分段可能导出多个命名空间（如 01-core 的 dom 与 core）。

    成员可能是 `public=local` 形式，消费方一律用 parse_member() 拆开。
    """
    groups = []
    for m in HEADER_EXPORT.finditer(text):
        ns = m.group(1).strip()
        members = [x.strip() for x in m.group(2).split(",") if x.strip()]
        if not ns or not members:
            continue
        for g_ns, g_members in groups:
            if g_ns == ns:
                g_members.extend(members)
                break
        else:
            groups.append((ns, members))
    return groups


def parse_header(text):
    """返回 (命名空间, 导出成员列表, {命名空间: 导入成员列表})。"""
    ns, exports, imports = None, [], {}
    for m in HEADER_EXPORT.finditer(text):
        if ns is None:
            ns = m.group(1).strip()
        for name in m.group(2).split(","):
            name = name.strip()
            if name:
                exports.append(parse_member(name)[0])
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


def member_namespace(src_dir=None):
    """(分段文件名, 成员) -> 命名空间。

    一个分段可以导出多个命名空间（01-core 同时导出 core / dom / net / ui），
    所以 `import { $ } from "./01-core.js"` 必须落到 dom，不能按文件名猜成 core。
    """
    src = Path(src_dir) if src_dir else Path(__file__).resolve().parent.parent / "cmd" / "musiclibdoc" / "web-src"
    out = {}
    for p in sorted(Path(src).glob("*.js")):
        for ns, members in export_groups(p.read_text(encoding="utf-8", errors="replace")):
            for m in members:
                # import 写的是公共名，所以键用 public
                out.setdefault((p.name, parse_member(m)[0]), ns)
    return out


if __name__ == "__main__":
    for name, ns in namespace_map().items():
        print(f"{name} -> {ns}")
