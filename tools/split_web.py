#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""把 web/app.js 按「顶层函数边界」切成 web/src/NN-*.js。

切分只是物理分文件，不做任何重排、不加任何内容：
所有段按文件名顺序拼回去必须与原文件**逐字节一致**（tools/build_web.py --check 负责校验）。
因此运行时行为、作用域、全局变量全部不变，embed 与前端缓存键都不受影响。

用法：
    python tools/split_web.py            # 按既定切点生成 web/src/*.js（不动 app.js）
    python tools/split_web.py --force    # 已存在 src 也覆盖
"""
import os
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
WEB = os.path.join(ROOT, "cmd", "musiclibdoc", "web")
APP = os.path.join(WEB, "app.js")
SRC = os.path.join(ROOT, "cmd", "musiclibdoc", "web-src")

# (段文件名, 该段的第一个顶层函数)。空字符串表示文件开头。
# 以 "@line:" 开头表示按「整行内容前缀」定位段起点（用于非函数开头的段）。
CUTS = [
    ("00-state.js", ""),
    ("01-core.js", "@line:/* 乐库医生 MusicLibDoc 前端 */"),
    ("02-library.js", "loadConfig"),
    ("03-dir-tree.js", "albumOfTrack"),
    ("04-main-view.js", "updateSelInfo"),
    ("05-album-detail.js", "viewAlbums"),
    ("06-actions.js", "trackById"),
    ("06b-download-fix.js", "albumById"),
    ("07-modal.js", "showModal"),
    ("08-jobs.js", "fmtTimeCS"),
    ("09-settings.js", "refreshData"),
    ("09a-tools.js", "@line:/* ---------------- 地区类别表 ----------------"),
    ("09a2-services.js", "@line:/* 接口状态 / 体检 */"),
    ("09b-organize.js", "@line:/* ---------------- 自动整理：只读预览 ----------------"),
    ("09c-intake.js", "@line:/* ---------------- 最近入库 ---------------- */"),
    ("09d-regions.js", "@line:/* ---------------- 命名风格：预设 + 反推 ---------------- */"),
    ("09e-settings-save.js", "saveConfig"),
    ("09f-about.js", "loadVersion"),
    ("10a-bind-menu.js", "bindMenuActions"),
    ("10b1-events-main.js", "bindMainEvents"),
    ("10b2-events-settings.js", "bindSettingsEvents"),
    ("10b3-events-jobs.js", "bindJobsEvents"),
    ("10b4-bind-events.js", "bindEvents"),
    ("99-boot.js", ""),
]

FN = re.compile(r"^\s*(?:async\s+)?function\s+([A-Za-z0-9_]+)\s*\(")


def find_func_line(lines, name):
    for i, line in enumerate(lines):
        m = FN.match(line)
        if m and m.group(1) == name:
            return i
    return -1


def find_line(lines, prefix):
    for i, line in enumerate(lines):
        if line.startswith(prefix):
            return i
    return -1


def block_start(lines, idx):
    """把函数前的注释/空行一起划给本段，避免注释与函数被拆到两段。"""
    j = idx
    while j - 1 >= 0:
        prev = lines[j - 1]
        s = prev.strip()
        if s == "" or s.startswith("//") or s.startswith("/*") or s.startswith("*") or s.startswith("*/"):
            j -= 1
            continue
        break
    return j


def main():
    force = "--force" in sys.argv
    if not os.path.exists(APP):
        sys.exit(f"找不到 {APP}")
    with open(APP, "r", encoding="utf-8", newline="") as f:
        lines = f.read().splitlines(keepends=True)

    starts = []
    for name, first_fn in CUTS:
        if first_fn == "":
            starts.append(0)
            continue
        if first_fn.startswith("@line:"):
            i = find_line(lines, first_fn[len("@line:"):])
            if i < 0:
                sys.exit(f"切点行不存在：{first_fn}")
            starts.append(i)
            continue
        i = find_func_line(lines, first_fn)
        if i < 0:
            sys.exit(f"切点函数不存在：{first_fn}")
        starts.append(block_start(lines, i))
    starts.append(len(lines))

    for k in range(1, len(starts)):
        if starts[k] <= starts[k - 1]:
            sys.exit(f"切点顺序异常：{CUTS[k - 1][0]} / {CUTS[k][0]}")

    if os.path.isdir(SRC) and not force:
        existing = sorted(n for n in os.listdir(SRC) if n.endswith(".js"))
        sys.exit(f"{SRC} 已存在（{len(existing)} 个文件），需要覆盖请加 --force")

    os.makedirs(SRC, exist_ok=True)
    for idx, (name, _) in enumerate(CUTS):
        chunk = lines[starts[idx]:starts[idx + 1]]
        path = os.path.join(SRC, name)
        with open(path, "w", encoding="utf-8", newline="") as f:
            f.write("".join(chunk))
        print(f"{name:22s} {len(chunk):5d} 行")
    total = sum(starts[i + 1] - starts[i] for i in range(len(CUTS)))
    print(f"{'合计':22s} {total:5d} 行（原文件 {len(lines)} 行）")


if __name__ == "__main__":
    main()
