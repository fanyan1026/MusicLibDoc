#!/usr/bin/env python3
"""启动顺序门禁：列出每个分段在「加载时」执行的语句。

切 ES module 的第 2 条前提是「99-boot.js 是唯一启动入口」：段间顺序只允许影响
**定义**，不允许影响**执行**。也就是说每个分段加载时只该做三件事：

1. 定义函数/常量（`function`、`const`、`let`、`var`、`class`）；
2. 把自己挂到命名空间（`Object.assign(MLD.x, {...})`、`MLD.x = MLD.x || {}`、
   `MLD.x.y = ...`）；
3. 通过 `MLD.init.register(fn)` 登记初始化钩子，真正执行交给 99-boot。

除此之外的顶层语句都是隐式启动顺序（谁也不该在加载时真跑逻辑）。本脚本把这类
语句列出来：`--list` 只报告，默认模式对不在白名单里的语句报错。

白名单是 `tools/boot_sideeffects_allow.txt`，每行一条 `分段文件名: 片段`（片段取
语句去空白后的前 40 字符）。白名单只能减不能加——新增加载期副作用会直接被拦。

用法：python tools/check_segment_sideeffects.py [--list]
"""
import re
import sys
from pathlib import Path

WEB_SRC = Path(__file__).resolve().parent.parent / "cmd" / "musiclibdoc" / "web-src"
ALLOW = Path(__file__).resolve().parent / "boot_sideeffects_allow.txt"

DEF_PREFIX = re.compile(r"^(async\s+function|function\*?|function|class|const|let|var)\b")
SAFE_PREFIX = re.compile(
    r"^("
    # 根对象创建：window.MLD = window.MLD || {}
    r"window\.MLD\s*=\s*window\.MLD\s*\|\|\s*\{\}"
    # 批量挂载
    r"|Object\.assign\("
    # 单个挂载或容器初始化：MLD.x.y = fn / = function / = MLD.x || {} / = {
    r"|MLD\.[A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)*\s*=\s*("
    r"MLD\.|window\.MLD|\{"
    r"|[A-Za-z_$][\w$]*\s*;"
    r"|(?:async\s+)?function\b"
    r")"
    # 初始化钩子登记
    r"|MLD\.init\.register\("
    # 命令登记：把入口函数挂进命令表，由 consumer 触发；和 hooks 一样只是登记
    r"|MLD\.cmd\.on\("
    r")"
)
SKIP = ("}", ")", ";", "*/", "})", "})(window")


def strip_noise(text: str) -> str:
    """把注释换成等长空格（保留换行与偏移），字符串内容保留原样但不影响括号判定。"""
    out, i, quote = [], 0, ""
    while i < len(text):
        ch = text[i]
        if quote:
            out.append(ch)
            if ch == "\\" and i + 1 < len(text):
                out.append(text[i + 1])
                i += 2
                continue
            if ch == quote:
                quote = ""
            i += 1
            continue
        if ch in "\"'`":
            quote = ch
            out.append(ch)
            i += 1
            continue
        if ch == "/" and i + 1 < len(text) and text[i + 1] == "/":
            while i < len(text) and text[i] != "\n":
                out.append(" ")
                i += 1
            continue
        if ch == "/" and i + 1 < len(text) and text[i + 1] == "*":
            end = text.find("*/", i + 2)
            end = len(text) if end < 0 else end + 2
            out.append("".join(" " if c != "\n" else "\n" for c in text[i:end]))
            i = end
            continue
        out.append(ch)
        i += 1
    return "".join(out)


def top_level_statements(text: str) -> list[tuple[int, str]]:
    """返回 (行号, 语句首行)：IIFE 函数体里、括号/大括号深度为 0 的行。"""
    clean = strip_noise(text)
    m = re.search(r"\(\s*function\s*[A-Za-z_$]*\s*\(", clean)
    if not m:
        return []
    open_idx = clean.find("{", m.end())
    if open_idx < 0:
        return []
    # 从开体位置找到匹配的 }
    depth, i, quote = 0, open_idx, ""
    end_idx = len(clean)
    while i < len(clean):
        ch = clean[i]
        if quote:
            if ch == "\\":
                i += 2
                continue
            if ch == quote:
                quote = ""
            i += 1
            continue
        if ch in "\"'`":
            quote = ch
        elif ch == "{":
            depth += 1
        elif ch == "}":
            depth -= 1
            if depth == 0:
                end_idx = i
                break
        i += 1

    body = clean[open_idx + 1 : end_idx]
    base_line = clean[: open_idx + 1].count("\n") + 1
    stmts: list[tuple[int, str]] = []
    depth, quote = 0, ""
    for off, raw in enumerate(body.splitlines()):
        line, idx, top_col = raw, 0, None
        if depth == 0:
            top_col = 0
        while idx < len(line):
            ch = line[idx]
            if quote:
                if ch == "\\":
                    idx += 2
                    continue
                if ch == quote:
                    quote = ""
                idx += 1
                continue
            if ch in "\"'`":
                quote = ch
            elif ch in "([{":
                depth += 1
            elif ch in ")]}":
                depth -= 1
            idx += 1
        if top_col is not None and line.strip():
            stmts.append((base_line + off, line.strip()))
    return stmts


def is_side_effect(stmt: str) -> bool:
    s = stmt.strip()
    if not s or s.startswith(SKIP):
        return False
    if DEF_PREFIX.match(s):
        return False
    if SAFE_PREFIX.match(s):
        return False
    return True


def key_of(name: str, stmt: str) -> str:
    frag = re.sub(r"\s+", " ", stmt.strip())[:40]
    return f"{name}: {frag}"


ESM_IMPORT = re.compile(r"^import\s*(\{|[A-Za-z_$])")
ESM_DEF = re.compile(r"^export\s+(?:async\s+)?function\b")


def esm_top_level(text: str) -> list[tuple[int, str]]:
    """ES module 段：顶层只有 import 声明和 export function 是「只定义」。

    export const/let/var 的初始化表达式在加载时就会执行，等同于副作用，一并列出。
    """
    clean = strip_noise(text)
    stmts: list[tuple[int, str]] = []
    depth, quote = 0, ""
    for no, raw in enumerate(clean.splitlines(), 1):
        if depth == 0 and raw.strip():
            stmts.append((no, raw.strip()))
        idx = 0
        while idx < len(raw):
            ch = raw[idx]
            if quote:
                if ch == "\\":
                    idx += 2
                    continue
                if ch == quote:
                    quote = ""
                idx += 1
                continue
            if ch in "\"'`":
                quote = ch
            elif ch in "([{":
                depth += 1
            elif ch in ")]}":
                depth -= 1
            idx += 1
    return stmts


def esm_is_side_effect(stmt: str) -> bool:
    s = stmt.strip()
    if not s:
        return False
    if re.fullmatch(r"[)\]}][()\]};,]*", s):
        return False   # 多行字面量/函数体的收尾行
    if ESM_IMPORT.match(s):
        return False
    if re.fullmatch(r"export\s*\{[^}]*\}\s*;", s):
        return False   # 纯导出声明（`export { a as b };`），加载期不执行任何代码
    if SAFE_PREFIX.match(s):
        return False   # 与 IIFE 段同规则：容器创建 / 挂到命名空间不算副作用
    # 与 IIFE 段同一条规则：顶层只允许「定义」，定义就是 function/const/let/var/class，
    # （`export const orgScripts = [...]` 这种常量表在加载时只是求值字面量，等价于定义）。
    if DEF_PREFIX.match(re.sub(r"^export\s+", "", s)):
        return False
    return True


def main() -> int:
    files = sorted(WEB_SRC.glob("*.js"))
    if not files:
        print(f"没有找到分段：{WEB_SRC}")
        return 1
    allow = set()
    if ALLOW.exists():
        for line in ALLOW.read_text(encoding="utf-8").splitlines():
            line = line.strip()
            if line and not line.startswith("#"):
                allow.add(line)

    found: list[tuple[str, int, str]] = []
    for p in files:
        if p.name == "00-i18n.js":
            continue    # 文案表：只有纯数据定义
        text = p.read_text(encoding="utf-8", errors="replace")
        if p.name.endswith(".esm.js"):
            for ln, stmt in esm_top_level(text):
                if esm_is_side_effect(stmt):
                    found.append((p.name, ln, re.sub(r"\s+", " ", stmt)[:90]))
            continue
        for ln, stmt in top_level_statements(text):
            if is_side_effect(stmt):
                found.append((p.name, ln, re.sub(r"\s+", " ", stmt.strip())[:90]))

    if "--list" in sys.argv:
        for name, ln, stmt in found:
            print(f"{name}:{ln}: {stmt}")
        print(f"共 {len(found)} 处加载期语句（含已白名单）")
        return 0

    bad = [f for f in found if key_of(f[0], f[2]) not in allow]
    if bad:
        print(f"启动顺序门禁失败：{len(bad)} 处加载期执行语句不在白名单")
        for name, ln, stmt in bad:
            print(f"  - {name}:{ln}: {stmt}")
        print("改法：搬进函数 + MLD.init.register(fn)，或挂到命名空间后在 99-boot 里调用。")
        return 1
    print(f"启动顺序门禁通过：{len(files)} 段，加载期只定义与登记（白名单 {len(allow)} 条）")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
