#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""版本号提升：一条命令同步发布要改的所有地方。

以前发版要手改 4 处，漏一处就会被 CI 拦在发布前（或更糟：发出去的包版本号
对不上）：

- `internal/core/helpers.go` 的 `const Version`（二进制 --version / 页面显示）
- `fpk/manifest` 的 `version`（FPK 包版本）
- `fpk/manifest` 的 `changelog` 首段（应用商店里的更新说明）
- `CHANGELOG.md` 的 `## <version>` 段落（GitHub Release 正文来源）

脚本只做「同步 + 生成骨架」，不替你写更新内容：CHANGELOG 段落里先放
`--summary` 与升级说明模板，发布前再按实际改动补细节。

用法：
    python tools/bump_version.py 2.3.20 --summary "这一版修复入库通知重复推送"
    python tools/bump_version.py 2.3.20 --summary "……" --dry-run   # 只看计划不落盘

版本号必须是 x.y.z 且严格大于当前版本：防止手滑写回旧版本或原地打转。
"""

import argparse
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
HELPERS = Path("internal") / "core" / "helpers.go"
MANIFEST = Path("fpk") / "manifest"
CHANGELOG = Path("CHANGELOG.md")

# Windows 控制台默认 cp1252，中文提示会 UnicodeEncodeError。
for _stream in (sys.stdout, sys.stderr):
    try:
        _stream.reconfigure(encoding="utf-8", errors="replace")
    except (AttributeError, ValueError):
        pass

VERSION_RE = re.compile(r"^\d+\.\d+\.\d+$")


class BumpError(Exception):
    """可预期的失败：打印中文说明后以 1 退出。"""


def parse_version(text: str) -> tuple:
    text = text.strip()
    if not VERSION_RE.match(text):
        raise BumpError(f"版本号格式应为 x.y.z，实际 {text!r}")
    return tuple(int(x) for x in text.split("."))


def read_file(root: Path, rel: Path) -> str:
    path = root / rel
    if not path.is_file():
        raise BumpError(f"缺少文件：{rel.as_posix()}")
    return path.read_text(encoding="utf-8")


def write_file(root: Path, rel: Path, text: str) -> None:
    # .gitattributes 强制 eol=lf：Windows 上也不能写成 CRLF，否则 diff 全是换行。
    with open(root / rel, "w", encoding="utf-8", newline="\n") as f:
        f.write(text)


def go_version(text: str) -> str:
    m = re.search(r'(?m)^const\s+Version\s*=\s*"([^"]+)"', text)
    if not m:
        raise BumpError("internal/core/helpers.go 里找不到 const Version")
    return m.group(1)


def manifest_version(text: str) -> str:
    m = re.search(r"(?m)^version\s*=\s*(\S+)\s*$", text)
    if not m:
        raise BumpError("fpk/manifest 里找不到 version 字段")
    return m.group(1)


def replace_once(text: str, pattern: str, repl, what: str) -> str:
    # repl 可以是字符串（支持 \g<1> 这类反向引用）或回调函数；含用户输入
    # （如 --summary 里的反斜杠）时必须走回调，避免 re.subn 把 \ 当转义报错。
    new, n = re.subn(pattern, repl, text, count=1, flags=re.MULTILINE)
    if n != 1:
        raise BumpError(f"无法在 {what} 中定位要替换的内容（可能格式已变）")
    return new


def bump_helpers(text: str, version: str) -> str:
    return replace_once(text, r'^(const\s+Version\s*=\s*")[^"]+(")',
                        r"\g<1>" + version + r"\g<2>", "internal/core/helpers.go")


def bump_manifest(text: str, version: str, summary: str) -> str:
    text = replace_once(text, r"^(version\s*=\s*)\S+\s*$", r"\g<1>" + version,
                        "fpk/manifest 的 version")
    # changelog 在应用商店里显示一行，保持与现有字段对齐；摘要里的换行已在校验阶段拒绝。
    return replace_once(text, r"^changelog\s*=.*$",
                        lambda _m: "changelog             = " + version + "：" + summary,
                        "fpk/manifest 的 changelog")


def insert_changelog_section(text: str, version: str, summary: str) -> str:
    heading = f"## {version}"
    for line in text.splitlines():
        if re.match(r"^##(?!#)\s+", line) and line.strip() == heading:
            raise BumpError(f"CHANGELOG.md 里已经存在 {heading} 段落，拒绝覆盖")

    section = (
        f"{heading}\n\n"
        f"{summary}\n\n"
        "### 升级说明\n\n"
        f"- 版本 {version}，可直接覆盖升级；升级前建议备份 `data/`。\n"
    )
    # 新版本插在第一个二级标题之前（也就是导语之后、上一版之上）。
    m = re.search(r"(?m)^##(?!#)\s+", text)
    if m:
        return text[:m.start()] + section + "\n" + text[m.start():]
    return text.rstrip("\n") + "\n\n" + section


def bump(root: Path, version: str, summary: str, dry_run: bool = False) -> list:
    """同步四处版本信息，返回计划/已完成的说明列表。文件操作可用 root 指向临时目录做自测。"""
    version = version.strip()
    summary = summary.strip()
    new = parse_version(version)
    if not summary:
        raise BumpError("必须用 --summary 给出这一版的更新摘要（会写进 fpk/manifest 与 CHANGELOG）")
    if "\n" in summary or "\r" in summary:
        raise BumpError("--summary 只能是一行（manifest 的 changelog 是单行字段）")

    helpers_text = read_file(root, HELPERS)
    manifest_text = read_file(root, MANIFEST)
    changelog_text = read_file(root, CHANGELOG)

    old = go_version(helpers_text)
    man_ver = manifest_version(manifest_text)
    if old != man_ver:
        raise BumpError(
            f"当前版本本身就不一致：helpers.go={old}，fpk/manifest={man_ver}；"
            "先手工对齐再提升，避免把不一致固化下来")
    if new <= parse_version(old):
        raise BumpError(f"新版本 {version} 必须大于当前版本 {old}")

    new_helpers = bump_helpers(helpers_text, version)
    new_manifest = bump_manifest(manifest_text, version, summary)
    new_changelog = insert_changelog_section(changelog_text, version, summary)

    actions = [
        f"internal/core/helpers.go：const Version {old} → {version}",
        f"fpk/manifest：version {man_ver} → {version}，changelog 改为「{version}：{summary}」",
        f"CHANGELOG.md：新增「## {version}」段落（含升级说明模板）",
    ]
    if dry_run:
        return actions
    write_file(root, HELPERS, new_helpers)
    write_file(root, MANIFEST, new_manifest)
    write_file(root, CHANGELOG, new_changelog)
    return actions


def main() -> int:
    parser = argparse.ArgumentParser(description="提升 MusicLibDoc 版本号并同步发布相关文件")
    parser.add_argument("version", help="新版本号，x.y.z，必须大于当前版本")
    parser.add_argument("--summary", required=True, help="这一版的更新摘要（单行）")
    parser.add_argument("--dry-run", action="store_true", help="只打印计划，不写文件")
    args = parser.parse_args()

    try:
        actions = bump(ROOT, args.version, args.summary, args.dry_run)
    except BumpError as e:
        print(f"ERROR: {e}", file=sys.stderr)
        return 1

    print("计划修改：" if args.dry_run else "已修改：")
    for a in actions:
        print(f"  - {a}")
    if not args.dry_run:
        print("下一步：\n"
              "  1. 补全 CHANGELOG.md 里的改动条目（Release 正文直接取这一段）\n"
              "  2. python tools/check_version.py && python tools/release_notes.py --check\n"
              "  3. go test ./cmd/... ./internal/... && go vet ./cmd/... ./internal/...\n"
              "  4. git add . && git commit -m \"release: v%s\" && git tag v%s" % (args.version, args.version))
    return 0


if __name__ == "__main__":
    sys.exit(main())
