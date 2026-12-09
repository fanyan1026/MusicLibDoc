#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""把 web/src/*.js 按文件名顺序拼回 web/app.js。

glue 阶段零逻辑：不插入任何行、不重排、不改写内容，产物必须与原 app.js 逐字节一致。
这也决定了它可以在打包流程里安全地每次执行。

用法：
    python tools/build_web.py           # 拼接并覆盖 web/app.js
    python tools/build_web.py --check   # 只校验：src 拼接结果是否与当前 app.js 一致
"""
import hashlib
import os
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
WEB = os.path.join(ROOT, "cmd", "musiclibdoc", "web")
APP = os.path.join(WEB, "app.js")
SRC = os.path.join(ROOT, "cmd", "musiclibdoc", "web-src")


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
    return "".join(parts), names


def main():
    check = "--check" in sys.argv
    got = gather()
    if got is None:
        if check:
            print("web/src 不存在，跳过校验（使用现有 app.js）")
            return
        sys.exit("web/src 不存在，先运行 tools/split_web.py")
    text, names = got

    old = ""
    if os.path.exists(APP):
        with open(APP, "r", encoding="utf-8", newline="") as f:
            old = f.read()

    same = (text == old)
    if check:
        if not same:
            print(f"app.js 与 src 不一致：app={len(old)} 字节 src={len(text)} 字节，请先运行 build_web.py")
            sys.exit(1)
        print(f"一致：{len(names)} 段 / {len(text)} 字节 / sha256={hashlib.sha256(text.encode('utf-8')).hexdigest()[:12]}")
        return

    if same:
        print(f"无需写入：{len(names)} 段拼接结果与 app.js 相同（{len(text)} 字节）")
        return
    with open(APP, "w", encoding="utf-8", newline="") as f:
        f.write(text)
    print(f"已写入 app.js：{len(names)} 段 / {len(text)} 字节 / sha256={hashlib.sha256(text.encode('utf-8')).hexdigest()[:12]}")


if __name__ == "__main__":
    main()
