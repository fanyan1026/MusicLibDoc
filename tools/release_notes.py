#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""从 CHANGELOG.md 提取当前版本的段落，作为 GitHub Release 正文。

Release 工作流以前只用 generate_release_notes（按 PR 标题自动生成），仓库里
手写的更新日志完全没进发布页，用户下载后看到的是零散的提交标题。这里把
「## <version>」到下一个「## 」之间的内容原样取出来，同时挡住两种情况：

- 版本号改了却没写更新日志（发布页会是空的）；
- 版本号与段落标题对不上（例如 tag v2.3.19、CHANGELOG 里却是 2.3.18）。

用法：
    python tools/release_notes.py --check                      # 只校验当前版本有段落
    python tools/release_notes.py --out RELEASE_NOTES.md       # 版本取 tag（CI）或当前版本
    python tools/release_notes.py --tag v2.3.19 --out -        # 输出到 stdout
"""

import argparse
import os
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
CHANGELOG = ROOT / "CHANGELOG.md"

# Windows 控制台默认 cp1252，中文提示会 UnicodeEncodeError。
for _stream in (sys.stdout, sys.stderr):
    try:
        _stream.reconfigure(encoding="utf-8", errors="replace")
    except (AttributeError, ValueError):
        pass


def normalize(version: str) -> str:
    """去掉 v/V 前缀：git tag 习惯写 v2.3.19，CHANGELOG 里是 2.3.19。"""
    return version.strip().removeprefix("v").removeprefix("V")


def read_current_version() -> str:
    """读 internal/core/helpers.go 的 const Version（与 check_version.py 同一来源）。"""
    sys.path.insert(0, str(Path(__file__).resolve().parent))
    from check_version import read_go_version  # noqa: PLC0415 -- 同目录工具脚本

    return read_go_version()


def default_version() -> str:
    """tag 触发时用 tag，其它情况（手动触发/本地）用仓库当前版本。"""
    if os.environ.get("GITHUB_REF_TYPE", "") == "tag":
        return normalize(os.environ.get("GITHUB_REF_NAME", ""))
    return read_current_version()


def extract(text: str, version: str) -> str:
    """取 CHANGELOG 中 `## <version>` 段落的正文（不含标题行）。

    只认二级标题做边界：`### 新增` 之类的子标题属于当前版本内容。
    """
    lines = text.splitlines()
    start = None
    for i, line in enumerate(lines):
        heading = re.match(r"^##(?!#)\s+(\S+)\s*$", line)
        if heading:
            if start is not None:
                return "\n".join(lines[start:i]).strip()
            if normalize(heading.group(1)) == version:
                start = i + 1
    if start is not None:
        return "\n".join(lines[start:]).strip()
    return ""


def main() -> int:
    parser = argparse.ArgumentParser(description="提取 CHANGELOG.md 里的发布说明")
    parser.add_argument("--tag", default="", help="git tag 或版本号；默认按触发方式判断")
    parser.add_argument("--version", default="", help="显式版本号（优先于 --tag）")
    parser.add_argument("--out", default="", help="输出文件；'-' 表示 stdout")
    parser.add_argument("--check", action="store_true", help="只校验当前版本有更新日志，不输出")
    args = parser.parse_args()

    version = normalize(args.version or args.tag) or default_version()
    if not version:
        print("ERROR: 无法确定版本号（既没有 tag，也没读到 const Version）", file=sys.stderr)
        return 1

    if not CHANGELOG.is_file():
        print(f"ERROR: 缺少 {CHANGELOG.name}", file=sys.stderr)
        return 1
    body = extract(CHANGELOG.read_text(encoding="utf-8"), version)
    if not body:
        print(f"ERROR: CHANGELOG.md 里没有版本 {version} 的段落（或段落为空）", file=sys.stderr)
        print("       发布前请在 CHANGELOG.md 顶部补一段「## %s」。" % version, file=sys.stderr)
        return 1

    if args.check:
        print(f"更新日志齐全：{version}（{len(body.splitlines())} 行）")
        return 0
    if args.out == "-":
        print(body)
        return 0
    if args.out:
        Path(args.out).write_text(body + "\n", encoding="utf-8")
        print(f"已写入 {args.out}：{version}（{len(body.splitlines())} 行）")
        return 0
    print(body)
    return 0


if __name__ == "__main__":
    sys.exit(main())
