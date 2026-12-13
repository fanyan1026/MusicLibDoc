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
for p in sorted(SRC.glob("*.js")):
    if p.name in ALLOWED_GLOBAL:
        continue
    if not code_start(p.read_text(encoding="utf-8")).startswith("(function (MLD)"):
        bad.append(p.name)

if bad:
    print("以下业务分段没有 IIFE 包裹：")
    for name in bad:
        print(" -", name)
    print("请用 (function (MLD) { ... })(window.MLD = window.MLD || {}); 包裹，")
    print("并把跨模块调用改到 MLD 命名空间；不允许任何分段留在全局作用域。")
    sys.exit(1)

print("前端全局作用域门禁通过：所有分段均 IIFE 包裹")
