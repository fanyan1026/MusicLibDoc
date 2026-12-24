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


class _NoiseStripper:
    """TS/TSX 轻量词法清理：清空注释、字符串、正则和 JSX 文本，保留代码标识符。

    TSX 不是普通 JS 字符串语法：`</div>` 不是正则、JSX 文本里的撇号不是字符串，
    `{...}` 里的表达式又必须保留。这里按 JSX 标签/子节点递归扫描，标签名与
    表达式原样保留，文本与属性值清空，避免把相邻 JSX 代码吞掉或制造假引用。
    """

    TAG_NAME = re.compile(r"[A-Za-z_$][\w$.:-]*")
    REGEX_KEYWORDS = {
        "return", "case", "throw", "typeof", "instanceof", "in", "of",
        "delete", "void", "yield", "await", "else", "do",
    }
    JSX_KEYWORDS = REGEX_KEYWORDS | {"default"}

    def __init__(self, text: str, tsx: bool) -> None:
        self.text = text
        self.n = len(text)
        self.i = 0
        self.out: list[str] = []
        self.tsx = tsx
        self.after_jsx = False

    def blank(self, start: int, end: int) -> None:
        for c in self.text[start:end]:
            if c in "\r\n":
                self.out.append("\n")
        self.out.append(" ")

    def quote_end(self, start: int, quote: str) -> int:
        j = start
        while j < self.n:
            c = self.text[j]
            if c == "\\":
                j += 2
                continue
            if c == quote:
                return j
            if c in "\r\n":
                return -1
            j += 1
        return -1

    def code_tail(self) -> str:
        return "".join(self.out).rstrip()

    def regex_can_start(self) -> bool:
        tail = self.code_tail()
        if not tail:
            return True
        if tail.endswith("=>"):
            return True
        last = tail[-1]
        if last in "=(:,[!&|?{};+-*%~^":
            return True
        m = re.search(r"([A-Za-z_$][\w$]*)$", tail)
        return bool(m and m.group(1) in self.REGEX_KEYWORDS)

    def skip_trivia(self, pos: int) -> int:
        while pos < self.n:
            if self.text[pos] in " \t\r\n":
                pos += 1
                continue
            if self.text.startswith("//", pos):
                pos += 2
                while pos < self.n and self.text[pos] not in "\r\n":
                    pos += 1
                continue
            if self.text.startswith("/*", pos):
                end = self.text.find("*/", pos + 2)
                return self.n if end < 0 else self.skip_trivia(end + 2)
            break
        return pos

    def skip_quoted(self, pos: int) -> int:
        """跳过字符串/模板字面量，返回结束引号后的位置；未闭合返回 -1。"""
        quote = self.text[pos]
        i = pos + 1
        while i < self.n:
            c = self.text[i]
            if c == "\\":
                i += 2
                continue
            if c == quote:
                return i + 1
            if quote != "`" and c in "\r\n":
                return -1
            i += 1
        return -1

    def match_angle_list(self, start: int) -> int:
        """从 `<` 起配平到对应 `>` 之后；忽略字符串/注释与 `=>` 的箭头。"""
        if start >= self.n or self.text[start] != "<":
            return -1
        depth = 0
        i = start
        while i < self.n:
            c = self.text[i]
            if c in "'\"`":
                nxt = self.skip_quoted(i)
                if nxt < 0:
                    return -1
                i = nxt
                continue
            if self.text.startswith("//", i):
                while i < self.n and self.text[i] not in "\r\n":
                    i += 1
                continue
            if self.text.startswith("/*", i):
                end = self.text.find("*/", i + 2)
                if end < 0:
                    return -1
                i = end + 2
                continue
            if c == "<":
                depth += 1
            elif c == ">":
                if i > start and self.text[i - 1] == "=":
                    i += 1
                    continue
                depth -= 1
                if depth == 0:
                    return i + 1
            i += 1
        return -1

    def match_parens(self, start: int) -> int:
        if start >= self.n or self.text[start] != "(":
            return -1
        depth = 0
        i = start
        while i < self.n:
            c = self.text[i]
            if c in "'\"`":
                nxt = self.skip_quoted(i)
                if nxt < 0:
                    return -1
                i = nxt
                continue
            if self.text.startswith("//", i):
                while i < self.n and self.text[i] not in "\r\n":
                    i += 1
                continue
            if self.text.startswith("/*", i):
                end = self.text.find("*/", i + 2)
                if end < 0:
                    return -1
                i = end + 2
                continue
            if c == "(":
                depth += 1
            elif c == ")":
                depth -= 1
                if depth == 0:
                    return i + 1
            i += 1
        return -1

    def looks_like_generic_function_type(self) -> bool:
        """识别 `<T = Default>(...) => ...`、`<const T>(...) => ...` 等泛型函数类型。"""
        after_params = self.match_angle_list(self.i)
        if after_params < 0:
            return False
        k = self.skip_trivia(after_params)
        if k >= self.n or self.text[k] != "(":
            return False
        after_args = self.match_parens(k)
        if after_args < 0:
            return False
        k = self.skip_trivia(after_args)
        return self.text.startswith("=>", k)

    def emit_generic_type_refs(self, start: int, end: int) -> None:
        """保留泛型参数里的类型标识符引用，清掉尖括号与字面量噪声。"""
        inner = self.text[start + 1 : end - 1]
        stripped = _NoiseStripper(inner, tsx=False).run()
        words = re.findall(r"[A-Za-z_$][\w$]*", stripped)
        if words:
            self.out.append(" " + " ".join(words) + " ")
        else:
            self.out.append(" ")

    def looks_like_jsx_start(self) -> bool:
        if not self.tsx or self.i >= self.n or self.text[self.i] != "<":
            return False
        if self.text.startswith("</", self.i):
            return False
        tail = self.code_tail()
        if not self.after_jsx and tail and not tail.endswith("=>"):
            last = tail[-1]
            if last not in "=(:,[!&|?{};+-*%~^":
                m = re.search(r"([A-Za-z_$][\w$]*)$", tail)
                if not (m and m.group(1) in self.JSX_KEYWORDS):
                    return False
        if self.text.startswith("<>", self.i):
            return True
        if self.looks_like_generic_function_type():
            return False
        m = self.TAG_NAME.match(self.text, self.i + 1)
        if not m:
            return False
        j = m.end()
        if j < self.n and self.text[j] == "<":
            end = self.match_angle_list(j)
            if end < 0:
                return False
            j = end
        if j < self.n and self.text[j] not in " \t\r\n>/":
            # `<T,>` 泛型箭头、`<Foo<T>>` 等 TS 语法不是 JSX。
            return False
        if re.match(r"\s+extends\b", self.text[j:]):
            return False
        after_name = self.skip_trivia(j)
        if after_name < self.n and self.text[after_name] == "=":
            return False
        return True

    def scan_jsx_attrs(self) -> bool:
        """扫描开标签属性直到 `>`；返回是否自闭合。"""
        while self.i < self.n:
            ch = self.text[self.i]
            if ch in " \t\r\n":
                self.i += 1
                continue
            if ch == ">":
                self.i += 1
                return False
            if ch == "/" and self.i + 1 < self.n and self.text[self.i + 1] == ">":
                self.i += 2
                return True
            if ch == "{":
                self.i += 1
                self.out.append(" ")
                self.scan_code(stop_on_brace=True)
                continue
            if ch in ("'", '"'):
                end = self.quote_end(self.i + 1, ch)
                if end >= 0:
                    self.blank(self.i, end + 1)
                    self.i = end + 1
                else:
                    self.i += 1
                continue
            j = self.i
            while j < self.n and self.text[j] not in " \t\r\n=>/{<'\"{}":
                j += 1
            if j == self.i:
                self.i += 1
                continue
            # 属性名不是标识符引用（例如 title/className），清空避免假引用。
            self.blank(self.i, j)
            self.i = j
        return True

    def consume_closing_tag(self) -> None:
        self.i += 2
        while self.i < self.n and self.text[self.i] != ">":
            self.i += 1
        if self.i < self.n:
            self.i += 1
        self.out.append(" ")

    def scan_jsx_element(self) -> None:
        if self.text.startswith("<>", self.i):
            self.i += 2
            self.out.append(" ")
            self.scan_jsx_children()
            self.after_jsx = True
            return
        self.i += 1
        m = self.TAG_NAME.match(self.text, self.i)
        if not m:
            self.out.append(" ")
            return
        name = m.group(0)
        # 小写标签是宿主 DOM 元素（div/span/p），不是模块导出引用；保留组件名、
        # 成员组件（motion.div）与 _/$ 开头的组件名。
        if name[0].isupper() or name[0] in "_$" or "." in name:
            self.out.append(" " + name + " ")
        else:
            self.out.append(" ")
        self.i = m.end()
        if self.i < self.n and self.text[self.i] == "<":
            type_end = self.match_angle_list(self.i)
            if type_end > 0:
                self.emit_generic_type_refs(self.i, type_end)
                self.i = type_end
        if self.scan_jsx_attrs():
            self.after_jsx = True
            return
        self.scan_jsx_children()
        self.after_jsx = True

    def scan_jsx_children(self) -> None:
        while self.i < self.n:
            ch = self.text[self.i]
            if ch == "{":
                self.i += 1
                self.out.append(" ")
                self.scan_code(stop_on_brace=True)
                continue
            if ch == "<":
                if self.text.startswith("</", self.i):
                    self.consume_closing_tag()
                    return
                if self.text.startswith("<>", self.i):
                    self.scan_jsx_element()
                    continue
                m = self.TAG_NAME.match(self.text, self.i + 1)
                if m:
                    self.scan_jsx_element()
                    continue
                self.i += 1
                self.out.append(" ")
                continue
            start = self.i
            while self.i < self.n and self.text[self.i] not in "<{":
                self.i += 1
            self.blank(start, self.i)

    def scan_code(self, stop_on_brace: bool = False) -> None:
        depth = 0
        while self.i < self.n:
            ch = self.text[self.i]
            if stop_on_brace:
                if ch == "{":
                    depth += 1
                elif ch == "}":
                    if depth == 0:
                        self.i += 1
                        return
                    depth -= 1
            if ch == "<" and self.looks_like_jsx_start():
                self.scan_jsx_element()
                continue
            if ch == "/" and self.i + 1 < self.n and self.text[self.i + 1] == "/":
                self.i += 2
                while self.i < self.n and self.text[self.i] not in "\r\n":
                    self.i += 1
                continue
            if ch == "/" and self.i + 1 < self.n and self.text[self.i + 1] == "*":
                start = self.i
                self.i += 2
                while self.i + 1 < self.n and not (
                    self.text[self.i] == "*" and self.text[self.i + 1] == "/"
                ):
                    self.i += 1
                self.i = min(self.n, self.i + 2)
                self.blank(start, self.i)
                continue
            if ch in ("'", '"'):
                end = self.quote_end(self.i + 1, ch)
                if end < 0:
                    # 非 JSX 区域里的孤立引号（如文本残留）不跨行吞代码。
                    self.after_jsx = False
                    self.out.append(ch)
                    self.i += 1
                    continue
                self.after_jsx = False
                self.blank(self.i, end + 1)
                self.i = end + 1
                continue
            if ch == "`":
                self.after_jsx = False
                self.i += 1
                while self.i < self.n:
                    if self.text[self.i] == "\\":
                        self.i += 2
                        continue
                    if self.text[self.i] == "`":
                        self.i += 1
                        break
                    if self.text[self.i] == "$" and self.i + 1 < self.n and self.text[self.i + 1] == "{":
                        self.i += 2
                        self.out.append(" ")
                        self.scan_code(stop_on_brace=True)
                        continue
                    if self.text[self.i] in "\r\n":
                        self.out.append("\n")
                    self.i += 1
                self.out.append(" ")
                continue
            if ch == "/" and not self.after_jsx and self.regex_can_start():
                j = self.i + 1
                in_class = False
                closed = False
                while j < self.n:
                    c = self.text[j]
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
                    self.after_jsx = False
                    self.out.append(" ")
                    self.i = j
                    continue
            if not ch.isspace():
                self.after_jsx = False
            self.out.append(ch)
            self.i += 1

    def run(self) -> str:
        self.scan_code()
        return "".join(self.out)


def strip_noise(text: str, tsx: bool = True) -> str:
    """去掉注释、字符串、正则字面量与 TSX 文本，避免其中的名字被误判为引用。

    模板字符串里的 ${...} 与 JSX 属性/子节点里的 {...} 表达式属于代码，必须保留。
    """
    return _NoiseStripper(text, tsx).run()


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
    texts = {p: strip_noise(read(p), tsx=p.suffix == ".tsx") for p in files}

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
