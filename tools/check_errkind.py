#!/usr/bin/env python3
"""错误分类门禁：保证 errorResponse.kind 与真实错误码始终对得上。

规则：
1. 所有经 WriteErrC 字面量发出的错误码，以及在结构体/helper 里动态产生、
   最终会作为错误响应返回的错误码（TagEditFail / IntakeError / Prepared /
   批量失败明细 / fix.SetFlag / parseRegionManual），都必须在
   internal/core/errkind.go 登记；
2. 已登记的码必须仍然出现在 Go 源码里（防止改码后留下孤儿条目）；
3. 成功备注（intake_note_* / intake_undo_*）不是错误，不能登记。

动态错误码不是 WriteErrC 字面量，曾经漏掉 19 个；新增动态来源时要同步扩展
这里，不要把它们当成普通字符串漏过去。
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
TABLE = ROOT / "internal" / "core" / "errkind.go"
HTTP_DIR = ROOT / "internal" / "httpapi"
GO_ROOT = ROOT / "internal"

NOTE_PREFIXES = ("intake_note_",)
# intake_undo_* 里只有这几个是成功备注，其余（intake_undo_failed 等）是真正的错误码。
NOTE_CODES = {
    "intake_undo_returned",
    "intake_undo_cover_shared",
    "intake_undo_sidecars_kept",
    "intake_undo_sidecars_leftover",
    "intake_undo_sidecars_moved",
}

RE_TABLE = re.compile(r'"([a-z0-9_]+)":\s+ErrKind(?:Transient|Manual|Fatal)')
# 第一参数不限定变量名：helper 里把它叫 resp/rw/out 时也必须能被发现（曾经只认 w，漏检）。
RE_EMIT = re.compile(r'WriteErrC\(\s*[A-Za-z_][A-Za-z0-9_]*\s*,\s*[^,\n]+,\s*"([a-z0-9_]+)"')
RE_LITERAL = re.compile(r'"([a-z][a-z0-9_]{2,})"')
RE_FIX_FLAG_FAIL = re.compile(r'\breturn\s+false\s*,\s*"([a-z0-9_]+)"')
RE_REGION_PARSE_FAIL = re.compile(r'\breturn\s+""\s*,\s*""\s*,\s*""\s*,\s*"([a-z0-9_]+)"')


def struct_literal_codes(src: str, names: tuple[str, ...], field: str) -> set[str]:
    """提取指定结构体字面量的顶层字符串字段，忽略嵌套结构体里的同名字段。"""
    start_re = re.compile(r"\b(?:" + "|".join(names) + r")\s*\{")
    field_re = re.compile(rf'^\s*{field}\s*:\s*"([a-z0-9_]+)"')
    codes: set[str] = set()
    for m in start_re.finditer(src):
        i = m.end()
        depth = 1
        body_start = i
        while i < len(src) and depth > 0:
            ch = src[i]
            if ch == '"':
                i += 1
                while i < len(src):
                    if src[i] == "\\":
                        i += 2
                        continue
                    if src[i] == '"':
                        i += 1
                        break
                    i += 1
                continue
            if ch == "`":
                end = src.find("`", i + 1)
                i = len(src) if end < 0 else end + 1
                continue
            if ch == "{":
                depth += 1
            elif ch == "}":
                depth -= 1
            i += 1
        body = src[body_start : i - 1]
        for seg in _split_top_level(body):
            hit = field_re.match(seg)
            if hit:
                codes.add(hit.group(1))
    return codes


def _split_top_level(body: str) -> list[str]:
    """按顶层逗号切结构体字面量字段，跳过嵌套括号和字符串。"""
    parts: list[str] = []
    depth = 0
    start = 0
    i = 0
    while i < len(body):
        ch = body[i]
        if ch == '"':
            i += 1
            while i < len(body):
                if body[i] == "\\":
                    i += 2
                    continue
                if body[i] == '"':
                    i += 1
                    break
                i += 1
            continue
        if ch == "`":
            end = body.find("`", i + 1)
            i = len(body) if end < 0 else end + 1
            continue
        if ch in "([{":
            depth += 1
        elif ch in ")]}":
            depth -= 1
        elif ch == "," and depth == 0:
            parts.append(body[start:i])
            start = i + 1
        i += 1
    parts.append(body[start:])
    return parts


def read_text(path: Path) -> str:
    return path.read_text(encoding="utf-8", errors="replace")


def registered() -> set[str]:
    return set(RE_TABLE.findall(read_text(TABLE)))


def emitted() -> set[str]:
    codes: set[str] = set()
    for path in sorted(GO_ROOT.rglob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        src = read_text(path)
        codes.update(RE_EMIT.findall(src))
        codes.update(struct_literal_codes(src, ("TagEditFail", "IntakeError"), "Code"))
        codes.update(struct_literal_codes(src, ("TagEditFailureItem", "OrganizeTagBatchErrorItem"), "ErrorCode"))
        codes.update(struct_literal_codes(src, ("Prepared",), "ErrorCode"))
        if path.parent.name == "fix":
            codes.update(RE_FIX_FLAG_FAIL.findall(src))
        if path.parent.name == "httpapi":
            codes.update(RE_REGION_PARSE_FAIL.findall(src))
    return codes


def all_literals() -> set[str]:
    # 分类表自己不能算数：否则表里的每个码都能在表里匹配到自己，孤儿条目永远查不出来
    # （曾经如此，等于这条规则空转）。
    literals: set[str] = set()
    for path in sorted(GO_ROOT.rglob("*.go")):
        if path.name.endswith("_test.go") or path.resolve() == TABLE.resolve():
            continue
        literals.update(RE_LITERAL.findall(read_text(path)))
    return literals


def main() -> int:
    table = registered()
    if not table:
        print("错误分类门禁失败：errkind.go 里读不到任何分类条目", file=sys.stderr)
        return 1

    problems: list[str] = []

    for code in sorted(emitted() - table):
        problems.append(
            f"错误响应可能发出未登记分类的错误码 {code}：请在 internal/core/errkind.go 补一条"
        )

    literals = all_literals()
    for code in sorted(table - literals):
        problems.append(f"分类表登记了源码中已不存在的错误码 {code}：请删除该条")

    for code in sorted(table):
        if code.startswith(NOTE_PREFIXES) or code in NOTE_CODES:
            problems.append(f"{code} 是成功备注而不是错误，不能登记分类")

    if problems:
        print("错误分类门禁失败：", file=sys.stderr)
        for item in problems:
            print("  - " + item, file=sys.stderr)
        return 1

    print(f"错误分类门禁通过：{len(table)} 个错误码均已登记且与源码一致")
    return 0


if __name__ == "__main__":
    sys.exit(main())
