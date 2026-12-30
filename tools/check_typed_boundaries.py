#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""导出边界动态 map 门禁：业务包公开面不得新增未登记的动态 map 边界。

规范见 docs/MODULES.md：核心领域使用 struct；旧数据转换、持久化 codec、配置
快照与明确标注的 Extra/raw 边界可以使用 map[string]any。重构时把既有基线符号
搬到同包其它文件不会触发失败；新增的配置/迁移边界可在声明前写
`// typed-boundary: <理由>` 显式标注，不必先改基线。未标注的新公开面仍会被拦住。
`any` 与 `interface{}` 两种写法等价，均会被识别。

检查范围：internal/ 下非测试 Go 文件的导出声明——
- 顶层导出函数/方法的签名（参数或返回值含动态 map）；
- 顶层导出 struct 的导出字段、导出 interface 的方法签名；
- 顶层导出类型别名的底层类型。

基线登记在 tools/typed_boundaries_allowlist.json，按语义分为：
- domain：领域适配器/别名、领域 raw map 参数/返回值等类型化债务，只减不增；
- json / config / error：明确保留的 JSON、配置与错误协议边界，允许长期存在；
  非 domain 条目不得用“待类型化/待迁移/评估是否类型化”等债务措辞登记。

基线条目必须带 kind、owner、reason、review_after；没有理由的例外不允许登记。
输出按 domain 与 boundary 分类统计，只要求 domain 项逐步归零。
`--strict` 下基线里已经消失的条目也会失败，要求同步删除白名单条目。
"""

from __future__ import annotations

from collections import Counter
from datetime import date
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
BASELINE_REASON = "历史公开面：待按领域逐步类型化或补充边界理由"
VALID_KINDS = ("domain", "json", "config", "error")
REQUIRED_META = ("kind", "owner", "reason", "review_after")
DEFAULT_OWNER = "fanyan1026"
DEFAULT_REVIEW_AFTER = "2027-12-31"

FUNC_RE = re.compile(r"func\s+(?:\([^)]*\)\s*)?([A-Z][A-Za-z0-9_]*)")
TYPE_STRUCT_RE = re.compile(r"(?m)^type\s+([A-Z][A-Za-z0-9_]*)\s+(struct|interface)\s*\{")
TYPE_ALIAS_RE = re.compile(r"(?m)^type\s+([A-Z][A-Za-z0-9_]*)\s+([^\n{]+)$")
FIELD_RE = re.compile(r"^([A-Z][A-Za-z0-9_]*(?:\s*,\s*[A-Z][A-Za-z0-9_]*)*)\s+(.+)$")
METHOD_RE = re.compile(r"^([A-Z][A-Za-z0-9_]*)\s*\(")
DYNAMIC_MAP_RE = re.compile(
    r"core\.Obj\b|map\s*\[\s*string\s*\]\s*(?:any\b|interface\s*\{\s*\})"
)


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


def has_boundary_annotation(raw_lines: list[str], clean: str, offset: int) -> bool:
    """声明前 3 行内带 typed-boundary 注释，表示这是有意保留的配置/迁移边界。"""
    line_no = clean.count("\n", 0, offset)
    for i in range(max(0, line_no - 3), min(len(raw_lines), line_no + 1)):
        if "typed-boundary:" in raw_lines[i]:
            return True
    return False


def function_symbols(rel: str, raw: str, clean: str) -> list[str]:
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
        if hm and DYNAMIC_MAP_RE.search(header):
            if not has_boundary_annotation(raw.splitlines(), clean, start):
                found.append(f"{rel}:{hm.group(1)}")
    return found


def type_symbols(rel: str, raw: str, clean: str) -> list[str]:
    found: list[str] = []
    covered_starts: set[int] = set()
    for m in TYPE_STRUCT_RE.finditer(clean):
        if has_boundary_annotation(raw.splitlines(), clean, m.start()):
            continue
        name, kind = m.group(1), m.group(2)
        open_idx = m.end() - 1
        close_idx = matching_brace(clean, open_idx)
        covered_starts.add(m.start())
        body = clean[open_idx + 1:close_idx]
        for seg in top_level_segments(body):
            seg = " ".join(seg.split())
            if not DYNAMIC_MAP_RE.search(seg):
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
        if has_boundary_annotation(raw.splitlines(), clean, m.start()):
            continue
        if DYNAMIC_MAP_RE.search(m.group(2)):
            found.append(f"{rel}:{m.group(1)}")
    return found


def collect() -> list[str]:
    symbols: set[str] = set()
    for path in sorted(INTERNAL.rglob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        rel = path.relative_to(ROOT).as_posix()
        raw = path.read_text(encoding="utf-8", errors="ignore")
        clean = strip_go(raw)
        symbols.update(function_symbols(rel, raw, clean))
        symbols.update(type_symbols(rel, raw, clean))
    return sorted(symbols)


def normalize_meta(symbol: str, meta: object) -> dict[str, str]:
    """校验基线条目元数据，避免无理由的例外静默进入清单。"""
    if not isinstance(meta, dict):
        raise ValueError(f"基线条目 {symbol} 必须是包含 {', '.join(REQUIRED_META)} 的对象")
    out: dict[str, str] = {}
    for field in REQUIRED_META:
        value = meta.get(field)
        if not isinstance(value, str) or not value.strip():
            raise ValueError(f"基线条目 {symbol} 缺少必填字段 {field}")
        out[field] = value.strip()
    if out["kind"] not in VALID_KINDS:
        raise ValueError(
            f"基线条目 {symbol} 的 kind={out['kind']!r} 无效，允许值：{'/'.join(VALID_KINDS)}"
        )
    if out["kind"] != "domain" and any(
        phrase in out["reason"] for phrase in ("待后续类型化", "待类型化", "待迁移", "评估是否类型化")
    ):
        raise ValueError(
            f"基线条目 {symbol} 标注为 {out['kind']} 但 reason 仍是待类型化债务，应归类为 domain"
        )
    try:
        date.fromisoformat(out["review_after"])
    except ValueError as exc:
        raise ValueError(
            f"基线条目 {symbol} 的 review_after={out['review_after']!r} 必须是 YYYY-MM-DD"
        ) from exc
    return out


def load_allowlist() -> dict[str, dict[str, str]]:
    if not ALLOWLIST.exists():
        return {}
    data = json.loads(ALLOWLIST.read_text(encoding="utf-8"))
    if not isinstance(data, dict):
        raise ValueError("typed-boundaries 基线顶层必须是对象")
    symbols = data.get("symbols") or {}
    if not isinstance(symbols, dict):
        raise ValueError("typed-boundaries 基线的 symbols 必须是对象")
    return {sym: normalize_meta(sym, meta) for sym, meta in symbols.items()}


def write_baseline(symbols: list[str]) -> None:
    old = load_allowlist()
    entries: dict[str, dict[str, str]] = {}
    for sym in symbols:
        entries[sym] = old.get(
            sym,
            {
                "kind": "domain",
                "owner": DEFAULT_OWNER,
                "reason": BASELINE_REASON,
                "review_after": DEFAULT_REVIEW_AFTER,
            },
        )
    data = {
        "note": "导出边界动态 map 基线：domain 项为领域类型化债务，只减不增；json/config/error 边界长期保留；每项必须带 owner/reason/review_after。",
        "symbols": entries,
    }
    ALLOWLIST.write_text(
        json.dumps(data, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )


def main() -> int:
    args = set(sys.argv[1:])
    symbols = collect()
    if "--list" in args:
        for sym in symbols:
            print(sym)
        print(f"共 {len(symbols)} 项导出边界使用动态 map")
        return 0
    if "--write-baseline" in args:
        write_baseline(symbols)
        print(f"已写入基线：{len(symbols)} 项")
        return 0

    try:
        allow = load_allowlist()
    except (ValueError, json.JSONDecodeError) as exc:
        print(f"导出边界动态 map 门禁失败：基线清单无效：{exc}")
        return 1
    actual = set(symbols)
    allowed = set(allow)
    # 重构常把一个既有符号搬到同包另一个文件：按「包 + 符号名」识别为同一项，
    # 不因文件搬迁强迫修改基线；跨包迁移或新增公开面仍需显式登记/标注。
    def pkg_symbol(item: str) -> tuple[str, str]:
        rel, sym = item.split(":", 1)
        return rel.rsplit("/", 1)[0], sym

    allowed_by_pkg = {pkg_symbol(k): k for k in allowed}
    matched: set[str] = set()
    added: list[str] = []
    for sym in sorted(actual):
        if sym in allowed:
            matched.add(sym)
            continue
        old = allowed_by_pkg.get(pkg_symbol(sym))
        if old is not None:
            matched.add(old)
            continue
        added.append(sym)
    stale = sorted(allowed - matched)

    if added:
        print("导出边界动态 map 门禁失败：业务公开面新增了未登记的动态 map（map[string]any / interface{} / core.Obj）")
        for sym in added:
            print(f"  + {sym}")
        print("请改成类型化 struct；若确属配置/迁移/序列化边界，先说明理由并用 // typed-boundary: <理由> 标注或在基线登记完整元数据。")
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
    kind_counts = Counter(meta["kind"] for meta in allow.values())
    domain_count = kind_counts.get("domain", 0)
    boundary_count = len(allow) - domain_count
    boundary_parts = " / ".join(
        f"{kind} {kind_counts.get(kind, 0)}" for kind in ("json", "config", "error")
    )
    print(
        f"导出边界动态 map 门禁通过：基线 {len(allowed)} 项"
        f"（domain {domain_count} 项；boundary {boundary_count} 项：{boundary_parts}），无新增"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())