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


def gather():
    if not os.path.isdir(SRC):
        return None
    names = sorted(n for n in os.listdir(SRC) if n.endswith(".js"))
    if not names:
        return None
    parts = []
    for n in names:
        with open(os.path.join(SRC, n), "r", encoding="utf-8", newline="") as f:
            parts.append(f.read())
    return parts, names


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
