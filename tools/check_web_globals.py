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
sys.path.insert(0, str(Path(__file__).resolve().parent))
from segment_ns import side_effect_declared  # noqa: E402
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


def esm_bad_lines(text):
    """ES module 段：顶层只允许 import / export 声明与注释，其余必须缩进在函数内。

    构建时 build_web.py 会把它们包回 IIFE，所以源码本身不需要 IIFE；
    但顶层的裸语句会变成全局代码，必须挡掉。
    """
    bad = []
    for no, line in enumerate(text.splitlines(), 1):
        if not line or line[0].isspace():
            continue
        s = line.lstrip()
        if s.startswith(("import ", "export ", "/*", "*/", "*", "//")):
            continue
        s_wo_export = s[7:] if s.startswith("export ") else s
        # 与 IIFE 段共用同一条规则：加载期只允许「定义」。
        if re.match(r"^(async\s+)?(function\*?|function|class|const|let|var)\b", s_wo_export):
            continue
        # 命令登记是纯声明：只往 MLD.cmd 的私有表里写一条，不会碰 DOM / 状态，
        # 和启动门禁里「加载期只允许登记」的口径一致，因此允许留在顶层。
        if re.match(r"^MLD\.cmd\.on\(", s_wo_export):
            continue
        if re.fullmatch(r"[)\]}][()\]};,]*", s):
            continue   # 多行字面量/函数体的收尾行（lodash 风格 `};` / `)();`）
        bad.append(f"{no}: {line.strip()[:60]}")
    return bad


bad = []
bad_writes = []
bad_esm = []
for p in sorted(SRC.glob("*.js")):
    text = p.read_text(encoding="utf-8")
    for m in re.finditer(r"window\.([A-Za-z_$][\w$]*)\s*=|window\[['\"]([^'\"]+)['\"]\]\s*=", text):
        name = m.group(1) or m.group(2)
        if name != "MLD":
            line = text.count("\n", 0, m.start()) + 1
            bad_writes.append(f"{p.name}:{line}: window.{name}")
    if p.name in ALLOWED_GLOBAL:
        continue
    if p.name.endswith(".esm.js"):
        # 侧效段（状态层根 / 钩子登记 / 启动编排）加载期确实要执行逻辑，
        # 名单写死在 segment_ns.SIDE_EFFECT_SEGMENTS 里，不靠文件自己说了算。
        if side_effect_declared(text, p.name):
            continue
        lines = esm_bad_lines(text)
        if lines:
            bad_esm.append((p.name, lines))
        continue
    if not code_start(text).startswith("(function (MLD)"):
        bad.append(p.name)

if bad_esm:
    print("以下 ES module 分段在顶层写了 import/export 之外的语句：")
    for name, lines in bad_esm:
        for item in lines[:5]:
            print(f" - {name}:{item}")
    print("ES module 段只允许 import / export 声明；执行代码请放进函数内。")
    sys.exit(1)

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
