#!/usr/bin/env python3
"""错误分类门禁：保证 errorResponse.kind 与真实错误码始终对得上。

三条规则：
1. 所有经 WriteErrC 发出的错误码都必须在 internal/core/errkind.go 登记；
2. 已登记的码必须仍然出现在 Go 源码里（防止改码后留下孤儿条目）；
3. 成功备注（intake_note_* / intake_undo_*）不是错误，不能登记。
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


def read_text(path: Path) -> str:
    return path.read_text(encoding="utf-8", errors="replace")


def registered() -> set[str]:
    return set(RE_TABLE.findall(read_text(TABLE)))


def emitted() -> set[str]:
    codes: set[str] = set()
    for path in sorted(HTTP_DIR.glob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        codes.update(RE_EMIT.findall(read_text(path)))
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
            f"WriteErrC 发出了未登记分类的错误码 {code}：请在 internal/core/errkind.go 补一条"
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
