#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""底层原语禁用调用门禁：防止已经收口的系统调用再次散落到业务代码里。

规则只约束生产 Go 文件（跳过 `_test.go` 与 `node_modules`），判定前会去掉注释：
1. `os.Rename(` 只允许出现在 `internal/atomicfs/` 与 `internal/filetx/`：
   跨平台重试、no-replace 与覆盖交换语义由文件事务原语统一处理，业务包直接
   改名会绕过这些保证。
2. `github.com/fsnotify/fsnotify` 与 `fsnotify.NewWatcher(` 只允许出现在
   `internal/jobs/`：目录监听、订阅重建与事件合并由 watcher 单点管理。
3. `filepath.EvalSymlinks(` 只允许出现在路径处理层（`store`、`media`、
   `organize`、`httpapi`）以及按建议拆出的 `internal/pathguard/`；新业务包
   必须通过 `store.RootPolicy` 或 pathguard 原语。
4. `filepath.Walk(` / `filepath.WalkDir(` 只允许 `internal/fswalk/` 与
   `tools/primitive_calls_allowlist.json` 中逐文件登记的例外：新代码不能再长
   出新的目录遍历实现，CUE 专用遍历与独立 CLI 保留。
5. `atomicfs.RenameRetry(` 只允许 `internal/filetx/` 与逐文件登记的例外：
   覆盖已有用户文件必须走 filetx；缓存、端口文件、恢复协议里的既有改名保留。

例外清单 `tools/primitive_calls_allowlist.json` 每条必须带 owner、reason、
review_after；没有理由的例外不允许进入清单。
"""
from __future__ import annotations

from datetime import date
import json
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
EXCEPTIONS = ROOT / "tools" / "primitive_calls_allowlist.json"

RULES: list[tuple[str, re.Pattern[str], tuple[str, ...], str, str | None]] = [
    (
        "os.Rename",
        re.compile(r"\bos\.Rename\s*\("),
        ("internal/atomicfs/", "internal/filetx/"),
        "改名事务必须走 internal/atomicfs 或 internal/filetx 原语",
        None,
    ),
    (
        "fsnotify",
        re.compile(r'"github\.com/fsnotify/fsnotify"|\bfsnotify\.NewWatcher\s*\('),
        ("internal/jobs/",),
        "目录监听只能由 internal/jobs watcher 统一管理",
        None,
    ),
    (
        "filepath.EvalSymlinks",
        re.compile(r"\bfilepath\.EvalSymlinks\s*\("),
        ("internal/store/", "internal/media/", "internal/organize/", "internal/httpapi/", "internal/pathguard/"),
        "新包不能直接解析软链，请使用 store.RootPolicy 或 pathguard 原语",
        None,
    ),
    (
        "filepath.Walk/WalkDir",
        re.compile(r"\bfilepath\.(?:Walk|WalkDir)\s*\("),
        ("internal/fswalk/",),
        "新代码不能新增目录遍历实现：请走 internal/fswalk 或登记逐文件例外",
        "filepath.Walk/WalkDir",
    ),
    (
        "atomicfs.RenameRetry",
        re.compile(r"\batomicfs\.RenameRetry\s*\("),
        ("internal/filetx/",),
        "覆盖已有用户文件必须走 internal/filetx；其它场景需登记逐文件例外",
        "atomicfs.RenameRetry",
    ),
]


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


def rel_posix(path: Path) -> str:
    return path.relative_to(ROOT).as_posix()


def load_exceptions() -> dict[tuple[str, str], dict[str, str]]:
    """读取并校验逐文件例外清单；缺 owner/reason/review_after 直接失败。"""
    if not EXCEPTIONS.exists():
        return {}
    data = json.loads(EXCEPTIONS.read_text(encoding="utf-8"))
    if not isinstance(data, dict):
        raise ValueError("例外清单顶层必须是对象")
    items = data.get("exceptions")
    if not isinstance(items, list):
        raise ValueError("exceptions 必须是数组")
    supported_rules = {rule[4] for rule in RULES if rule[4]}
    result: dict[tuple[str, str], dict[str, str]] = {}
    for idx, item in enumerate(items, 1):
        if not isinstance(item, dict):
            raise ValueError(f"第 {idx} 条例外必须是对象")
        entry: dict[str, str] = {}
        for field in ("rule", "path", "owner", "reason", "review_after"):
            value = item.get(field)
            if not isinstance(value, str) or not value.strip():
                raise ValueError(f"第 {idx} 条例外缺少必填字段 {field}")
            entry[field] = value.strip()
        if entry["rule"] not in supported_rules:
            raise ValueError(f"第 {idx} 条例外的规则 {entry['rule']!r} 不支持开放例外")
        try:
            date.fromisoformat(entry["review_after"])
        except ValueError as exc:
            raise ValueError(
                f"第 {idx} 条例外的 review_after={entry['review_after']!r} 必须是 YYYY-MM-DD"
            ) from exc
        rel = entry["path"].replace("\\", "/")
        if rel.startswith("./"):
            rel = rel[2:]
        if not rel or rel.startswith("/") or ".." in rel.split("/"):
            raise ValueError(f"第 {idx} 条例外的 path 必须是仓库内相对文件路径：{entry['path']!r}")
        key = (entry["rule"], rel)
        if key in result:
            raise ValueError(f"第 {idx} 条例外重复：{entry['rule']} -> {rel}")
        result[key] = entry
    return result


def scan_file(path: Path, exceptions: dict[tuple[str, str], dict[str, str]]) -> list[str]:
    rel = rel_posix(path)
    code = strip_go_comments(path.read_text(encoding="utf-8", errors="replace"))
    hits: list[str] = []
    for name, pattern, allowed, hint, exception_key in RULES:
        if rel.startswith(allowed):
            continue
        if exception_key and (exception_key, rel) in exceptions:
            continue
        for lineno, line in enumerate(code.splitlines(), 1):
            if pattern.search(line):
                hits.append(f"{rel}:{lineno}: 禁止直接调用 {name}（{hint}）")
    return hits


def main() -> int:
    try:
        exceptions = load_exceptions()
    except (ValueError, json.JSONDecodeError) as exc:
        print(f"底层原语禁用调用门禁失败：例外清单无效：{exc}")
        return 1
    bad: list[str] = []
    for base in (ROOT / "internal", ROOT / "cmd"):
        if not base.exists():
            continue
        for path in sorted(base.rglob("*.go")):
            if path.name.endswith("_test.go"):
                continue
            if any(part in {"node_modules", ".git"} for part in path.parts):
                continue
            bad.extend(scan_file(path, exceptions))
    if bad:
        print("底层原语禁用调用门禁失败：")
        for item in bad:
            print("  " + item)
        return 1
    print("底层原语禁用调用门禁通过：原子改名、监听、软链解析、目录遍历与 RenameRetry 调用点均在允许范围内")
    return 0


if __name__ == "__main__":
    sys.exit(main())