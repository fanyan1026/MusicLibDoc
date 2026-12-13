#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""把 web-src/*.js 按文件名顺序拼回 web/app.js，并把 00-i18n.js 单独输出为 web/i18n.js。

i18n.js 也会被登录页引用（登录页不加载 app.js），保证未登录时也能用同一份文案表。
glue 阶段零逻辑：不插入任何行、不重排、不改写内容。

用法：
    python tools/build_web.py           # 拼接并覆盖 web/app.js、web/i18n.js
    python tools/build_web.py --check   # 只校验两个产物是否与 src 一致
"""
import hashlib
import os
import re
import sys

# Windows 的 CI 控制台默认 cp1252，中文提示会直接 UnicodeEncodeError。
for _stream in (sys.stdout, sys.stderr):
    try:
        _stream.reconfigure(encoding="utf-8")
    except (AttributeError, ValueError):
        pass

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
WEB = os.path.join(ROOT, "cmd", "musiclibdoc", "web")
APP = os.path.join(WEB, "app.js")
I18N = os.path.join(WEB, "i18n.js")
SRC = os.path.join(ROOT, "cmd", "musiclibdoc", "web-src")
I18N_SRC = "00-i18n.js"

# 分段头部的 @import / @export 是给工具看的声明（依赖门禁、将来的 import 表），
# 不进产物：app.js 只保留正文，声明行在这里统一剥掉，避免白白撑大体积。
HEADER_DECL = re.compile(r"^[ \t]*\*[ \t]*@(import|export)[ \t].*(\r?\n)?", re.M)
# 只有声明、没有说明的头部块，剥完会剩一个空注释，这里一并清掉
EMPTY_BLOCK = re.compile(r"/\*[ \t]*\r?\n[ \t]*\*/[ \t]*\r?\n")


def strip_header_decls(text):
    return EMPTY_BLOCK.sub("", HEADER_DECL.sub("", text))


def gather():
    if not os.path.isdir(SRC):
        return None
    names = sorted(n for n in os.listdir(SRC) if n.endswith(".js"))
    if not names:
        return None
    parts = []
    for n in names:
        with open(os.path.join(SRC, n), "r", encoding="utf-8", newline="") as f:
            parts.append(strip_header_decls(f.read()))
    return parts, names


def expected_names():
    """分段清单：以 tools/split_web.py 的 CUTS 为准，不依赖文件名字典序。

    gather() 用 sorted() 收集文件，命名一旦让字典序与 CUTS 不一致，
    app.js 的拼接顺序就会悄悄改变（运行时报错或行为错位），所以这里直接拦。
    00-i18n.js 单独产出 i18n.js，不进 app.js，CUTS 里没有它，这里补在最前。
    """
    sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
    try:
        from split_web import CUTS
    finally:
        sys.path.pop(0)
    return [I18N_SRC] + [name for name, _ in CUTS]


def layout_problem(names):
    expected = expected_names()
    if names == expected:
        return None
    missing = [n for n in expected if n not in names]
    extra = [n for n in names if n not in expected]
    detail = []
    if missing:
        detail.append("缺少分段：" + "、".join(missing) + "（CUTS 有、web-src 里没有）")
    if extra:
        detail.append("多出文件：" + "、".join(extra) + "（web-src 里有、CUTS 里没有，需补进 CUTS）")
    if not detail:
        detail.append("文件名集合一致但拼接顺序与 CUTS 不同：" + " → ".join(names))
    return "；".join(detail)


def split_i18n(parts, names):
    """00-i18n.js 单独成文件，其余按原顺序拼 app.js。"""
    i = names.index(I18N_SRC)
    return parts[i], "".join(parts[:i] + parts[i + 1:]), len(names) - 1


def read(path):
    if not os.path.exists(path):
        return ""
    with open(path, "r", encoding="utf-8", newline="") as f:
        return f.read()


def report(label, path, text, count=None):
    prefix = f"{count} 段 / " if count is not None else ""
    print(f"{label}：{prefix}{len(text)} 字节 / sha256={hashlib.sha256(text.encode('utf-8')).hexdigest()[:12]}")


def main():
    check = "--check" in sys.argv
    got = gather()
    if got is None:
        if check:
            print("web-src 不存在，跳过校验（使用现有 app.js / i18n.js）")
            return
        sys.exit("web-src 不存在，先运行 tools/split_web.py")
    parts, names = got
    problem = layout_problem(names)
    if problem:
        print("web-src 的分段与 tools/split_web.py 的 CUTS 不一致：", file=sys.stderr)
        print("  " + problem, file=sys.stderr)
        print("先同步 CUTS（新增/改名/调序都要改），再拼 app.js。", file=sys.stderr)
        sys.exit(1)
    i18n_text, app_text, app_count = split_i18n(parts, names)

    old_app, old_i18n = read(APP), read(I18N)
    same = (app_text == old_app and i18n_text == old_i18n)
    if check:
        if not same:
            print(f"产物不一致：app={len(old_app)}/{len(app_text)} 字节，i18n={len(old_i18n)}/{len(i18n_text)} 字节，请先运行 build_web.py")
            sys.exit(1)
        report("一致", APP, app_text, app_count)
        report("一致", I18N, i18n_text)
        return

    if same:
        print(f"无需写入：产物与现有 app.js / i18n.js 相同（{len(app_text)} + {len(i18n_text)} 字节）")
        return
    with open(APP, "w", encoding="utf-8", newline="") as f:
        f.write(app_text)
    with open(I18N, "w", encoding="utf-8", newline="") as f:
        f.write(i18n_text)
    report("已写入", APP, app_text, app_count)
    report("已写入", I18N, i18n_text)


if __name__ == "__main__":
    main()
