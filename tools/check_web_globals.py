#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Guard: every business segment must be wrapped in an IIFE.

Only the bare `window.MLD = window.MLD || {}` bootstrap remains global; each
segment exposes what it needs on `MLD` and keeps everything else local.
"""
import re
import sys
from pathlib import Path

SRC = Path(__file__).resolve().parent.parent / "cmd" / "musiclibdoc" / "web-src"
ALLOWED_GLOBAL = set()


def code_start(text):
    """Skip leading whitespace and comments."""
    i = 0
    while i < len(text):
        while i < len(text) and text[i].isspace():
            i += 1
        if text.startswith("/*", i):
            end = text.find("*/", i + 2)
            i = len(text) if end < 0 else end + 2
            continue
        if text.startswith("//", i):
            end = text.find("\n", i + 2)
            i = len(text) if end < 0 else end + 1
            continue
        break
    return text[i:]


bad = []
bad_writes = []
for p in sorted(SRC.glob("*.js")):
    text = p.read_text(encoding="utf-8")
    for m in re.finditer(r"window\.([A-Za-z_$][\w$]*)\s*=|window\[['\"]([^'\"]+)['\"]\]\s*=", text):
        name = m.group(1) or m.group(2)
        if name != "MLD":
            line = text.count("\n", 0, m.start()) + 1
            bad_writes.append(f"{p.name}:{line}: window.{name}")
    if p.name in ALLOWED_GLOBAL:
        continue
    if not code_start(text).startswith("(function (MLD)"):
        bad.append(p.name)

if bad_writes:
    print("以下文件仍在向 window 写非 MLD 全局：")
    for item in bad_writes:
        print(" -", item)
    print("除 window.MLD = window.MLD || {} 外，不允许任何全局写入。")
    sys.exit(1)

if bad:
    print("以下业务分段没有 IIFE 包裹：")
    for name in bad:
        print(" -", name)
    print("请用 (function (MLD) { ... })(window.MLD = window.MLD || {}); 包裹，")
    print("并把跨模块调用改到 MLD 命名空间；不允许任何分段留在全局作用域。")
    sys.exit(1)

print("前端全局作用域门禁通过：所有分段均 IIFE 包裹，且没有非 MLD 全局写入")
