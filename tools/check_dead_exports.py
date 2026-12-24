#!/usr/bin/env python3
"""前端死导出门禁：导出了却没有任何其它模块引用的符号。

作用域只有 `webapp/src` 的 TS/TSX，不检查 Go 导出；Go 的公开面由 `go vet`/评审与
模块依赖门禁把关，不能把本脚本当成 Go 死代码检查。

判定规则
- 值（function / const / class）：除声明文件外，全仓库再没出现过这个名字 → 死导出。
- 类型（type / interface）：同上；但允许「被本文件里另一个仍然存活的类型引用」
  （例如 api/types.ts 的 JobStage 只出现在 Job 的字段里，Job 本身被外部使用，就不算死）。

为什么不直接靠 tsc：`noUnusedLocals` 只管文件内部，导出即视为对外可用，多导出不会报错。

例外登记：tools/dead_exports_allowlist.json 的 symbols 列表（每条都要写 why）。
"""
from __future__ import annotations

import json
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SRC = ROOT / "webapp" / "src"
ALLOWLIST = ROOT / "tools" / "dead_exports_allowlist.json"

VALUE_RE = re.compile(
    r"^export\s+(?:async\s+)?(?:function|const|let|var|class|enum|abstract\s+class)\s+(\w+)", re.M
)
TYPE_RE = re.compile(r"^export\s+(?:type|interface)\s+(\w+)", re.M)
WORD = re.compile(r"\b(\w+)\b")


def strip_noise(text: str) -> str:
    """去掉注释、字符串与正则字面量，避免其中的名字被误判为“有人引用”。

    模板字符串里的 ${...} 表达式属于代码，必须保留；TSX 文本里的撇号（Don't）
    只有在同一行能找到配对引号时才当字符串，否则按普通字符处理，避免吞掉同行代码。
    """
    out: list[str] = []
    i, n = 0, len(text)

    def quote_end(start: int, quote: str) -> int:
        j = start
        while j < n:
            c = text[j]
            if c == "\\":
                j += 2
                continue
            if c == quote:
                return j
            if c in "\r\n":
                return -1
            j += 1
        return -1

    regex_keywords = {
        "return", "case", "throw", "typeof", "instanceof", "in", "of",
        "delete", "void", "yield", "await", "else", "do",
    }

    def regex_can_start() -> bool:
        tail = "".join(out).rstrip()
        if not tail:
            return True
        last = tail[-1]
        if last in "=(:,[!&|?{};+-*%<>~^":
            return True
        m = re.search(r"([A-Za-z_$][\w$]*)$", tail)
        return bool(m and m.group(1) in regex_keywords)

    def scan_code(stop_on_brace: bool = False) -> None:
        nonlocal i
        depth = 0
        while i < n:
            ch = text[i]
            if stop_on_brace:
                if ch == "{":
                    depth += 1
                elif ch == "}":
                    if depth == 0:
                        i += 1
                        return
                    depth -= 1
            if ch == "/" and i + 1 < n and text[i + 1] == "/":
                i += 2
                while i < n and text[i] not in "\r\n":
                    i += 1
                continue
            if ch == "/" and i + 1 < n and text[i + 1] == "*":
                i += 2
                while i + 1 < n and not (text[i] == "*" and text[i + 1] == "/"):
                    if text[i] in "\r\n":
                        out.append("\n")
                    i += 1
                i = min(n, i + 2)
                out.append(" ")
                continue
            if ch in ("'", '"'):
                end = quote_end(i + 1, ch)
                if end < 0:
                    # JSX 文本中的英文撇号等：不要跨行/跨 JSX 吞代码，按普通字符继续扫。
                    out.append(ch)
                    i += 1
                    continue
                # 保留字符串里的换行以维持行号/块结构（正常 JS 字符串不会跨行）。
                for c in text[i:end + 1]:
                    if c in "\r\n":
                        out.append(c)
                i = end + 1
                out.append(" ")
                continue
            if ch == "`":
                i += 1
                while i < n:
                    if text[i] == "\\":
                        i += 2
                        continue
                    if text[i] == "`":
                        i += 1
                        break
                    if text[i] == "$" and i + 1 < n and text[i + 1] == "{":
                        i += 2
                        out.append(" ")
                        scan_code(stop_on_brace=True)
                        continue
                    if text[i] in "\r\n":
                        out.append("\n")
                    i += 1
                out.append(" ")
                continue
            if ch == "/" and regex_can_start():
                j = i + 1
                in_class = False
                closed = False
                while j < n:
                    c = text[j]
                    if c == "\\":
                        j += 2
                        continue
                    if c in "\r\n":
                        break
                    if c == "[":
                        in_class = True
                    elif c == "]":
                        in_class = False
                    elif c == "/" and not in_class:
                        closed = True
                        j += 1
                        break
                    j += 1
                if closed:
                    out.append(" ")
                    i = j
                    continue
            out.append(ch)
            i += 1

    scan_code()
    return "".join(out)


def read(path: Path) -> str:
    return path.read_text(encoding="utf-8")


def type_body(text: str, start: int) -> str:
    """从 `export type X` 起截到声明结束（大括号配平，或第一个分号）。"""
    depth = 0
    started = False
    i = start
    while i < len(text):
        ch = text[i]
        if ch == "{":
            depth += 1
            started = True
        elif ch == "}":
            depth -= 1
            if started and depth == 0:
                return text[start:i + 1]
        elif ch == ";" and not started:
            return text[start:i + 1]
        i += 1
    return text[start:]


def main() -> int:
    files = [p for p in SRC.rglob("*") if p.suffix in (".ts", ".tsx")]
    # 注释/字符串里出现导出名不算引用；模板 `${...}` 里的代码保留。
    texts = {p: strip_noise(read(p)) for p in files}

    allow = {"symbols": []}
    if ALLOWLIST.exists():
        allow = json.loads(ALLOWLIST.read_text(encoding="utf-8"))
    allowed = set(allow.get("symbols", []) or [])

    dead: list[tuple[str, str, str]] = []

    for path, text in texts.items():
        rel = path.relative_to(SRC).as_posix()
        others = "\n".join(t for p, t in texts.items() if p != path)

        values = {m.group(1): m.start() for m in VALUE_RE.finditer(text)}
        types = {m.group(1): m.start() for m in TYPE_RE.finditer(text)}

        for name in values:
            if name in allowed:
                continue
            if not re.search(r"\b" + re.escape(name) + r"\b", others):
                dead.append(("value", name, rel))

        if types:
            bodies = {n: type_body(text, i) for n, i in types.items()}
            live = {n for n in types if re.search(r"\b" + re.escape(n) + r"\b", others)}
            # 存活类型里出现的本文件类型也算活（JobStage 只出现在 Job 的字段里）
            changed = True
            while changed:
                changed = False
                for n in list(live):
                    for x in bodies:
                        if x in live:
                            continue
                        if re.search(r"\b" + re.escape(x) + r"\b", bodies[n]):
                            live.add(x)
                            changed = True
            for name in types:
                if name in allowed or name in live:
                    continue
                dead.append(("type", name, rel))

    if not dead:
        print("前端死导出门禁通过：没有导出了却没人用的符号")
        return 0

    print("发现导出了但没有任何其它模块引用的符号：")
    for kind, name, rel in sorted(dead, key=lambda x: (x[2], x[1])):
        print(f"  {rel}: {name}（{kind}）")
    print("\n处理方式：不用就去掉 export（或整条删除）；确实要给外部用，就在 tools/dead_exports_allowlist.json 登记并写 why。")
    return 1


if __name__ == "__main__":
    sys.exit(main())
