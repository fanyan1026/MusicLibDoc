#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Guard: every business segment must be wrapped in an IIFE.

Only the state layer, the i18n tables and core DOM/net helpers may stay in the
shared global scope. A new file that forgets the wrapper fails here instead of
quietly adding more globals.
"""
import re
import sys
from pathlib import Path

SRC = Path(__file__).resolve().parent.parent / "cmd" / "musiclibdoc" / "web-src"
ALLOWED_GLOBAL = {"00-i18n.js", "00-state.js", "01-core.js"}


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
    print("并把跨模块调用改到 MLD 命名空间；基础层仅限 00-i18n/00-state/01-core。")
    sys.exit(1)

print(f"前端全局作用域门禁通过：仅 {', '.join(sorted(ALLOWED_GLOBAL))} 免包裹")
