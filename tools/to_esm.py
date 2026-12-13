#!/usr/bin/env python3
"""把一个 IIFE 分段机械改成 ES module 源文件（`.esm.js`）。

只做「语法搬家」，不动逻辑：
- 按头部 `@import <ns>: a, b` 生成 `import { a, b } from "./<拥有该 ns 的分段>.js";`
- 删掉 `const { a, b } = MLD.<ns>;` 这类加载期解构（import 已经给了同样的绑定）
- 给 `@export` 列出的顶层 `function` / `const` / `let` / `var` / `class` 加 `export`
- 删掉段尾的 `MLD.<ns> = MLD.<ns> || {}` 与 `Object.assign(MLD.<ns>, {...})`（构建时自动生成）
- 去掉外层 `(function (MLD) {` / `})(window.MLD = window.MLD || {});`

用法：
    python tools/to_esm.py 09g-settings-panels.js [--check]

`--check` 只打印将要做的改动，不写文件。改完记得跑 `build_web.py`、依赖门禁与 E2E。
"""
from __future__ import annotations

import re
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from segment_ns import export_groups  # noqa: E402

SRC = Path(__file__).resolve().parent.parent / "cmd" / "musiclibdoc" / "web-src"

IIFE_HEAD = re.compile(r"^\(function \(MLD\) \{\n", re.M)
IIFE_TAIL = re.compile(r"^\}\)\(window\.MLD = window\.MLD \|\| \{\}\);\n?", re.M)
NS_INIT = re.compile(r"^MLD\.([\w.]+) = MLD\.\1 \|\| \{\};\n", re.M)
ASSIGN = re.compile(r"^Object\.assign\(MLD\.([\w.]+), \{([^}]*)\}\);\n", re.M)
TOP_DEF = re.compile(r"^(?:async\s+)?(?:function\*?|const|let|var|class)\s+([A-Za-z_$][\w$]*)", re.M)


def ns_owner_map(src: Path) -> dict[str, str]:
    out: dict[str, str] = {}
    for p in sorted(src.glob("*.js")):
        for ns, _members in export_groups(p.read_text(encoding="utf-8", errors="replace")):
            out.setdefault(ns, p.name)
    return out


def convert(name: str, src: Path = SRC, check: bool = False) -> int:
    path = src / name
    text = path.read_text(encoding="utf-8", newline="")
    groups = export_groups(text)
    if not groups:
        print(f"{name}: 头部没有 @export，拒绝转换", file=sys.stderr)
        return 1
    if len(groups) > 1:
        print(f"{name}: 头部导出了多个命名空间（{[g[0] for g in groups]}），当前构建包装只支持单命名空间，先不要转", file=sys.stderr)
        return 1
    ns, exports = groups[0]
    if ".esm.js" in name:
        print(f"{name}: 已经是 ES module", file=sys.stderr)
        return 0

    owners = ns_owner_map(src)
    body, problems = text, []

    # 1) 解构 → import（只为头部声明的命名空间生成；其余保留原样）
    declared_ns = set()
    for line in body.splitlines():
        m = re.search(r"@import\s+([\w.]+)\s*:", line)
        if m:
            declared_ns.add(m.group(1))
    imports_out = []
    for line_no, line in enumerate(body.splitlines()):
        m = re.match(r"^const \{\s*([^}]*?)\s*\} = MLD\.([\w.]+);$", line)
        if not m or m.group(2) not in declared_ns:
            continue
        members = ", ".join(x.strip() for x in m.group(1).split(",") if x.strip())
        owner = owners.get(m.group(2))
        if not owner:
            problems.append(f"{name}: 解构 MLD.{m.group(2)}，但没人导出这个命名空间")
            continue
        imports_out.append(f'import {{ {members} }} from "./{owner}";')
        body = body.replace(line + "\n", "", 1)

    # 2) @export 名单里的顶层定义加 export
    for member in exports:
        pat = re.compile(r"^(?:async\s+)?(?:function\*?|const|let|var|class)\s+" + re.escape(member) + r"\b", re.M)
        new_body, n = pat.subn(lambda m: "export " + m.group(0) if not m.group(0).startswith("export") else m.group(0), body, count=1)
        if n == 0:
            problems.append(f"{name}: @export 的 {member} 在文件里找不到顶层定义")
        body = new_body

    # 3) 去掉段尾挂载与 IIFE 包裹
    body = NS_INIT.sub("", body)
    body = ASSIGN.sub("", body)
    body = IIFE_HEAD.sub("", body)
    body = IIFE_TAIL.sub("", body)

    # 4) 头部注释里补一句说明，并插入 import 行
    body = body.lstrip("\n")
    if imports_out:
        m = re.search(r"\*/\n", body)
        if m:
            body = body[: m.end()] + "\n".join(imports_out) + "\n\n" + body[m.end():]
        else:
            body = "\n".join(imports_out) + "\n\n" + body

    body = body.replace(" */\n", " * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。\n */\n", 1)
    body = re.sub(r"\n{3,}", "\n\n", body).rstrip() + "\n"

    if problems:
        for p in problems:
            print(p, file=sys.stderr)
        return 1

    out = src / name.replace(".js", ".esm.js")
    if check:
        print(f"{name}: 将生成 {out.name}（import {len(imports_out)} 条，export {len(exports)} 个）")
        return 0
    out.write_text(body, encoding="utf-8", newline="\n")
    path.unlink()
    # 5) split_web.py 的 CUTS 必须跟着改名，否则 build_web.py 报「拼接顺序与 CUTS 不同」
    split_py = Path(__file__).resolve().parent / "split_web.py"
    if split_py.exists():
        st = split_py.read_text(encoding="utf-8")
        if f'("{name}"' in st:
            split_py.write_text(st.replace(f'("{name}"', f'("{out.name}"'), encoding="utf-8", newline="\n")
            print(f"  split_web.py CUTS 已改名 -> {out.name}")
    print(f"{name} -> {out.name}：import {len(imports_out)} 条，export {len(exports)} 个")
    return 0


if __name__ == "__main__":
    args = [a for a in sys.argv[1:] if not a.startswith("--")]
    if not args:
        print(__doc__)
        raise SystemExit(1)
    rc = 0
    for a in args:
        rc |= convert(a, check="--check" in sys.argv)
    raise SystemExit(rc)
