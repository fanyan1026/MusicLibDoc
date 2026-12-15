#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""把 web-src/*.js 生成运行时的前端产物。

默认产物只有两样：web/i18n.js（00-i18n.js 单独成文件，登录页也用它）和
web/native/（每段一个真 ES module，靠 import 图决定加载顺序）。发布包里只装
这一套，web/index.html 指向 native/app.mjs。

拼接形态（web/app.js + web/classic.html）已经退场，只在本地对照/排查时用
--classic 按需生成，不进 go:embed、也不进 git。

用法：
    python tools/build_web.py                 # 生成 web/i18n.js + web/native/
    python tools/build_web.py --check          # 只校验产物是否与 src 一致
    python tools/build_web.py --classic        # 额外生成拼接形态（本地对照用）
"""
import hashlib
import os
import re
import sys

# Windows 的 CI 控制台默认 cp1252，中文提示会直接 UnicodeEncodeError。
for _stream in (sys.stdout, sys.stderr):
    try:
        _stream.reconfigure(encoding="utf-8")
    except (AttributeError, ValueError):
        pass

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
WEB = os.path.join(ROOT, "cmd", "musiclibdoc", "web")
APP = os.path.join(WEB, "app.js")
I18N = os.path.join(WEB, "i18n.js")
SRC = os.path.join(ROOT, "cmd", "musiclibdoc", "web-src")
I18N_SRC = "00-i18n.js"

# 分段头部的 @import / @export 是给工具看的声明（依赖门禁、将来的 import 表），
# 不进产物：app.js 只保留正文，声明行在这里统一剥掉，避免白白撑大体积。
# 分段头部的 @import / @export 是给工具看的声明（依赖门禁、将来的 import 表），
# 不进产物：app.js 只保留正文，声明行在这里统一剥掉，避免白白撑大体积。
HEADER_DECL = re.compile(r"^[ \t]*\*[ \t]*@(import|export)[ \t].*(\r?\n)?", re.M)
# 只有声明、没有说明的头部块，剥完会剩一个空注释，这里一并清掉
EMPTY_BLOCK = re.compile(r"/\*[ \t]*\r?\n[ \t]*\*/[ \t]*\r?\n")

# ES module 段（*.esm.js）：源码是真 `import` / `export`，产物里自动包回 IIFE。
# 这是切 ES module 的第 3 条前提「构建能服务多文件」的最小可用形态：
# 源文件已经按模块写，产物仍然是单文件 app.js，浏览器不用改加载方式。
ESM_IMPORT = re.compile(r"^import\s*\{([^}]*)\}\s*from\s*[\"']([^\"']+)[\"']\s*;\s*\r?\n?", re.M)
ESM_EXPORT = re.compile(r"^export\s+(?=(?:async\s+)?(?:function|const|let|var|class))", re.M)
# `export { bindMainEvents as main };`：公共名与本地名不同时的导出写法，别名叫什么由头部 @export 决定
ESM_EXPORT_LIST = re.compile(r"^export\s*\{[^}]*\}\s*;\s*\r?\n?", re.M)


def strip_header_decls(text):
    return EMPTY_BLOCK.sub("", HEADER_DECL.sub("", text))


def ns_attach_lines(groups):
    """按头部 @export 生成「把成员挂回 MLD 命名空间」的语句（拼接与原生两种形态共用）。"""
    sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
    try:
        from segment_ns import parse_member
    finally:
        sys.path.pop(0)
    chain, assigns = [], []
    for ns, members in groups:
        parts = ns.split(".")
        for i in range(1, len(parts) + 1):
            path = ".".join(parts[:i])
            line = f"MLD.{path} = MLD.{path} || {{}};"
            if line not in chain:
                chain.append(line)
        pairs = []
        for spec in members:
            public, local = parse_member(spec)
            pairs.append(public if public == local else f"{public}: {local}")
        assigns.append(f"Object.assign(MLD.{ns}, {{ {', '.join(pairs)} }});")
    return chain + assigns


def wrap_esm(name, text, nsmap, member_ns):
    """把 `.esm.js` 源文件包成产物里的 IIFE 段。

    - `import { a, b } from "./01-core.js"` → `const { a, b } = MLD.<该成员实际所在的命名空间>;`
      （按 (文件, 成员) 反查，因为一个分段可能导出多个命名空间：01-core 有 core/dom/net/ui）
    - `export function x` / `export const x` → 去掉 export，函数仍在本段作用域
    - 段尾按头部 @export 把成员挂回命名空间，等价于手写的 Object.assign
    """
    sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
    try:
        from segment_ns import export_groups, parse_member, side_effect_declared
    finally:
        sys.path.pop(0)

    groups = export_groups(text)
    if not groups and not side_effect_declared(text, text and name):
        raise ValueError(f"{name}: ES module 段必须在头部声明 @export（命名空间 + 成员），"
                         f"或声明 @sideeffect 并进 SIDE_EFFECT_SEGMENTS 允许表")

    dests, problems = [], []

    def repl(m):
        spec = m.group(2).strip()
        target = spec.rsplit("/", 1)[-1]
        if target not in nsmap:
            problems.append(f"{name}: import 来自 {spec}，但没找到对应的分段或它没有 @export")
            return ""
        picked: dict[str, list[str]] = {}
        for one in m.group(1).split(","):
            one = one.strip()
            if not one:
                continue
            ns = member_ns.get((target, one))
            if not ns:
                problems.append(f"{name}: 从 {target} import 了未导出的 {one}")
                continue
            picked.setdefault(ns, []).append(one)
        for ns, names in picked.items():
            dests.append(f"const {{ {', '.join(names)} }} = MLD.{ns};")
        return ""

    body = ESM_IMPORT.sub(repl, text)
    if problems:
        raise ValueError(problems[0])
    body = ESM_EXPORT_LIST.sub("", body)
    body = ESM_EXPORT.sub("", body).strip("\n")

    chain = ns_attach_lines(groups)

    head = "(function (MLD) {\n"
    if dests:
        head += "\n".join(dests) + "\n\n"
    tail = ("\n/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */\n"
            + "\n".join(chain) + "\n"
            + "})(window.MLD = window.MLD || {});\n")
    return head + body + tail


def gather():
    if not os.path.isdir(SRC):
        return None
    names = sorted(n for n in os.listdir(SRC) if n.endswith(".js"))
    if not names:
        return None
    sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
    try:
        from segment_ns import member_namespace, namespace_map
        nsmap = namespace_map(SRC)
        member_ns = member_namespace(SRC)
    finally:
        sys.path.pop(0)
    parts = []
    for n in names:
        with open(os.path.join(SRC, n), "r", encoding="utf-8", newline="") as f:
            text = normalize_newlines(f.read())
        if n.endswith(".esm.js"):
            text = wrap_esm(n, text, nsmap, member_ns)
        parts.append(strip_header_decls(text))
    return parts, names


def expected_names():
    """分段清单：以 tools/split_web.py 的 CUTS 为准，不依赖文件名字典序。

    gather() 用 sorted() 收集文件，命名一旦让字典序与 CUTS 不一致，
    app.js 的拼接顺序就会悄悄改变（运行时报错或行为错位），所以这里直接拦。
    00-i18n.js 单独产出 i18n.js，不进 app.js，CUTS 里没有它，这里补在最前。
    """
    sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
    try:
        from split_web import CUTS
    finally:
        sys.path.pop(0)
    return [I18N_SRC] + [name for name, _ in CUTS]


def layout_problem(names):
    expected = expected_names()
    if names == expected:
        return None
    missing = [n for n in expected if n not in names]
    extra = [n for n in names if n not in expected]
    detail = []
    if missing:
        detail.append("缺少分段：" + "、".join(missing) + "（CUTS 有、web-src 里没有）")
    if extra:
        detail.append("多出文件：" + "、".join(extra) + "（web-src 里有、CUTS 里没有，需补进 CUTS）")
    if not detail:
        detail.append("文件名集合一致但拼接顺序与 CUTS 不同：" + " → ".join(names))
    return "；".join(detail)


def split_i18n(parts, names):
    """00-i18n.js 单独成文件，其余按原顺序拼 app.js。"""
    i = names.index(I18N_SRC)
    return parts[i], "".join(parts[:i] + parts[i + 1:]), len(names) - 1


def read(path):
    if not os.path.exists(path):
        return ""
    with open(path, "r", encoding="utf-8", newline="") as f:
        return normalize_newlines(f.read())


def normalize_newlines(text):
    """统一成 LF：Windows 工作区里被写进 CRLF 的段尾空行不能再漏进产物，
    否则同一份源码在 Windows 生成的 native/*.esm.js 与 Linux CI 不一致，
    build_web.py --check 会在 CI 上凭空报错。"""
    return text.replace("\r\n", "\n").replace("\r", "\n")


def report(label, path, text, count=None):
    prefix = f"{count} 段 / " if count is not None else ""
    print(f"{label}：{prefix}{len(text)} 字节 / sha256={hashlib.sha256(text.encode('utf-8')).hexdigest()[:12]}")


# ---------------------------------------------------------------- 原型：原生 ES module
#
# 拼接产物（app.js）是默认加载路径；这里额外产出「每段一个真模块文件」的形态，
# 用来验证 import 图本身能不能直接跑起来，也是将来真切的兜底形态。
#
# 三个和拼接模式不同的地方：
#   1. 没有 IIFE 参数，模块内的 `MLD` 由 `import { MLD } from "./00-mld.js"` 提供；
#   2. 加载顺序不再由 CUTS 决定，改由 import 图决定——所以每段都要显式 import 自己的
#      依赖段（deps.json 的 provider 列表），否则「A 段顶层读 B 段挂的东西」会读空；
#   3. 数据体（state / pages / shared）由 00-state 建立，凡是用到 MLD.state 的段都要
#      先 import 它，这一条不进 deps.json（数据体不算依赖），必须在这里补上。
NATIVE_DIR = os.path.join(WEB, "native")
CLASSIC_PAGE = os.path.join(WEB, "classic.html")
NATIVE_TAG = '<script type="module" src="native/app.mjs"></script>'
NATIVE_ROOT_FILE = "00-mld.js"
NATIVE_ENTRY_FILE = "app.mjs"
I18N_IMPORT = re.compile(r"^import\s*\{([^}]*)\}\s*from\s*[\"']\./00-i18n\.js[\"']\s*;\s*\r?\n?", re.M)


def native_sources():
    """按「依赖图算出来的加载顺序」读出每段的原始源码（不做 IIFE 包装）。"""
    return [(name, read(os.path.join(SRC, name))) for name in load_order_of(None)]


def load_order_of(names):
    """把 CUTS 的 baseline 顺序和 deps.json 的依赖边合成实际加载顺序。"""
    sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
    try:
        from segment_order import load_order
        from split_web import CUTS
    finally:
        sys.path.pop(0)
    base = names if names else [n for n, _ in CUTS]
    deps = native_module_map()
    if deps is None:
        raise ValueError("缺少 web-src/deps.json，先运行 python tools/check_segment_deps.py --write-manifest")
    return load_order(base, deps)


def native_module_map():
    """deps.json 的 provider 列表：谁直接用了谁（成员级）。"""
    import json
    path = os.path.join(SRC, "deps.json")
    if not os.path.exists(path):
        return None
    with open(path, "r", encoding="utf-8") as f:
        return json.loads(f.read()).get("segments", {})


def native_outputs(include_classic=False):
    """生成 web/native/ 下的全部模块文件；include_classic 时额外拼出拼接形态。"""
    deps = native_module_map()
    if deps is None:
        raise ValueError("缺少 web-src/deps.json，先运行 python tools/check_segment_deps.py --write-manifest")
    sources = native_sources()
    files = {}

    files["native/" + NATIVE_ROOT_FILE] = (
        "/* 原生 ES module 构建产物：全局容器。由 tools/build_web.py --native 生成，勿手改。 */\n"
        "/* i18n.js 是普通脚本，先于模块执行，会把 MLD.i18n 挂上；这里只保证容器存在。 */\n"
        "const MLD = (globalThis.MLD = globalThis.MLD || {});\n"
        "export { MLD };\n"
    )

    for name, text in sources:
        if not name.endswith(".esm.js"):
            continue
        head = [f'/* 原生 ES module 构建产物（源：web-src/{name}）。勿手改。 */',
                'import { MLD } from "./00-mld.js";']
        if name != "00-state.esm.js":
            head.append('import "./00-state.esm.js";')
        for provider in sorted(deps.get(name, {})):
            if provider == name or not provider.endswith(".esm.js"):
                continue
            head.append(f'import "./{provider}";')
        body = I18N_IMPORT.sub(
            lambda m: "const { " + ", ".join(x.strip() for x in m.group(1).split(",") if x.strip()) + " } = MLD.i18n;",
            text)
        sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
        try:
            from segment_ns import export_groups, side_effect_declared
        finally:
            sys.path.pop(0)
        groups = export_groups(text)
        attach = ns_attach_lines(groups) if groups else []
        # 原生形态没有 IIFE 包装，命名空间挂载要自己在模块尾部补上；
        # 否则「A 段里写 MLD.init.register(...)」会读到 undefined（拼接形态由 wrap_esm 代劳）。
        tail = ("\n\n/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */\n"
                + "\n".join(attach) + "\n") if attach else "\n"
        files["native/" + name] = "\n".join(head) + "\n\n" + body.lstrip("\n").rstrip("\n") + tail

    entry = ["/* 原生 ES module 入口：按 CUTS 顺序 import，真实顺序由各段自身的 import 决定。 */"]
    for name, _ in sources:
        if name.endswith(".esm.js"):
            entry.append(f'import "./{name}";')
    files["native/" + NATIVE_ENTRY_FILE] = "\n".join(entry) + "\n"

    if include_classic:
        page = read(os.path.join(WEB, "index.html"))
        if not page:
            raise ValueError("缺少 web/index.html，无法生成 web/classic.html")
        if NATIVE_TAG not in page:
            raise ValueError("web/index.html 没有加载原生入口（缺 " + NATIVE_TAG + "），无法反推 classic.html")
        # 拼接形态只用于本地对照：默认页面指向原生模块，classic 换回单文件 app.js。
        page = page.replace(NATIVE_TAG, '<script src="app.js"></script>')
        page = page.replace("</head>", '  <meta name="mld-classic" content="拼接产物 app.js 形态，仅本地对照用，不进发布包">\n</head>', 1)
        files[CLASSIC_PAGE.replace(WEB + os.sep, "")] = page
    return files


def native_write(files, check=False):
    stale = []
    for rel, text in files.items():
        path = os.path.join(WEB, rel)
        old = read(path)
        if old != text:
            stale.append(rel)
            if not check:
                os.makedirs(os.path.dirname(path), exist_ok=True)
                with open(path, "w", encoding="utf-8", newline="") as f:
                    f.write(text)
    if check:
        if stale:
            print(f"原生 ESM 产物不一致：{len(stale)} 个文件需要重生成"
                  f"（{', '.join(sorted(stale)[:3])}{'…' if len(stale) > 3 else ''}），"
                  f"运行 python tools/build_web.py", file=sys.stderr)
            return False
        print(f"原生 ESM 产物一致：{len(files)} 个文件")
        return True
    print(f"原生 ESM 产物已写入：{len(files)} 个文件 -> web/native/")
    return True



def reordered(parts, names):
    """按依赖图算出的加载顺序重排分段，再交给 split_i18n。

    CUTS 的顺序是拆分原始巨文件时的物理顺序，与依赖方向并不一致；
    拼接产物里 import 会变成加载期解构，所以顺序必须按依赖边来。
    """
    order = load_order_of(names)
    by_name = dict(zip(names, parts))
    missing = [n for n in order if n not in by_name]
    if missing:
        raise ValueError("加载顺序里出现了不存在的分段：" + "、".join(missing))
    return [by_name[n] for n in order], order


def main():
    check = "--check" in sys.argv
    # 拼接形态（app.js / classic.html）已退场：只有显式 --classic 才生成，
    # 用于本地对照排查；发布包与 git 都只保留 native + i18n。
    classic = "--classic" in sys.argv
    got = gather()
    if got is None:
        if check:
            print("web-src 不存在，跳过校验（使用现有 i18n.js / web/native/）")
            return
        sys.exit("web-src 不存在，先运行 tools/split_web.py")
    parts, names = got
    problem = layout_problem(names)
    if problem:
        print("web-src 的分段与 tools/split_web.py 的 CUTS 不一致：", file=sys.stderr)
        print("  " + problem, file=sys.stderr)
        print("先同步 CUTS（新增/改名/调序都要改），再生成产物。", file=sys.stderr)
        sys.exit(1)
    i18n_text, app_text, app_count = split_i18n(*reordered(parts, names))

    old_app, old_i18n = read(APP), read(I18N)
    i18n_same = i18n_text == old_i18n
    if check:
        if not i18n_same:
            print(f"i18n 产物不一致：现有 {len(old_i18n)} 字节 / 应为 {len(i18n_text)} 字节，"
                  f"请先运行 python tools/build_web.py", file=sys.stderr)
            sys.exit(1)
        report("一致", I18N, i18n_text)
        if classic:
            if app_text != old_app:
                print(f"拼接产物 app.js 不一致：现有 {len(old_app)} 字节 / 应为 {len(app_text)} 字节，"
                      f"请运行 python tools/build_web.py --classic", file=sys.stderr)
                sys.exit(1)
            report("一致", APP, app_text, app_count)
        if not native_write(native_outputs(classic), check=True):
            sys.exit(1)
        return

    if i18n_same:
        print(f"无需写入：web/i18n.js 与现有产物相同（{len(i18n_text)} 字节）")
    else:
        with open(I18N, "w", encoding="utf-8", newline="") as f:
            f.write(i18n_text)
        report("已写入", I18N, i18n_text)
    if classic:
        if app_text == read(APP):
            print(f"无需写入：web/app.js 与现有产物相同（{len(app_text)} 字节）")
        else:
            with open(APP, "w", encoding="utf-8", newline="") as f:
                f.write(app_text)
            report("已写入", APP, app_text, app_count)
    native_write(native_outputs(classic))


if __name__ == "__main__":
    main()
