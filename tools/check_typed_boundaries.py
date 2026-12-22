#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""core.Obj 导出边界门禁：业务包公开面不得新增 core.Obj。

规范见 docs/MODULES.md：core.Obj 只允许留在旧数据转换、持久化 codec、迁移与
明确标注的 Extra/raw 边界；新增功能应使用类型化 struct。

检查范围：internal/ 下非测试 Go 文件的导出声明——
- 顶层导出函数/方法的签名（参数或返回值含 core.Obj）；
- 顶层导出 struct 的导出字段、导出 interface 的方法签名；
- 顶层导出类型别名的底层类型。

基线登记在 tools/typed_boundaries_allowlist.json，只能减少，不能增加。
`--strict` 下基线里已经消失的条目也会失败，要求同步删除白名单条目。
"""

from __future__ import annotations

import json
import re
import sys
from pathlib import Path

for _stream in (sys.stdout, sys.stderr):
    try:
        _stream.reconfigure(encoding="utf-8")
    except (AttributeError, ValueError):
        pass

ROOT = Path(__file__).resolve().parent.parent
INTERNAL = ROOT / "internal"
ALLOWLIST = ROOT / "tools" / "typed_boundaries_allowlist.json"
BASELINE_REASON = "r26 类型边界基线：历史公开面，待按领域逐步类型化"

FUNC_RE = re.compile(r"func\s+(?:\([^)]*\)\s*)?([A-Z][A-Za-z0-9_]*)")
TYPE_STRUCT_RE = re.compile(r"(?m)^type\s+([A-Z][A-Za-z0-9_]*)\s+(struct|interface)\s*\{")
TYPE_ALIAS_RE = re.compile(r"(?m)^type\s+([A-Z][A-Za-z0-9_]*)\s+([^\n{]+)$")
FIELD_RE = re.compile(r"^([A-Z][A-Za-z0-9_]*(?:\s*,\s*[A-Z][A-Za-z0-9_]*)*)\s+(.+)$")
METHOD_RE = re.compile(r"^([A-Z][A-Za-z0-9_]*)\s*\(")


def strip_go(src: str) -> str:
    """把注释、字符串和 rune 字面量替换成空格，保留换行与字符位置。"""
    out: list[str] = []
    i, n = 0, len(src)
    state = "code"
    while i < n:
        ch = src[i]
        nxt = src[i + 1] if i + 1 < n else ""
        if state == "code":
            if ch == "/" and nxt == "/":
                out.append("  ")
                i += 2
                while i < n and src[i] != "\n":
                    out.append(" ")
                    i += 1
                continue
            if ch == "/" and nxt == "*":
                out.append("  ")
                i += 2
                while i < n:
                    if src[i] == "*" and i + 1 < n and src[i + 1] == "/":
                        out.append("  ")
                        i += 2
                        break
                    out.append("\n" if src[i] == "\n" else " ")
                    i += 1
                continue
            if ch == '"':
                state = "str"
                out.append(" ")
                i += 1
                continue
            if ch == "`":
                state = "raw"
                out.append(" ")
                i += 1
                continue
            if ch == "'":
                state = "rune"
                out.append(" ")
                i += 1
                continue
            out.append(ch)
            i += 1
            continue
        # 字面量内部：保留换行，其余抹成空格
        if state == "str":
            if ch == "\\":
                out.append("  ")
                i += 2
                continue
            if ch == '"':
                state = "code"
            out.append("\n" if ch == "\n" else " ")
            i += 1
            continue
        if state == "raw":
            if ch == "`":
                state = "code"
            out.append("\n" if ch == "\n" else " ")
            i += 1
            continue
        if state == "rune":
            if ch == "\\":
                out.append("  ")
                i += 2
                continue
            if ch == "'":
                state = "code"
            out.append("\n" if ch == "\n" else " ")
            i += 1
            continue
    return "".join(out)


def matching_brace(text: str, open_idx: int) -> int:
    depth = 0
    for i in range(open_idx, len(text)):
        ch = text[i]
        if ch == "{":
            depth += 1
        elif ch == "}":
            depth -= 1
            if depth == 0:
                return i
    return len(text) - 1


def top_level_segments(body: str) -> list[str]:
    """按顶层换行/分号切出 struct/interface 直接成员。"""
    segments: list[str] = []
    depth = 0
    start = 0
    for i, ch in enumerate(body):
        if ch in "{[(":
            depth += 1
        elif ch in "}])":
            depth = max(0, depth - 1)
        elif ch in "\n;" and depth == 0:
            seg = body[start:i].strip()
            if seg:
                segments.append(seg)
            start = i + 1
    tail = body[start:].strip()
    if tail:
        segments.append(tail)
    return segments


def function_symbols(rel: str, clean: str) -> list[str]:
    found: list[str] = []
    for m in re.finditer(r"(?m)^func\s+", clean):
        start = m.start()
        depth_paren = depth_bracket = 0
        i = start
        body_start = -1
        while i < len(clean):
            ch = clean[i]
            if ch == "(":
                depth_paren += 1
            elif ch == ")":
                depth_paren = max(0, depth_paren - 1)
            elif ch == "[":
                depth_bracket += 1
            elif ch == "]":
                depth_bracket = max(0, depth_bracket - 1)
            elif ch == "{" and depth_paren == 0 and depth_bracket == 0:
                body_start = i
                break
            elif ch == "\n" and depth_paren == 0 and depth_bracket == 0 and i > start + 20:
                # 无函数体声明（极少见）：以换行为签名结束
                body_start = i
                break
            i += 1
        header = clean[start:body_start if body_start >= 0 else len(clean)]
        hm = FUNC_RE.match(header)
        if hm and "core.Obj" in header:
            found.append(f"{rel}:{hm.group(1)}")
    return found


def type_symbols(rel: str, clean: str) -> list[str]:
    found: list[str] = []
    covered_starts: set[int] = set()
    for m in TYPE_STRUCT_RE.finditer(clean):
        name, kind = m.group(1), m.group(2)
        open_idx = m.end() - 1
        close_idx = matching_brace(clean, open_idx)
        covered_starts.add(m.start())
        body = clean[open_idx + 1:close_idx]
        for seg in top_level_segments(body):
            seg = " ".join(seg.split())
            if "core.Obj" not in seg:
                continue
            if kind == "struct":
                fm = FIELD_RE.match(seg)
                if fm:
                    for fname in fm.group(1).split(","):
                        found.append(f"{rel}:{name}.{fname.strip()}")
            else:
                mm = METHOD_RE.match(seg)
                if mm:
                    found.append(f"{rel}:{name}.{mm.group(1)}")
    for m in TYPE_ALIAS_RE.finditer(clean):
        if m.start() in covered_starts:
            continue
        if "core.Obj" in m.group(2):
            found.append(f"{rel}:{m.group(1)}")
    return found


def collect() -> list[str]:
    symbols: set[str] = set()
    for path in sorted(INTERNAL.rglob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        rel = path.relative_to(ROOT).as_posix()
        clean = strip_go(path.read_text(encoding="utf-8", errors="ignore"))
        symbols.update(function_symbols(rel, clean))
        symbols.update(type_symbols(rel, clean))
    return sorted(symbols)


def load_allowlist() -> dict[str, str]:
    if not ALLOWLIST.exists():
        return {}
    data = json.loads(ALLOWLIST.read_text(encoding="utf-8"))
    return dict(data.get("symbols") or {})


def write_baseline(symbols: list[str]) -> None:
    old = load_allowlist()
    data = {
        "note": "core.Obj 导出边界基线：只减不增；类型化后删除对应条目。",
        "symbols": {sym: old.get(sym, BASELINE_REASON) for sym in symbols},
    }
    ALLOWLIST.write_text(
        json.dumps(data, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )


def collect_raw_maps() -> list[str]:
    """生产代码只允许 core/raw_types.go 定义统一 RawObj 边界，其余位置禁止裸 map。"""
    found: list[str] = []
    allowed = "internal/core/raw_types.go"
    for base in (ROOT / "cmd", INTERNAL):
        if not base.exists():
            continue
        for path in sorted(base.rglob("*.go")):
            if path.name.endswith("_test.go"):
                continue
            rel = path.relative_to(ROOT).as_posix()
            if rel == allowed:
                continue
            clean = strip_go(path.read_text(encoding="utf-8", errors="ignore"))
            if "map[string]any" in clean:
                found.append(rel)
    return found


def main() -> int:
    args = set(sys.argv[1:])
    raw_maps = collect_raw_maps()
    if raw_maps:
        print("动态对象边界门禁失败：core/raw_types.go 之外出现裸 map[string]any")
        for rel in raw_maps:
            print(f"  + {rel}")
        print("请改用领域 struct；确属历史 JSON/配置动态对象时使用 core.RawObj 或各包命名别名。")
        return 1
    symbols = collect()
    if "--list" in args:
        for sym in symbols:
            print(sym)
        print(f"共 {len(symbols)} 项导出边界使用 core.Obj")
        return 0
    if "--write-baseline" in args:
        write_baseline(symbols)
        print(f"已写入基线：{len(symbols)} 项")
        return 0

    allow = load_allowlist()
    actual = set(symbols)
    allowed = set(allow)
    added = sorted(actual - allowed)
    stale = sorted(allowed - actual)

    if added:
        print("core.Obj 导出边界门禁失败：业务公开面新增了 core.Obj")
        for sym in added:
            print(f"  + {sym}")
        print("请改成类型化 struct；若确属迁移/序列化边界，先评审并说明理由再登记基线。")
        return 1
    if stale:
        print(f"提示：基线中有 {len(stale)} 项已经不再使用，可删除：")
        for sym in stale[:20]:
            print(f"  - {sym}")
        if len(stale) > 20:
            print(f"  ... 其余 {len(stale) - 20} 项")
        if "--strict" in args:
            print("严格模式要求同步删除失效的基线条目。")
            return 1
    print(f"core.Obj 导出边界门禁通过：基线 {len(allowed)} 项，无新增")
    return 0


if __name__ == "__main__":
    sys.exit(main())