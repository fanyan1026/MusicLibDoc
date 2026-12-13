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
from segment_ns import export_groups, parse_member, side_effect_declared  # noqa: E402

SRC = Path(__file__).resolve().parent.parent / "cmd" / "musiclibdoc" / "web-src"

IIFE_HEAD = re.compile(r"^\(function \(MLD\) \{\n", re.M)
IIFE_TAIL = re.compile(r"^\}\)\(window\.MLD = window\.MLD \|\| \{\}\);\n?", re.M)
# 段内的全局引导行：包回 IIFE 时由构建统一提供，源码里不需要
WINDOW_INIT = re.compile(r"^[ \t]*window\.MLD = window\.MLD \|\| \{\};\n", re.M)
NS_INIT = re.compile(r"^[ \t]*MLD\.([\w.]+) = MLD\.\1 \|\| \{\};\n", re.M)
ASSIGN = re.compile(r"^[ \t]*Object\.assign\(MLD\.([\w.]+), \{([^}]*)\}\);\n", re.M)
# 单成员挂载：`MLD.tree.buildDirTree = buildDirTree;`（和 Object.assign 等价，只是写法不同）
MEMBER_MOUNT = re.compile(r"^[ \t]*MLD\.([\w.]+)\.([A-Za-z_$][\w$]*) = ([A-Za-z_$][\w$]*);\n", re.M)
# 字面量挂载：`MLD.about = { loadVersion, checkUpdateNow };`
LITERAL_MOUNT = re.compile(r"^[ \t]*MLD\.([\w.]+) = \{([^}\n]*)\};\n", re.M)
TOP_DEF = re.compile(r"^(?:async\s+)?(?:function\*?|const|let|var|class)\s+([A-Za-z_$][\w$]*)", re.M)
# 定义种类探测（允许缩进：IIFE 体内的顶层定义常见 0/2 空格缩进两种写法）
DEF_KIND = re.compile(r"^[ \t]*(?:async[ \t]+)?(function\*?|function|class|const|let|var)[ \t]+([A-Za-z_$][\w$]*)(?![A-Za-z0-9_$])", re.M)
# 构建时 import 会被包成 `const { x } = MLD.<ns>;`（加载期快照），
# 所以只允许搬「不可变绑定」：函数、类、const。let/var 是被多处重写的共享状态，搬过去就会读到过期值。
MUTABLE_KINDS = {"let", "var"}


def def_kinds(text: str) -> dict[str, str]:
    out: dict[str, str] = {}
    for m in DEF_KIND.finditer(text):
        out.setdefault(m.group(2), m.group(1))
    return out


def stable_binding(text: str, name: str) -> bool:
    """`let` / `var` 是否其实只有一个绑定（声明那一次，此后从不重新赋值）。

    这类变量的值与「对象引用」相同、身份不变（典型是 `let NOTICE = { msg: "" }`，
    之后只改字段），加载期快照拿到的引用和原全局读到的就是同一个对象，所以可以当 ESM 绑定。
    真正危险的是 `let selected = [...]` 之后整只重新赋值：快照会永远停在旧值。
    """
    assigns = re.findall(r"(?<![\w$.])" + re.escape(name) + r"\s*=(?![=>])", text)
    return len(assigns) <= 1


def member_owner(src: Path, ns: str, member: str) -> str | None:
    """(命名空间, 成员) -> 导出它的分段文件名。"""
    for p in sorted(src.glob("*.js")):
        for g_ns, g_members in export_groups(p.read_text(encoding="utf-8", errors="replace")):
            if g_ns == ns and member in g_members:
                return p.name
    return None


def validate(name: str, src: Path = SRC) -> list[str]:
    """静态可行性检查：不改文件，只报「为什么不能转」。"""
    path = src / name
    if not path.exists():
        return [f"{name}: 文件不存在"]
    if name == "00-i18n.js":
        return ["00-i18n.js: 它是单独产出 i18n.js 的文案表，不进 app.js，不参与 ESM 迁移"]
    text = path.read_text(encoding="utf-8", newline="")
    groups = export_groups(text)
    if not groups and not side_effect_declared(text, name):
        return [f"{name}: 头部没有 @export"]
    reasons: list[str] = []
    kinds = def_kinds(text)

    # ① 导出成员必须是不可变绑定（`main=bindMainEvents` 这种别名按本地名判断）
    for ns, members in groups:
        for spec in members:
            public, local = parse_member(spec)
            kind = kinds.get(local)
            if kind is None:
                reasons.append(f"{name}: @export 的 {spec} 找不到顶层定义 {local}")
                continue
            if kind in MUTABLE_KINDS and not stable_binding(text, local):
                reasons.append(f"{name}: @export 的 {spec} 是 {kind} 且会被重新赋值，不能当 ESM 绑定")
                continue
            if public != local:
                # 别名导出要求文件里确实写着「公共名挂到本地名」，否则转换器会张冠李戴
                mount = re.compile(
                    r"^[ \t]*MLD\." + re.escape(ns) + r"\." + re.escape(public)
                    + r" = " + re.escape(local) + r";[ \t]*$", re.M)
                if not mount.search(text):
                    reasons.append(
                        f"{name}: 别名 {public}={local} 在文件里没有 "
                        f"MLD.{ns}.{public} = {local}; 的挂载行，无法确认对应关系")
    if reasons:
        return reasons

    # ② import 的目标段必须真的 @export 该成员，且同样不可变
    for line in text.splitlines():
        m = re.match(r"^const \{\s*([^}]*?)\s*\} = MLD\.([\w.]+);$", line)
        if not m:
            continue
        target_ns, names = m.group(2), [x.strip() for x in m.group(1).split(",") if x.strip()]
        owner = member_owner(src, target_ns, names[0]) or next(
            (o for o in (member_owner(src, target_ns, n) for n in names) if o), None)
        if not owner:
            reasons.append(f"{name}: 解构 MLD.{target_ns}，但没有任何分段 @export 这些成员")
            continue
        otext = (src / owner).read_text(encoding="utf-8", errors="replace")
        okinds = def_kinds(otext)
        for n in names:
            if member_owner(src, target_ns, n) is None:
                reasons.append(f"{name}: 从 {owner} import 了未导出的 {n}")
            elif okinds.get(n) in MUTABLE_KINDS and not stable_binding(otext, n):
                reasons.append(f"{name}: 同 {owner} 的 {n} 是 {okinds.get(n)} 且会被重新赋值，不能当 ESM 绑定")
    return reasons


def ns_owner_map(src: Path) -> dict[str, str]:
    out: dict[str, str] = {}
    for p in sorted(src.glob("*.js")):
        for ns, _members in export_groups(p.read_text(encoding="utf-8", errors="replace")):
            out.setdefault(ns, p.name)
    return out


def convert(name: str, src: Path = SRC, check: bool = False) -> int:
    path = src / name
    problems_v = validate(name, src)
    if problems_v:
        for p in problems_v:
            print(p, file=sys.stderr)
        return 1
    text = path.read_text(encoding="utf-8", newline="")
    groups = export_groups(text)
    if not groups and not side_effect_declared(text, name):
        print(f"{name}: 头部没有 @export，也不是声明过 @sideeffect 的侧效段，拒绝转换", file=sys.stderr)
        return 1
    if ".esm.js" in name:
        print(f"{name}: 已经是 ES module", file=sys.stderr)
        return 0

    owners = ns_owner_map(src)
    body, problems = text, []

    # 1) 解构 → import（只为头部声明的命名空间生成；其余保留原样）
    #    每个成员单独反查「谁导出它」——同一个命名空间的成员常常分散在多个分段，
    #    按命名空间猜文件会把 import 指向错误的段（构建期会被拦下）。
    declared_ns = set()
    for line in body.splitlines():
        m = re.search(r"@import\s+([\w.]+)\s*:", line)
        if m:
            declared_ns.add(m.group(1))
    imports_out = []
    for line in body.splitlines():
        m = re.match(r"^const \{\s*([^}]*?)\s*\} = MLD\.([\w.]+);$", line)
        if not m or m.group(2) not in declared_ns:
            continue
        members = [x.strip() for x in m.group(1).split(",") if x.strip()]
        by_owner: dict[str, list[str]] = {}
        for member in members:
            owner = member_owner(src, m.group(2), member) or owners.get(m.group(2))
            if not owner:
                problems.append(f"{name}: 解构 MLD.{m.group(2)}，但没人导出这个命名空间")
                continue
            by_owner.setdefault(owner, []).append(member)
        if not by_owner:
            continue
        for owner, names in sorted(by_owner.items()):
            imports_out.append(f'import {{ {", ".join(names)} }} from "./{owner}";')
        body = body.replace(line + "\n", "", 1)

    # 2) @export 名单里的顶层定义加 export；公共名 != 本地名的留下别名导出
    #    一个分段可以导出多个命名空间（01-core 的 core / dom / net / ui），
    #    所以这里逐组处理，不能只取 groups[0]。
    aliased: list[tuple[str, str, str]] = []      # (命名空间, 公共名, 本地名)
    publics_by_ns: dict[str, set[str]] = {}
    exported_locals: set[str] = set()             # 同一成员可能被多个命名空间导出，只加一次 export
    for ns, members in groups:
        pubs: set[str] = set()
        for spec in members:
            public, local = parse_member(spec)
            pubs.add(public)
            if public != local:
                # 本地名保持私有，段尾统一写 `export { local as public };`
                aliased.append((ns, public, local))
                continue
            if local in exported_locals:
                continue
            pat = re.compile(r"^(?:async\s+)?(?:function\*?|const|let|var|class)\s+" + re.escape(local)
                             + r"(?![A-Za-z0-9_$])", re.M)
            new_body, n = pat.subn(lambda m: "export " + m.group(0) if not m.group(0).startswith("export") else m.group(0), body, count=1)
            if n == 0:
                problems.append(f"{name}: @export 的 {public} 在文件里找不到顶层定义")
            body = new_body
            exported_locals.add(local)
        publics_by_ns[ns] = pubs

    # 3) 去掉段尾挂载与 IIFE 包裹（所有被导出的命名空间都要清）
    alias_of = {(ns, public): local for ns, public, local in aliased}

    def ns_init(m):
        return "" if m.group(1) in publics_by_ns else m.group(0)

    def assign_alias(m):
        container = m.group(1)
        if container not in publics_by_ns:
            return m.group(0)
        names = [x.strip().split(":")[0].strip() for x in m.group(2).split(",") if x.strip()]
        return "" if names and all(x in publics_by_ns[container] for x in names) else m.group(0)

    def member_mount(m):
        container, left, right = m.group(1), m.group(2), m.group(3)
        pubs = publics_by_ns.get(container)
        if pubs and left in pubs and alias_of.get((container, left), left) == right:
            return ""
        return m.group(0)

    def literal_mount(m):
        container, members = m.group(1), m.group(2)
        pubs = publics_by_ns.get(container)
        if not pubs:
            return m.group(0)
        names = [x.strip() for x in members.split(",") if x.strip()]
        if names and all(x in pubs for x in names):
            return ""
        return m.group(0)

    body = NS_INIT.sub(ns_init, body)
    body = ASSIGN.sub(assign_alias, body)
    body = MEMBER_MOUNT.sub(member_mount, body)
    body = LITERAL_MOUNT.sub(literal_mount, body)
    body = WINDOW_INIT.sub("", body)
    body = IIFE_HEAD.sub("", body)
    body = IIFE_TAIL.sub("", body)
    # 剥掉包装后正文常常还留着两层缩进；含模板字符串时不敢动（会改到字符串内容）。
    if "`" not in body:
        lines = body.split("\n")
        if all(not l.strip() or l.startswith("  ") for l in lines):
            body = "\n".join(l[2:] if l.startswith("  ") else l for l in lines)

    if aliased:
        body = body.rstrip("\n") + "\n\nexport { " + ", ".join(
            f"{local} as {public}" for _ns, public, local in aliased) + " };\n"

    # 4) 头部注释里补一句说明，并插入 import 行
    body = body.lstrip("\n")
    if imports_out:
        m = re.search(r"\*/\n", body)
        if m:
            body = body[: m.end()] + "\n".join(imports_out) + "\n\n" + body[m.end():]
        else:
            body = "\n".join(imports_out) + "\n\n" + body

    body = body.replace(" */\n", " * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。\n */\n", 1)
    if side_effect_declared(text, name) and "@sideeffect" not in body:
        # 侧效段允许加载期执行，门禁要靠这行标记放行；漏了会在 check_web_globals 里报错。
        body = body.replace(" * 本段源码是 ES module", " * @sideeffect 加载期执行（已进 SIDE_EFFECT_SEGMENTS 名单）\n * 本段源码是 ES module", 1)
    body = re.sub(r"\n{3,}", "\n\n", body).rstrip() + "\n"

    if problems:
        for p in problems:
            print(p, file=sys.stderr)
        return 1

    export_count = sum(len(m) for _, m in groups)
    out = src / name.replace(".js", ".esm.js")
    if check:
        print(f"{name}: 将生成 {out.name}（import {len(imports_out)} 条，export {export_count} 个，"
              f"命名空间 {len(groups)} 个）")
        return 0
    out.write_text(body, encoding="utf-8", newline="\n")
    path.unlink()
    # 5) 其余 ES module 段的 import 说明符指向本段旧文件名，必须跟着改，
    #    否则 build_web.py 会报「import 来自 ... 但没找到对应的分段」。
    renamed = 0
    for p in sorted(src.glob("*.esm.js")):
        st = p.read_text(encoding="utf-8", newline="")
        old_spec, new_spec = f'"./{name}"', f'"./{out.name}"'
        if old_spec in st:
            p.write_text(st.replace(old_spec, new_spec), encoding="utf-8", newline="\n")
            renamed += 1
    if renamed:
        print(f"  已更新 {renamed} 个 ES module 段的 import 说明符")
    # 6) split_web.py 的 CUTS 必须跟着改名，否则 build_web.py 报「拼接顺序与 CUTS 不同」
    split_py = Path(__file__).resolve().parent / "split_web.py"
    if split_py.exists():
        st = split_py.read_text(encoding="utf-8")
        if f'("{name}"' in st:
            split_py.write_text(st.replace(f'("{name}"', f'("{out.name}"'), encoding="utf-8", newline="\n")
            print(f"  split_web.py CUTS 已改名 -> {out.name}")
    print(f"{name} -> {out.name}：import {len(imports_out)} 条，export {export_count} 个，"
          f"命名空间 {len(groups)} 个")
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
