#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""前端文案门禁：新增中文界面字面量必须走 tr()，不能继续散落在页面代码里。

- 只扫 cmd/musiclibdoc/web-src/*.js；
- 00-i18n.js 是文案字典本身，豁免；
- 已经写成 tr("中文") / tr(`中文 ${x}`) 的不算裸文案；
- 基线只允许下降，不允许上升。迁移一批后运行 --write 更新基线。
"""
import json
import re
import sys
from pathlib import Path

for _stream in (sys.stdout, sys.stderr):
    try:
        _stream.reconfigure(encoding="utf-8")
    except (AttributeError, ValueError):
        pass

ROOT = Path(__file__).resolve().parent.parent
SRC = ROOT / "cmd" / "musiclibdoc" / "web-src"
BASELINE = ROOT / "tools" / "i18n_baseline.json"
EXEMPT = {"00-i18n.js"}

STR_RE = re.compile(
    r'''"(?:\\.|[^"\\])*?[\u4e00-\u9fff]+(?:\\.|[^"\\])*"'''
    r"""|'(?:\\.|[^'\\])*?[\u4e00-\u9fff]+(?:\\.|[^'\\])*'"""
    r"|`(?:\\.|[^`\\])*?[\u4e00-\u9fff]+(?:\\.|[^`\\])*`",
    re.S,
)
TR_RE = re.compile(
    r"""\btr\s*\(\s*(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|`(?:\\.|[^`\\])*`)\s*[,)]""",
    re.S,
)


def strip_js_comments(src):
    """去掉 // 与 /* */ 注释，保留字符串和模板字符串里的 //。"""
    out = []
    i = 0
    quote = None
    while i < len(src):
        c = src[i]
        nxt = src[i + 1] if i + 1 < len(src) else ""
        if quote:
            out.append(c)
            if c == "\\" and i + 1 < len(src):
                out.append(src[i + 1])
                i += 2
                continue
            if c == quote:
                quote = None
            i += 1
            continue
        if c in ('"', "'", "`"):
            quote = c
            out.append(c)
            i += 1
            continue
        if c == "/" and nxt == "/":
            while i < len(src) and src[i] != "\n":
                i += 1
            continue
        if c == "/" and nxt == "*":
            i += 2
            while i + 1 < len(src) and not (src[i] == "*" and src[i + 1] == "/"):
                if src[i] == "\n":
                    out.append("\n")
                i += 1
            i += 2
            continue
        out.append(c)
        i += 1
    return "".join(out)


def iter_js_strings(src):
    """逐个产出 JS 字符串字面量：(起始行, 内容, 是否 tr() 的源文案)。

    直接扫描字符，不用正则配对引号，避免把非中文字符串的收尾引号
    当成下一段字符串的开头，从而把中间代码误算成裸文案。
    """
    i = 0
    quote = None
    buf = []
    line = 1
    start_line = 1
    is_tr = False
    while i < len(src):
        c = src[i]
        nxt = src[i + 1] if i + 1 < len(src) else ""
        if quote:
            if c == "\\":
                buf.append(src[i:i + 2])
                if nxt == "\n":
                    line += 1
                i += 2
                continue
            if c == quote:
                yield start_line, "".join(buf), is_tr, quote
                quote = None
                buf = []
                i += 1
                continue
            if c == "\n":
                line += 1
            buf.append(c)
            i += 1
            continue
        if c in ('"', "'", "`"):
            prefix = src[:i]
            is_tr = bool(re.search(r"\btr\s*\($", prefix))
            quote = c
            start_line = line
            buf = []
            i += 1
            continue
        if c == "/" and nxt == "/":
            while i < len(src) and src[i] != "\n":
                i += 1
            continue
        if c == "/" and nxt == "*":
            i += 2
            while i + 1 < len(src) and not (src[i] == "*" and src[i + 1] == "/"):
                if src[i] == "\n":
                    line += 1
                i += 1
            i += 2
            continue
        if c == "/":
            # 正则字面量里的引号不是字符串分隔符，必须跳过整个 /.../。
            prev = ""
            j = i - 1
            while j >= 0 and src[j].isspace():
                j -= 1
            if j >= 0:
                prev = src[j]
            if prev == "" or prev in "([{:;,=!&|?+-*%<>~^":
                i += 1
                in_class = False
                while i < len(src):
                    ch = src[i]
                    if ch == "\\":
                        i += 2
                        continue
                    if ch == "[":
                        in_class = True
                    elif ch == "]":
                        in_class = False
                    elif ch == "/" and not in_class:
                        i += 1
                        break
                    elif ch == "\n":
                        break
                    i += 1
                continue
        if c == "\n":
            line += 1
        i += 1


def template_static_text(content):
    """去掉模板字符串里的 ${...} 表达式，只留静态文本。"""
    out = []
    i = 0
    while i < len(content):
        if content[i:i + 2] == "${":
            i += 2
            depth = 1
            quote = None
            while i < len(content) and depth:
                c = content[i]
                if quote:
                    if c == "\\":
                        i += 2
                        continue
                    if c == quote:
                        quote = None
                elif c in ('"', "'", "`"):
                    quote = c
                elif c == "{":
                    depth += 1
                elif c == "}":
                    depth -= 1
                i += 1
            continue
        out.append(content[i])
        i += 1
    return "".join(out)


def literal_has_chinese(content, is_template=False):
    text = template_static_text(content) if is_template else content
    return bool(re.search(r"[\u4e00-\u9fff]", text))


def count_file(path):
    text = path.read_text(encoding="utf-8")
    return sum(
        1 for _, content, is_tr, quote in iter_js_strings(text)
        if not is_tr and literal_has_chinese(content, quote == "`")
    )


def scan():
    counts = {}
    for path in sorted(SRC.glob("*.js")):
        if path.name in EXEMPT:
            continue
        counts[path.name] = count_file(path)
    return counts


def main():
    counts = scan()
    if "--write" in sys.argv:
        BASELINE.write_text(
            json.dumps(counts, ensure_ascii=False, indent=2) + "\n",
            encoding="utf-8",
        )
        print(f"已写入 {BASELINE.relative_to(ROOT)}")
        return 0

    if not BASELINE.exists():
        print(f"缺少基线文件 {BASELINE.relative_to(ROOT)}，先运行 --write", file=sys.stderr)
        return 1

    baseline = json.loads(BASELINE.read_text(encoding="utf-8"))
    errors = []
    for name, count in counts.items():
        old = baseline.get(name)
        if old is None:
            if count:
                errors.append(f"{name}: 新文件有 {count} 个裸中文文案")
        elif count > old:
            errors.append(f"{name}: 裸中文文案从 {old} 增加到 {count}")

    if errors:
        print("前端文案门禁未通过：", file=sys.stderr)
        for e in errors:
            print("  " + e, file=sys.stderr)
        print("\n新文案请写成 tr(\"中文\") 或 tr(\"中文 {变量}\", {变量: ...})，"
              "并同步补 00-i18n.js 的英文表。", file=sys.stderr)
        return 1

    total = sum(counts.values())
    print(f"前端文案门禁通过：{total} 个待迁移裸文案（基线未上升）")
    return 0


if __name__ == "__main__":
    sys.exit(main())
