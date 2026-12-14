#!/usr/bin/env python3
"""分段依赖门禁：把 web-src 的隐式 MLD 依赖变成可检查的显式契约。

检查两件事（都是拆段时真实踩过的坑）：
1. 引用了不存在的成员：代码里出现 MLD.dom.x / MLD.jobs.y，但没有任何分段导出它。
2. 加载时解构晚加载段：段首 `const { a } = MLD.x;` 而导出该成员的段排在后面，
   运行时会拿到 undefined。

另外 `--graph` 会打印段间依赖边（谁引用了谁的哪个成员），可直接作为未来
ES module `import` 表的草稿；`--verbose` 打印每个命名空间的成员来源。
注意边是「运行时调用」语义，环路（A 调 B、B 调 A）在 IIFE 阶段是合法的，
只有「加载时解构」才必须无环。

第三项检查是「显式依赖声明」：段间依赖必须写在 web-src/deps.json 里。
deps.json 由 `--write-manifest` 生成（内容就是当前真实依赖边），此后任何
新增跨段依赖都得先声明再落地——这样依赖变化在 diff 里可见、可审，
也是将来改 ES module 时的 import 表。声明了不用、或用了没声明，都算失败。

退出码 1 表示有问题。用法：
    python tools/check_segment_deps.py [--verbose] [--graph] [--cycles]
    python tools/check_segment_deps.py --write-manifest   # 重新生成 deps.json
    python tools/check_segment_deps.py --cycles-baseline  # 重写环基线（只能在上限收敛时跑）
    python tools/check_segment_deps.py --cycles-check     # 环基线门禁：新进环 / 环变大即失败

`--cycles` 输出「互相依赖的分段组」（Tarjan 强连通分量）以及不在任何环里的分段，
用来判断哪一段适合先做 ES module 试点：只有无环段才能安全地改成 import。
`--cycles-check` 把这件事变成机械规则：tools/cycles_baseline.txt 记录每段所在环的大小，
新段进环或环变大直接失败，离开环只提示「可以收缩基线」，避免重构时悄悄把环做大。
"""
from __future__ import annotations

import json
import re
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from segment_ns import export_groups, namespace_map, parse_member  # noqa: E402
from segment_order import load_order  # noqa: E402

WEB_SRC = Path(__file__).resolve().parent.parent / "cmd" / "musiclibdoc" / "web-src"
DEPS_JSON = WEB_SRC / "deps.json"
CYCLES_TXT = Path(__file__).resolve().parent / "cycles_baseline.txt"

# 唯一全局入口对象，允许它自己是全局。
ROOT = "MLD"

# 纯数据体命名空间：成员是可变状态（不是函数接口）。
# 它们由 00-state 初始化，别处只是读写字段；把「写字段」当成「导出接口」会让
# 同一份状态在多个分段之间凭空生成互相依赖的边（设置面板与抽屉就是这样成环的）。
DATA_CONTAINERS = {"shared"}

IDENT = r"[A-Za-z_$][\w$]*"
CONTAINER_PATH = r"(?:" + IDENT + r"(?:\." + IDENT + r")*)"
ASSIGN_OPEN = re.compile(r"Object\.assign\(\s*MLD\.(" + CONTAINER_PATH + r")\s*,\s*\{")
CONTAINER_INIT = re.compile(r"MLD\.(" + CONTAINER_PATH + r")\s*=\s*MLD\.\1\s*\|\|")
# `MLD.x = MLD.x || { hooks: [] }`：容器初始化时顺带写了初始成员
CONTAINER_INIT_LITERAL = re.compile(r"MLD\.(" + CONTAINER_PATH + r")\s*=\s*MLD\.\1\s*\|\|\s*\{")
# `MLD.state = S;`：容器是外部对象（数据体），成员无法静态枚举，按不透明容器放行。
# 只认单段路径 —— 否则 `MLD.ui.showModal = showModal;` 会被误判成
# 「把 showModal 这个容器交给外部对象」，凭空造出一个 ui.showModal 命名空间。
CONTAINER_OPAQUE = re.compile(r"MLD\.(" + IDENT + r")\s*=\s*(" + IDENT + r")\s*;")
LITERAL_INIT = re.compile(r"MLD\.(" + CONTAINER_PATH + r")\s*=\s*\{")
MEMBER_ASSIGN = re.compile(
    r"MLD\.(" + CONTAINER_PATH + r")\.(" + IDENT + r")\s*=(?![=>])"
)
REF = re.compile(r"MLD(\??\.(?:" + IDENT + r")){1,3}")
LOAD_DESTRUCTURE = re.compile(r"^\s*const\s*\{([^}]*)\}\s*=\s*MLD\.(" + CONTAINER_PATH + r")\s*;")
# 分段头部的显式依赖声明（为 ES module 的 import/export 铺路）
HEADER_IMPORT = re.compile(r"^\s*\*?\s*@import\s+(" + CONTAINER_PATH + r")\s*:\s*(.+?)\s*$", re.M)
HEADER_EXPORT = re.compile(r"^\s*\*?\s*@export\s+(" + CONTAINER_PATH + r")\s*:\s*(.+?)\s*$", re.M)


def header_decls(text: str) -> tuple[set[str], set[str]]:
    """解析头部 @import / @export：返回 (引用 "容器.成员" 集合, 导出 "容器.成员" 集合)。"""
    imports, exports = set(), set()
    for m in HEADER_IMPORT.finditer(text):
        for name in m.group(2).split(","):
            name = name.strip()
            if name:
                imports.add(f"{m.group(1)}.{name}")
    for m in HEADER_EXPORT.finditer(text):
        for name in m.group(2).split(","):
            name = name.strip()
            if name:
                # 头部可能写 `main=bindMainEvents`，声明集合里记公共名
                exports.add(f"{m.group(1)}.{parse_member(name)[0]}")
    return imports, exports


def brace_block(text: str, open_idx: int) -> str:
    """从 `{` 位置起返回匹配的块内容（跳过字符串与注释，避免括号误判）。"""
    depth = 0
    i = open_idx
    quote = ""
    while i < len(text):
        ch = text[i]
        if quote:
            if ch == "\\":
                i += 2
                continue
            if ch == quote:
                quote = ""
            i += 1
            continue
        if ch in "\"'`":
            quote = ch
            i += 1
            continue
        if ch == "/" and i + 1 < len(text) and text[i + 1] == "/":
            while i < len(text) and text[i] != "\n":
                i += 1
            continue
        if ch == "/" and i + 1 < len(text) and text[i + 1] == "*":
            end = text.find("*/", i + 2)
            i = len(text) if end < 0 else end + 2
            continue
        if ch == "{":
            depth += 1
        elif ch == "}":
            depth -= 1
            if depth == 0:
                return text[open_idx + 1 : i]
        i += 1
    return ""


def split_top_level(block: str) -> list[str]:
    """按深度 0 的逗号切分，字符串/括号内的逗号不算。"""
    parts, buf, depth, quote = [], "", 0, ""
    i = 0
    while i < len(block):
        ch = block[i]
        if quote:
            buf += ch
            if ch == "\\" and i + 1 < len(block):
                buf += block[i + 1]
                i += 2
                continue
            if ch == quote:
                quote = ""
            i += 1
            continue
        if ch in "\"'`":
            quote = ch
            buf += ch
            i += 1
            continue
        if ch in "([{":
            depth += 1
        elif ch in ")]}":
            depth -= 1
        if ch == "," and depth == 0:
            parts.append(buf)
            buf = ""
        else:
            buf += ch
        i += 1
    if buf.strip():
        parts.append(buf)
    return parts


def members_of_block(block: str) -> list[str]:
    """Object.assign 简写、`a: b`、对象字面量键、`...spread` 都要能取到成员名。"""
    names = []
    for part in split_top_level(block):
        part = part.strip()
        if not part or part.startswith("..."):
            continue
        m = re.match(r"^(" + IDENT + r")\s*(?::|$)", part)
        if m:
            names.append(m.group(1))
    return names


# ES module 段（*.esm.js）：真 import / export，构建时由 build_web.py 包回 IIFE
ESM_IMPORT_LINE = re.compile(r"^import\s*\{([^}]*)\}\s*from\s*[\"']([^\"']+)[\"']\s*;", re.M)
ESM_EXPORT_NAME = re.compile(
    r"^export\s+(?:async\s+)?(?:function\*?|const|let|var|class)\s+([A-Za-z_$][\w$]*)", re.M)
# `export { bindMainEvents as main };`：公共名 != 本地名的导出写法
ESM_EXPORT_ALIAS = re.compile(r"^export\s*\{([^}]*)\}\s*;", re.M)


def esm_export_names(text: str) -> set[str]:
    """ES module 段里真正导出的名字（含 `export { a as b }` 的公共名）。"""
    names = set(ESM_EXPORT_NAME.findall(text))
    for m in ESM_EXPORT_ALIAS.finditer(text):
        for item in m.group(1).split(","):
            item = item.strip()
            if not item:
                continue
            names.add(item.split("as")[-1].strip() if " as " in item else item)
    return names


def esm_export_alias_map(path: Path) -> dict[str, str]:
    """`export { local as public }` 的公共名 -> 本地名；没有别名的导出不进表。

    头部声明必须保住 `public=local` 这种写法：`ns_attach_lines` 就是照它生成
    `Object.assign(MLD.events, { jobs: bindJobsEvents })` 的，丢成裸名会变成 `{ jobs }`，
    产物里直接 ReferenceError（`bindJobsEvents` 定义了却没人用、`jobs` 未定义）。
    """
    out: dict[str, str] = {}
    for m in ESM_EXPORT_ALIAS.finditer(path.read_text(encoding="utf-8", errors="replace")):
        for item in m.group(1).split(","):
            item = item.strip()
            if " as " in item:
                local, public = (x.strip() for x in item.split(" as ", 1))
                if public and local:
                    out[public] = local
    return out


def is_esm(name: str) -> bool:
    return name.endswith(".esm.js")


def esm_exports(path: Path) -> dict[str, set[str]]:
    """ES module 段的导出：头部可能声明多个命名空间，成员以代码里的 `export` 为准。"""
    text = path.read_text(encoding="utf-8", errors="replace")
    in_code = esm_export_names(text)
    out: dict[str, set[str]] = {}
    for ns, members in export_groups(text):
        kept = set()
        for spec in members:
            public, local = parse_member(spec)
            # 有别名时，代码里导出的是本地名（`export { local as public }`）
            if public in in_code or local in in_code:
                kept.add(public)
        out[ns] = kept
    return out


def esm_imports(path: Path) -> list[tuple[list[str], str]]:
    text = path.read_text(encoding="utf-8", errors="replace")
    return [([x.strip() for x in m.group(1).split(",") if x.strip()], m.group(2).strip())
            for m in ESM_IMPORT_LINE.finditer(text)]


def scan_file(path: Path) -> tuple[dict[str, set[str]], set[str], set[str]]:
    """返回 (导出 map: 容器 -> 成员集合, 容器集合, 不透明容器集合)。"""
    text = path.read_text(encoding="utf-8", errors="replace")
    exports: dict[str, set[str]] = {}
    containers: set[str] = set()
    opaque: set[str] = set()
    # 容器初始化（`MLD.a = MLD.a || {}`）与成员赋值（`MLD.a.b = ...`）的匹配区间有重叠，
    # 先记下来，成员赋值里跳过这些位置。
    init_spans: list[tuple[int, int]] = []

    for m in CONTAINER_INIT.finditer(text):
        containers.add(m.group(1))
        exports.setdefault(m.group(1), set())
        init_spans.append((m.start(), m.end()))

    for m in CONTAINER_INIT_LITERAL.finditer(text):
        container = m.group(1)
        containers.add(container)
        block = brace_block(text, m.end() - 1)
        exports.setdefault(container, set()).update(members_of_block(block))

    for m in LITERAL_INIT.finditer(text):
        container = m.group(1)
        containers.add(container)
        block = brace_block(text, m.end() - 1)
        exports.setdefault(container, set()).update(members_of_block(block))

    for m in CONTAINER_OPAQUE.finditer(text):
        container = m.group(1)
        containers.add(container)
        exports.setdefault(container, set())
        opaque.add(container)

    for m in ASSIGN_OPEN.finditer(text):
        container = m.group(1)
        containers.add(container)
        block = brace_block(text, m.end() - 1)
        exports.setdefault(container, set()).update(members_of_block(block))

    for m in MEMBER_ASSIGN.finditer(text):
        container, member = m.group(1), m.group(2)
        # `MLD.x.y = MLD.x.y || {}` 是二级命名空间的创建，不是「导出成员」：
        # 把它当成员会让同一个二级命名空间既是成员又是容器，头部声明只能写成
        # `@export x: y, y.z` 这种别扭形式。
        if any(s <= m.start() < e for s, e in init_spans):
            continue
        containers.add(container)
        exports.setdefault(container, set()).add(member)

    return exports, containers, opaque


def manifest_of(edges: dict[tuple[str, str], set[str]]) -> dict[str, dict[str, list[str]]]:
    """把边表整理成 deps.json 的稳定结构：使用方 -> 定义方 -> [成员]。"""
    out: dict[str, dict[str, list[str]]] = {}
    for (src, dst), members in sorted(edges.items()):
        out.setdefault(src, {})[dst] = sorted(members)
    return dict(sorted(out.items()))


def read_manifest() -> dict[str, dict[str, list[str]]]:
    try:
        raw = json.loads(DEPS_JSON.read_text(encoding="utf-8"))
    except FileNotFoundError:
        return {}
    except json.JSONDecodeError as e:
        print(f"deps.json 解析失败：{e}", file=sys.stderr)
        return {}
    segs = raw.get("segments") or {}
    return {k: {d: list(v) for d, v in sorted(val.items())} for k, val in sorted(segs.items())}


def check_manifest(edges: dict[tuple[str, str], set[str]]) -> list[str]:
    """声明的必须用、用的必须声明：两边做差集。"""
    actual = manifest_of(edges)
    declared = read_manifest()
    out: list[str] = []
    for src in sorted(set(actual) | set(declared)):
        a, d = actual.get(src, {}), declared.get(src, {})
        for dst in sorted(set(a) | set(d)):
            used, said = set(a.get(dst, [])), set(d.get(dst, []))
            for mem in sorted(used - said):
                out.append(f"{src} -> {dst}: 新增依赖 {mem} 未声明（确认后跑 --write-manifest）")
            for mem in sorted(said - used):
                out.append(f"{src} -> {dst}: deps.json 声明了 {mem}，但代码已不再使用")
    return out


def strongly_connected(nodes: list[str], edges: dict[tuple[str, str], set[str]]):
    """Tarjan：返回规模 >=2 或带自环的强连通分量（即「互相依赖」的分段组）。"""
    adj: dict[str, list[str]] = {n: [] for n in nodes}
    self_loops: set[str] = set()
    for (src, dst) in edges:
        if src == dst:
            self_loops.add(src)
        elif dst in adj:
            adj[src].append(dst)
    index: dict[str, int] = {}
    low: dict[str, int] = {}
    stack: list[str] = []
    on_stack: set[str] = set()
    result = []
    counter = [0]

    def walk(v: str) -> None:
        index[v] = low[v] = counter[0]
        counter[0] += 1
        stack.append(v)
        on_stack.add(v)
        for w in adj[v]:
            if w not in index:
                walk(w)
                low[v] = min(low[v], low[w])
            elif w in on_stack:
                low[v] = min(low[v], index[w])
        if low[v] == index[v]:
            comp = []
            while True:
                w = stack.pop()
                on_stack.discard(w)
                comp.append(w)
                if w == v:
                    break
            if len(comp) > 1 or comp[0] in self_loops:
                result.append(sorted(comp))

    for n in nodes:
        if n not in index:
            walk(n)
    return result


def build_header(name: str, exports_by_file: dict[str, set[str]],
                 refs_by_file: dict[str, set[str]],
                 aliases: dict[str, str] | None = None) -> tuple[list[str], set[str], set[str]]:
    """生成某段的头部声明：返回 (行列表, 引用集合, 导出集合)。

    行顺序固定：@export 在前（按命名空间字母序），@import 在后。
    别名的导出写成 `公共名=本地名`，构建时靠它生成 `{ 公共名: 本地名 }` 的挂载语句。
    """
    aliases = aliases or {}
    lines: list[str] = []
    ex_ns: dict[str, list[str]] = {}
    im_ns: dict[str, list[str]] = {}
    for item in sorted(exports_by_file.get(name, set())):
        c, mem = item.split(".", 1)
        local = aliases.get(mem)
        ex_ns.setdefault(c, []).append(f"{mem}={local}" if local and local != mem else mem)
    for item in sorted(refs_by_file.get(name, set())):
        c, mem = item.split(".", 1)
        im_ns.setdefault(c, []).append(mem)
    for c in sorted(ex_ns):
        lines.append(f" * @export {c}: {', '.join(ex_ns[c])}")
    for c in sorted(im_ns):
        lines.append(f" * @import {c}: {', '.join(im_ns[c])}")
    return lines, set(refs_by_file.get(name, set())), set(exports_by_file.get(name, set()))


def write_header(path: Path, lines: list[str]) -> bool:
    """把头部声明写进分段文件：已有声明就地替换，没有就追加到开头注释块末尾。"""
    if not lines:
        return False
    text = path.read_text(encoding="utf-8")
    nl = "\r\n" if "\r\n" in text else "\n"
    decl_re = re.compile(r"^[ \t]*\*[ \t]*@(?:import|export)[ \t].*(?:\r?\n|$)", re.M)
    block = nl.join(lines) + nl

    def splice(head: str, tail: str) -> bool:
        """把声明块插在 `*/` 之前：head 收尾对齐到新行，`*/` 缩进回到「 */」。"""
        head = head.rstrip(" \t")
        if not head.endswith(nl):
            head += nl
        tail = tail.lstrip(" \t") if tail.startswith("*/") else tail
        return _write(path, head + block + " */" + tail[2:])

    if decl_re.search(text):
        text = decl_re.sub("", text)
        text = re.sub(r"\n[ \t]*\n[ \t]*\n+(?=\s*\*/)", nl + nl, text)
        end = text.find("*/")
        return splice(text[:end], text[end:])
    end = text.find("*/")
    if text.lstrip().startswith("/*") and end != -1 and end < 2000:
        return splice(text[:end], text[end:])
    # 没有头部注释的分段：在 IIFE 之前补一个声明块（不带说明，只放声明）
    return _write(path, "/*" + nl + nl.join(lines) + nl + " */" + nl + text)


def _write(path: Path, text: str) -> bool:
    path.write_text(text, encoding="utf-8", newline="")
    return True


def main() -> int:
    verbose = "--verbose" in sys.argv
    files = sorted(WEB_SRC.glob("*.js"))
    if not files:
        print(f"没有找到分段：{WEB_SRC}")
        return 1

    # 加载顺序以依赖图拓扑序为准（与 build_web.py 产物一致），不是文件名字典序：
    # 拼接产物里的 import 是加载期解构，只有 provider 真的先跑才算安全。
    try:
        manifest = json.loads(DEPS_JSON.read_text(encoding="utf-8")).get("segments", {})
    except (OSError, ValueError):
        manifest = {}
    try:
        order = load_order([p.name for p in files], manifest)
    except ValueError:
        order = [p.name for p in files]
    index = {n: i for i, n in enumerate(order)}
    owners: dict[str, list[tuple[str, str]]] = {}   # 容器 -> [(成员, 文件)]
    containers: dict[str, str] = {}                 # 容器 -> 首次声明的文件
    opaque: set[str] = set()
    sys.path.insert(0, str(Path(__file__).resolve().parent))
    nsmap = namespace_map(WEB_SRC)
    esm_files = {n for n in nsmap if n.endswith(".esm.js")}
    # (分段, 成员) -> 它所在的命名空间：一个分段可以导出多个命名空间（01-core 的 dom 与 core），
    # ESM 里 `import { $ } from "./01-core.js"` 必须解析到 dom 而不是 core。
    member_ns: dict[tuple[str, str], str] = {}
    for p in files:
        for ns, members in export_groups(p.read_text(encoding="utf-8", errors="replace")):
            for m in members:
                member_ns.setdefault((p.name, m), ns)

    for p in files:
        if is_esm(p.name):
            exports = esm_exports(p)
            # 容器归属仍要看正文：`MLD.state = S;` 这类「把外部对象交给命名空间」
            # 在 ESM 段里照样存在，不看正文就会把 MLD.state 判成未知命名空间。
            _e, sc_conts, sc_opaques = scan_file(p)
            conts = set(exports.keys()) | sc_conts
            if not conts and p.name in nsmap:
                conts = {nsmap[p.name]}
            opaques = sc_opaques
        else:
            exports, conts, opaques = scan_file(p)
        for c in conts:
            containers.setdefault(c, p.name)
        opaque |= opaques
        for c in DATA_CONTAINERS:
            # 纯数据体成员永远不可能是「导出接口」，无条件按不透明容器处理。
            # 以前要求该容器出现在某个段的 exports 里才放行，容器初始化所在段转成
            # ES module 后 exports 只剩 export 语句，判定就整体失效（会一次报出几百条）。
            opaque.add(c)
        for c, members in exports.items():
            for mem in members:
                owners.setdefault(c, []).append((mem, p.name))

    problems: list[str] = []
    edges: dict[tuple[str, str], set[str]] = {}   # (使用方, 定义方) -> 成员
    file_exports: dict[str, set[str]] = {}        # 文件 -> 自己导出的 "容器.成员"
    file_refs: dict[str, set[str]] = {}           # 文件 -> 引用到的 "容器.成员"

    # 0：`MLD.actions.MLD.actions.fn()` 这类双前缀是迁移/批量替换留下的坏产物，
    # 语法上能过 eslint、运行到才炸（点开任务栏关闭按钮就 TypeError），必须挡在门禁前。
    double_prefix = re.compile(r"MLD\.([A-Za-z_$][\w$]*)\.MLD\.", re.M)
    for p in files:
        text = p.read_text(encoding="utf-8", errors="replace")
        for m in double_prefix.finditer(text):
            line = text.count("\n", 0, m.start()) + 1
            problems.append(f"{p.name}:{line}: 出现双前缀 `MLD.{m.group(1)}.MLD.`，改成单个前缀或裸名")

    for p in files:
        exports = esm_exports(p) if is_esm(p.name) else scan_file(p)[0]
        file_exports[p.name] = {f"{c}.{mem}" for c, members in exports.items()
                                if c not in DATA_CONTAINERS for mem in members}

    # 1 + 2：引用合法性 + 加载时解构晚加载
    for p in files:
        refs_here: set[str] = set()
        if is_esm(p.name):
            for names, spec in esm_imports(p):
                target = spec.rsplit("/", 1)[-1]
                target_ns = nsmap.get(target)
                if not target_ns:
                    problems.append(f"{p.name}: import 来自 {spec}，但找不到对应分段或它没有 @export")
                    continue
                for name in names:
                    owner_ns = member_ns.get((target, name)) or target_ns
                    have = {mem for mem, _ in owners.get(owner_ns, [])}
                    if name not in have:
                        problems.append(f"{p.name}: 从 {target} import 了未导出的 {name}")
                        continue
                    if index.get(target, 10**6) > index[p.name]:
                        # 拼接产物里 import 行会变成 IIFE 顶部的 `const { x } = MLD.<ns>`，
                        # 那是加载期解构：provider 排在本段之后就只能拿到 undefined。
                        # 这类跨段调用必须留在 `MLD.<ns>.<member>` 的运行时点号形态。
                        problems.append(
                            f"{p.name}: 从 {target} import 了 {name}，但该段加载更晚"
                            f" → 改成 MLD 点号访问（或把它换成命令）")
                        continue
                    refs_here.add(f"{owner_ns}.{name}")
                    edges.setdefault((p.name, target), set()).add(f"{owner_ns}.{name}")
        text = p.read_text(encoding="utf-8", errors="replace")
        lines = text.splitlines()
        for m in REF.finditer(text):
            raw = m.group(0)
            parts = [seg for seg in raw.split(".") if seg]
            parts = [seg.rstrip("?") for seg in parts]
            if not parts or parts[0] != ROOT:
                continue
            tail = parts[1:]
            # 左侧赋值不算引用：MLD.x.y =
            after = text[m.end() : m.end() + 4]
            if re.match(r"\s*=(?![=>])", after):
                continue
            container = ".".join(tail[:-1])
            member = tail[-1]
            if container and f"{container}.{member}" in containers:
                continue    # 拿的是二级命名空间本身（如 MLD.pages.settings），不是成员
            if container and container in containers:
                if container in opaque:
                    continue    # 数据体容器（MLD.state 之类）成员不静态枚举
                have = {mem for mem, _ in owners.get(container, [])}
                if member not in have:
                    problems.append(f"{p.name}: 引用了未导出的 {raw}")
                    continue
                for definer in {f for mem, f in owners.get(container, []) if mem == member}:
                    if definer != p.name:
                        edges.setdefault((p.name, definer), set()).add(f"{container}.{member}")
                        refs_here.add(f"{container}.{member}")
                continue
            if tail[0] in containers:
                continue    # 只是拿容器本身（如 MLD.ui）
            problems.append(f"{p.name}: 引用了未知命名空间 {raw}")

        # 加载时解构（顶层 const）：ES module 段用 import 代替，不必再查
        if is_esm(p.name):
            file_refs[p.name] = refs_here
            continue
        for ln, line in enumerate(lines, 1):
            dm = LOAD_DESTRUCTURE.match(line)
            if not dm:
                continue
            names = [n.strip().split(":")[-1].strip() for n in dm.group(1).split(",") if n.strip()]
            container = dm.group(2)
            for name in names:
                definers = [f for mem, f in owners.get(container, []) if mem == name]
                if not definers:
                    problems.append(f"{p.name}:{ln}: 解构未导出的 {container}.{name}")
                    continue
                first = min(index[f] for f in definers)
                if first > index[p.name]:
                    problems.append(
                        f"{p.name}:{ln}: 加载时解构晚加载段的 {container}.{name}"
                        f"（由 {definers[0]} 定义，排在本段之后）→ 改为运行时调用"
                    )
                else:
                    for f in definers:
                        if f != p.name:
                            edges.setdefault((p.name, f), set()).add(f"{container}.{name}")
                            refs_here.add(f"{container}.{name}")
        file_refs[p.name] = refs_here

    # 头部显式声明：有 @import/@export 的分段，声明必须与代码一致。
    # 这类问题单列，因为 --apply-headers / --write-manifest 正是来修它们的。
    headed = 0
    hdr_problems: list[str] = []
    for p in files:
        text = p.read_text(encoding="utf-8", errors="replace")
        decl_in, decl_out = header_decls(text)
        if not decl_in and not decl_out:
            continue
        headed += 1
        if not decl_out:
            # 只登记钩子、不导出任何东西的分段（如 10b4-bind-events、99-boot）合法：
            # 它们等价于 ES module 里的纯副作用 import，加载期行为由启动顺序门禁兜着。
            if not file_refs.get(p.name):
                hdr_problems.append(f"{p.name}: 有 @import 却没有 @export，也没有任何引用")
            continue
        for item in sorted(decl_out - file_exports.get(p.name, set())):
            hdr_problems.append(f"{p.name}: 头部 @export {item}，但代码没有导出它")
        for item in sorted(file_exports.get(p.name, set()) - decl_out):
            hdr_problems.append(f"{p.name}: 导出了 {item}，但头部 @export 没写")
        for item in sorted(decl_in - file_refs.get(p.name, set())):
            hdr_problems.append(f"{p.name}: 头部 @import {item}，但代码没用它")
        for item in sorted(file_refs.get(p.name, set()) - decl_in):
            hdr_problems.append(f"{p.name}: 引用了 {item}，但头部 @import 没写")

    if "--print-header" in sys.argv:
        picks = sys.argv[sys.argv.index("--print-header") + 1 :]
        picks = [name for name in picks if not name.startswith("--")]
        for name in picks:
            if name not in file_exports:
                print(f"  - 没有这个分段：{name}")
                continue
            print(f"# {name}")
            for item in sorted(file_exports[name]):
                c, mem = item.split(".", 1)
                print(f" * @export {c}: {mem}")
            by_ns: dict[str, list[str]] = {}
            for item in sorted(file_refs.get(name, set())):
                c, mem = item.split(".", 1)
                by_ns.setdefault(c, []).append(mem)
            for c in sorted(by_ns):
                print(f" * @import {c}: {', '.join(by_ns[c])}")
        return 0

    if "--apply-headers" in sys.argv:
        if problems:
            print("分段依赖门禁失败：先修完问题再写头部声明")
            for item in problems:
                print("  -", item)
            return 1
        changed = 0
        for p in files:
            aliases = esm_export_alias_map(p) if is_esm(p.name) else {}
            want = build_header(p.name, file_exports, file_refs, aliases)
            have = header_decls(p.read_text(encoding="utf-8", errors="replace"))
            if want[1:] == have:
                continue
            if write_header(p, want[0]):
                changed += 1
        print(f"已写入 {changed} 个分段的头部声明（其余无需改动）")
        return 0

    if "--write-manifest" in sys.argv:
        if problems:
            print(f"分段依赖门禁失败：{len(problems)} 个问题（先修完再生成清单）")
            for item in problems:
                print("  -", item)
            return 1
        doc = {
            "_comment": "分段间依赖声明。由 python tools/check_segment_deps.py --write-manifest 生成；"
                        "手工改动后需与代码一致，否则门禁报错。结构：使用方 -> 定义方 -> 成员。",
            "segments": manifest_of(edges),
        }
        DEPS_JSON.write_text(json.dumps(doc, ensure_ascii=False, indent=2, sort_keys=False) + "\n",
                             encoding="utf-8", newline="\n")
        print(f"已写入 {DEPS_JSON.name}：{len(edges)} 条段间依赖")
        return 0

    if verbose:
        for c in sorted(owners):
            members = sorted({mem for mem, _ in owners[c]})
            print(f"{c}: {len(members)} 个成员，来自 {containers.get(c, '?')}")

    if "--graph" in sys.argv:
        print(f"## 段间依赖边（{len(edges)} 条，可直接作为 ES module import 草稿）")
        for (src, dst), members in sorted(edges.items()):
            print(f"{src} -> {dst}: " + ", ".join(sorted(members)))

    if "--cycles-check" in sys.argv or "--cycles-baseline" in sys.argv:
        comps = strongly_connected([p.name for p in files], edges)
        membership: dict[str, int] = {}
        for comp in comps:
            for name in comp:
                membership[name] = len(comp)
        current = {p.name: membership.get(p.name, 0) for p in files}
        if "--cycles-baseline" in sys.argv:
            lines = ["# 依赖环基线：段名: 所在环的段数（0 = 不在任何环里）",
                     "# 只能减不能加：新段进环、或已有环变大，--cycles-check 直接失败。"]
            for name in sorted(current):
                lines.append(f"{name}: {current[name]}")
            CYCLES_TXT.write_text("\n".join(lines) + "\n", encoding="utf-8", newline="\n")
            print(f"已写入 {CYCLES_TXT.name}：{sum(1 for v in current.values() if v)} 段在环里")
        if "--cycles-check" in sys.argv:
            base = {}
            if CYCLES_TXT.exists():
                for line in CYCLES_TXT.read_text(encoding="utf-8").splitlines():
                    line = line.strip()
                    if not line or line.startswith("#") or ":" not in line:
                        continue
                    name, _, size = line.rpartition(":")
                    base[name.strip()] = int(size.strip() or 0)
            grew = [(n, base.get(n, 0), v) for n, v in current.items() if v > 0 and v > base.get(n, 0)]
            fixed = [n for n, v in base.items() if v > 0 and current.get(n, 0) == 0 and n in current]
            if grew:
                print(f"依赖环基线失败：{len(grew)} 段新进环或所在环变大")
                for n, was, now in grew:
                    print(f"  - {n}: {was if was else '不在环里'} -> {now} 段")
                print("拆掉新边，或确认后跑 --cycles-baseline 更新基线（基线上调需在提交说明里写理由）。")
                problems.append(f"依赖环变大：{len(grew)} 段")
            elif fixed:
                print(f"依赖环改善：{len(fixed)} 段已离开环（跑 --cycles-baseline 收缩基线）")
            else:
                print(f"依赖环基线通过：{sum(1 for v in current.values() if v)} 段在环里，未新增")

    if "--cycles" in sys.argv:
        comps = strongly_connected([p.name for p in files], edges)
        print(f"## 互相依赖的分段组（{len(comps)} 组；IIFE 阶段合法，切 import 前需要拆开）")
        for comp in sorted(comps, key=lambda c: (-len(c), c[0])):
            print(f"  [{len(comp)} 段] " + "、".join(comp))
        inside = {n for comp in comps for n in comp}
        free = [p.name for p in files if p.name not in inside]
        print(f"## 不在任何依赖环里的分段（{len(free)} 段，可作为 ES module 试点候选）")
        for name in free:
            print("  " + name)

    problems.extend(check_manifest(edges))
    problems.extend(hdr_problems)

    if problems:
        print(f"分段依赖门禁失败：{len(problems)} 个问题")
        for item in problems:
            print("  -", item)
        return 1

    print(f"分段依赖门禁通过：{len(files)} 段，{len(owners)} 个命名空间，"
          f"{len(edges)} 条已声明依赖，{headed} 段带头部 import/export 声明，"
          f"无未知引用、无晚加载解构")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
