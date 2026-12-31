#!/usr/bin/env python3
"""旧路径边界接口门禁：生产代码不得再新增 SafeInside/SafeInsideLoose 或
直接 filepath.EvalSymlinks 调用。

路径规则已统一到 `internal/store.RootPolicy` 与 `internal/pathguard`：
- 两个旧 SafeInside 函数只保留给 store 内部兼容层与历史测试使用；
- 符号链接/junction 解析必须走 `internal/pathguard.ResolveSymlinks`（新文件
  尚不存在需要解析父目录时用 `ResolveSymlinksAllowMissing`），只有
  `internal/pathguard/` 自身可以调用 `filepath.EvalSymlinks`。

作用域：仓库内 `*.go` 生产文件（跳过 `_test.go` 与 node_modules）。
"""
from __future__ import annotations

import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
STORE_DIR = ROOT / "internal" / "store"
PATHGUARD_DIR = ROOT / "internal" / "pathguard"
LEGACY_CALL = re.compile(r"\bSafeInside(?:Loose)?\s*\(")
EVAL_SYMLINKS_CALL = re.compile(r"\bfilepath\.EvalSymlinks\s*\(")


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


def scan_file(path: Path) -> list[tuple[int, str, str]]:
    code = strip_go_comments(path.read_text(encoding="utf-8", errors="replace"))
    hits: list[tuple[int, str]] = []
    patterns = [(LEGACY_CALL, "SafeInside"), (EVAL_SYMLINKS_CALL, "filepath.EvalSymlinks")]
    for lineno, line in enumerate(code.splitlines(), 1):
        for pattern, label in patterns:
            m = pattern.search(line)
            if m:
                hits.append((lineno, m.group(0).split("(")[0], label))
    return hits


def main() -> int:
    bad: list[str] = []
    for path in sorted(ROOT.rglob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        try:
            path.relative_to(PATHGUARD_DIR)
            continue
        except ValueError:
            pass
        try:
            path.relative_to(STORE_DIR)
            in_store = True
        except ValueError:
            in_store = False
        if any(part in {"node_modules", ".git"} for part in path.parts):
            continue
        for lineno, name, label in scan_file(path):
            if label == "filepath.EvalSymlinks":
                rel = path.relative_to(ROOT).as_posix()
                bad.append(f"{rel}:{lineno}: 禁止直接调用 filepath.EvalSymlinks，请改用 pathguard.ResolveSymlinks/ResolveSymlinksAllowMissing")
                continue
            if in_store:
                continue
            bad.append(f"{path.relative_to(ROOT)}:{lineno}: 禁止新增旧接口调用 {name}，请改用 store.RootPolicy")
    if bad:
        print("旧路径接口调用门禁失败：")
        for item in bad:
            print("  " + item)
        return 1
    print("旧路径接口调用门禁通过：生产代码只使用 store.RootPolicy 与 pathguard")
    return 0


if __name__ == "__main__":
    sys.exit(main())