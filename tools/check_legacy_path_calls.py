#!/usr/bin/env python3
"""旧路径边界接口门禁：生产代码不得再新增 SafeInside/SafeInsideLoose 调用。

路径规则已统一到 `internal/store.RootPolicy`；两个旧函数只保留给 store 内部
兼容层与历史测试使用。新调用点应使用 `RootPolicy.CheckStrict/CheckLoose`，
并尽量在批处理/请求入口复用同一份策略快照。

作用域：仓库内 `*.go` 生产文件（跳过 `_test.go` 与 `internal/store/`）。
判定：去掉 Go 注释后，源码中出现 `SafeInside(` 或 `SafeInsideLoose(` 即失败。
"""
from __future__ import annotations

import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
STORE_DIR = ROOT / "internal" / "store"
LEGACY_CALL = re.compile(r"\bSafeInside(?:Loose)?\s*\(")


def strip_go_comments(src: str) -> str:
    """把 Go 注释替换成空格，保留换行与字符串字面量，避免注释误报。"""
    out: list[str] = []
    i = 0
    n = len(src)
    state = "code"
    while i < n:
        c = src[i]
        nxt = src[i + 1] if i + 1 < n else ""
        if state == "code":
            if c == "/" and nxt == "/":
                state = "line_comment"
                out.extend("  ")
                i += 2
                continue
            if c == "/" and nxt == "*":
                state = "block_comment"
                out.extend("  ")
                i += 2
                continue
            if c == '"':
                state = "double_quote"
            elif c == "`":
                state = "raw_string"
            elif c == "'":
                state = "rune"
            out.append(c)
            i += 1
            continue
        if state == "line_comment":
            if c == "\n":
                out.append("\n")
                state = "code"
            else:
                out.append(" ")
            i += 1
            continue
        if state == "block_comment":
            if c == "*" and nxt == "/":
                out.extend("  ")
                i += 2
                state = "code"
                continue
            out.append("\n" if c == "\n" else " ")
            i += 1
            continue
        out.append(c)
        if state in ("double_quote", "rune"):
            if c == "\\" and i + 1 < n:
                out.append(src[i + 1])
                i += 2
                continue
            if (state == "double_quote" and c == '"') or (state == "rune" and c == "'"):
                state = "code"
        elif state == "raw_string" and c == "`":
            state = "code"
        i += 1
    return "".join(out)


def scan_file(path: Path) -> list[tuple[int, str]]:
    code = strip_go_comments(path.read_text(encoding="utf-8", errors="replace"))
    hits: list[tuple[int, str]] = []
    for lineno, line in enumerate(code.splitlines(), 1):
        m = LEGACY_CALL.search(line)
        if m:
            hits.append((lineno, m.group(0).split("(")[0]))
    return hits


def main() -> int:
    bad: list[str] = []
    for path in sorted(ROOT.rglob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        try:
            path.relative_to(STORE_DIR)
            continue
        except ValueError:
            pass
        if any(part in {"node_modules", ".git"} for part in path.parts):
            continue
        for lineno, name in scan_file(path):
            bad.append(f"{path.relative_to(ROOT)}:{lineno}: 禁止新增旧接口调用 {name}，请改用 store.RootPolicy")
    if bad:
        print("旧路径接口调用门禁失败：")
        for item in bad:
            print("  " + item)
        return 1
    print("旧路径接口调用门禁通过：生产代码只使用 store.RootPolicy")
    return 0


if __name__ == "__main__":
    sys.exit(main())