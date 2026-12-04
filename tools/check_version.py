#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""校验发布版本三处一致：git tag / fpk/manifest / internal/core/helpers.go。

Release 工作流先用它挡掉“tag 是 2.2.75、二进制还是 2.2.74、manifest 还是
2.2.74”的错包；build_fpk.py 里也复用同一份读取逻辑。
"""

import argparse
import os
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
MANIFEST = ROOT / "fpk" / "manifest"
HELPERS = ROOT / "internal" / "core" / "helpers.go"


def read_manifest_version(path: Path = MANIFEST) -> str:
    for line in path.read_text(encoding="utf-8").splitlines():
        m = re.match(r"\s*version\s*=\s*(\S+)", line)
        if m:
            return m.group(1).strip()
    raise ValueError(f"{path} 缺少 version 字段")


def read_go_version(path: Path = HELPERS) -> str:
    text = path.read_text(encoding="utf-8")
    m = re.search(r'const\s+Version\s*=\s*"([^"]+)"', text)
    if not m:
        raise ValueError(f"{path} 找不到 const Version")
    return m.group(1)


def normalize_tag(tag: str) -> str:
    return tag.strip().removeprefix("v").removeprefix("V")


def default_tag() -> str:
    """只在「tag 触发」时把 GITHUB_REF_NAME 当成版本号。

    Actions 里推分支也会设 GITHUB_REF_NAME（值为 main 之类），旧实现直接把
    它当 tag 比较，导致每次往 main 推 CI 都报「git tag 与 manifest 版本不一致」。
    """
    if os.environ.get("GITHUB_REF_TYPE", "") == "tag":
        return os.environ.get("GITHUB_REF_NAME", "")
    return ""


def utf8_stdout() -> None:
    """Windows 控制台默认 cp1252，直接 print 中文会抛 UnicodeEncodeError。

    脚本里带中文提示（「未提供，跳过」等），在 Windows 上不加这段就会让
    版本校验以 traceback 收场——看起来像版本不一致，其实只是控制台编码。
    """
    for stream in (sys.stdout, sys.stderr):
        try:
            stream.reconfigure(encoding="utf-8", errors="replace")
        except Exception:  # noqa: BLE001 -- 老版本/被重定向时没有 reconfigure
            pass


def main() -> int:
    utf8_stdout()
    parser = argparse.ArgumentParser(description="校验 MusicLibDoc 发布版本一致性")
    parser.add_argument("--tag", default=default_tag(),
                        help="git tag 或版本号；默认读 GITHUB_REF_NAME（仅 tag 触发时），可留空跳过 tag 比较")
    args = parser.parse_args()

    manifest_ver = read_manifest_version()
    go_ver = read_go_version()
    tag_ver = normalize_tag(args.tag) if args.tag else ""

    print(f"manifest : {manifest_ver}")
    print(f"core     : {go_ver}")
    print(f"tag      : {tag_ver or '(未提供，跳过)'}")

    errors = []
    if manifest_ver != go_ver:
        errors.append("fpk/manifest 与 internal/core/helpers.go 版本不一致")
    if tag_ver and tag_ver != manifest_ver:
        errors.append("git tag 与 manifest 版本不一致")
    if errors:
        for e in errors:
            print(f"ERROR: {e}", file=sys.stderr)
        return 1
    print("版本一致性检查通过")
    return 0


if __name__ == "__main__":
    sys.exit(main())
