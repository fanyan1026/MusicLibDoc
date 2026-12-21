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

VALUE_RE = re.compile(r"^export (?:async )?(?:function|const|class) (\w+)", re.M)
TYPE_RE = re.compile(r"^export (?:type|interface) (\w+)", re.M)
WORD = re.compile(r"\b(\w+)\b")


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
    texts = {p: read(p) for p in files}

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
