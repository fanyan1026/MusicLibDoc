#!/usr/bin/env python3
"""Go 源码结构预算：单文件行数、单函数行数、包文件数。

这些数字是项目自定预算，不是 Go 语言或架构规范；用途是拦住增量退化。
超限时先判断职责是否混杂：职责单一但确实需要更长，带理由调预算，
不要用 part1/part2、空包或纯转发层硬拆。只做可量化的结构约束：
  - max_file_lines    非测试 .go 文件行数上限
  - max_func_lines    单个函数体行数上限
  - max_pkg_files     单个包内非测试 .go 文件数上限
  - max_web_lines     前端 webapp/src 下单个 .ts/.tsx 文件行数上限（同一套白名单）

当前超限项登记在 tools/structure_whitelist.json，逐条带原因。
默认只提示，不阻塞；CI 与发版前用 --strict 复核。
预算上限只来自本脚本常量，不读取白名单里的 limits 覆盖，避免改 JSON 调高门槛。
白名单只能缩，不能加：严格模式下新增超限（不在白名单里）失败；
白名单里已经不超限的条目会提示可以删除；
白名单里已有条目也不许继续变长：实际行数超过登记值 10% 即失败，
确实要长的用 --freeze 显式重新登记（会在输出里列出被重新登记的函数）。
"""

import json
import os
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
WHITELIST = os.path.join(ROOT, "tools", "structure_whitelist.json")

LIMITS = {
    "max_web_lines": 800,
    "max_file_lines": 600,
    "max_func_lines": 60,
    # httpapi 是传输层，按路由域拆文件后文件数必然上升（82 条路由 / 14 个域）；
    # jobs 是任务编排层，任务族固定（扫描/整理/修复/下载/元数据/歌词/全自动），
    # 每个族的阶段实现各自成文件。2026-12 时 jobs 已经正好 30 个文件、一个新增
    # 任务就会顶到门禁，所以放到 40 留出余量。单文件 600 行与单函数 60 行的
    # 约束仍然生效，靠文件拆得碎并不能绕过它们。
    "max_pkg_files": 40,
}

# 按目录放宽单文件上限。internal/provider 是「一个平台一个文件」的落点：QQ 音乐把
# 检索/歌词/封面/Cookie 体检/专辑级合在一个文件里，必然超过 600 行；放宽只针对这个
# 目录，其它包仍守 600，避免整库一起松掉。
DIR_FILE_LIMIT = {"internal/provider": 900}


def file_limit(rel):
    """该文件的单文件行数上限：命中目录放宽就用目录值，否则用全局值。"""
    return DIR_FILE_LIMIT.get(os.path.dirname(rel), LIMITS["max_file_lines"])

FUNC_HEAD = re.compile(r"^func ")
FUNC_NAME = re.compile(r"^func\s+(?:\([^)]*\)\s+)?([A-Za-z0-9_]+)")


def func_label(rel, line_no, head):
    """白名单键用「文件:函数名」，不用行号——行号会随无关改动漂移。"""
    m = FUNC_NAME.match(head)
    name = m.group(1) if m else f"line{line_no}"
    return f"{rel}:{name}"


def go_files():
    for base in ("internal", "cmd"):
        root = os.path.join(ROOT, base)
        if not os.path.isdir(root):
            continue
        for dirpath, _, files in os.walk(root):
            for name in files:
                if not name.endswith(".go") or name.endswith("_test.go"):
                    continue
                yield os.path.join(dirpath, name).replace(ROOT + os.sep, "").replace(os.sep, "/")


def web_files():
    """前端源码文件：webapp/src 下的 .ts/.tsx（组件越堆越长同样会失控）。"""
    root = os.path.join(ROOT, "webapp", "src")
    if not os.path.isdir(root):
        return
    for dirpath, _, files in os.walk(root):
        for name in files:
            if not (name.endswith(".ts") or name.endswith(".tsx")):
                continue
            yield os.path.join(dirpath, name).replace(ROOT + os.sep, "").replace(os.sep, "/")


def web_size(rel):
    path = os.path.join(ROOT, rel)
    try:
        return len(open(path, encoding="utf-8", errors="ignore").read().splitlines())
    except OSError:
        return 0


def func_blocks(lines):
    """粗略扫描函数体：从 `func ` 行开始，按大括号深度收尾。

    只统计顶层函数（不在结构体/接口内部），用于定位巨型函数。
    """
    out = []
    i = 0
    while i < len(lines):
        if FUNC_HEAD.match(lines[i]):
            name = lines[i]
            start = i
            depth = 0
            opened = False
            while i < len(lines):
                for ch in lines[i]:
                    if ch == "{":
                        depth += 1
                        opened = True
                    elif ch == "}":
                        depth -= 1
                if opened and depth == 0:
                    break
                i += 1
            out.append((start + 1, i - start + 1, name.strip()[:90]))
        i += 1
    return out


def collect(limit):
    """返回当前所有超限项：(files, funcs, pkgs) 各自的 key 集合。"""
    seen = {"files": set(), "funcs": set(), "pkgs": set()}
    pkg_count = {}
    for rel in go_files():
        lines = open(os.path.join(ROOT, rel), encoding="utf-8", errors="ignore").read().splitlines()
        pkg = os.path.dirname(rel)
        pkg_count[pkg] = pkg_count.get(pkg, 0) + 1
        flim = file_limit(rel)
        if len(lines) > flim:
            seen["files"].add((rel, len(lines)))
        for line_no, size, head in func_blocks(lines):
            if size > limit["max_func_lines"]:
                seen["funcs"].add((func_label(rel, line_no, head), size))
    for pkg, n in pkg_count.items():
        if n > limit["max_pkg_files"]:
            seen["pkgs"].add((pkg, n))
    return seen


def write_whitelist(limit):
    """把当前超限项写成白名单（只用于基线，之后只能删条目）。"""
    cur = collect(limit)
    data = {
        "files": {k: {"lines": n, "why": "历史巨型文件，待按职责拆分"} for k, n in sorted(cur["files"])},
        "funcs": {k: {"lines": n, "why": "历史巨型函数，待按步骤拆分"} for k, n in sorted(cur["funcs"])},
        "pkgs": {k: {"files": n, "why": "历史大包，待评估子包拆分"} for k, n in sorted(cur["pkgs"])},
    }
    json.dump(data, open(WHITELIST, "w", encoding="utf-8"), indent=2, ensure_ascii=False)
    print(
        "已写入白名单：文件 %d 个、函数 %d 个、包 %d 个"
        % (len(data["files"]), len(data["funcs"]), len(data["pkgs"]))
    )


def freeze_whitelist(limit):
    """把白名单里已存在条目的行数刷成当前实际值，保留 why。

    只用于「确实长了一点、决定背下来」的场景：登记值会变成新的预算基线，
    之后超过它 10% 依然失败。新增超限项不会被写进白名单（白名单只能缩）。
    """
    data = json.load(open(WHITELIST, encoding="utf-8"))
    cur = collect(limit)
    cur_funcs = dict(cur["funcs"])
    cur_files = dict(cur["files"])
    cur_pkgs = dict(cur["pkgs"])
    changed = []
    for key, meta in data.get("funcs", {}).items():
        if key in cur_funcs and cur_funcs[key] != meta.get("lines"):
            changed.append(("%s %s→%s" % (key, meta.get("lines"), cur_funcs[key])))
            meta["lines"] = cur_funcs[key]
    for key, meta in data.get("files", {}).items():
        if key in cur_files and cur_files[key] != meta.get("lines"):
            changed.append(("%s %s→%s" % (key, meta.get("lines"), cur_files[key])))
            meta["lines"] = cur_files[key]
    for key, meta in data.get("pkgs", {}).items():
        if key in cur_pkgs and cur_pkgs[key] != meta.get("files"):
            changed.append(("%s %s→%s" % (key, meta.get("files"), cur_pkgs[key])))
            meta["files"] = cur_pkgs[key]
    json.dump(data, open(WHITELIST, "w", encoding="utf-8"), indent=2, ensure_ascii=False)
    print("白名单已重新登记 %d 条：" % len(changed))
    for c in changed:
        print("  " + c)
    return 0


def main():
    # 默认只提示；发版前用 --strict 复核。--advisory 保留为显式写法。
    advisory = "--strict" not in sys.argv
    limit = dict(LIMITS)
    if "--freeze" in sys.argv:
        return freeze_whitelist(limit)
    if "--write-whitelist" in sys.argv:
        write_whitelist(limit)
        return 0
    allow = {"files": {}, "funcs": {}, "pkgs": {}}
    if os.path.exists(WHITELIST):
        data = json.load(open(WHITELIST, encoding="utf-8"))
        # 白名单只登记历史超限条目；预算上限以脚本常量为准，不允许通过 JSON 调高。
        for key in ("files", "funcs", "pkgs"):
            allow[key] = data.get(key, {})

    violations = []
    seen = {"files": set(), "funcs": set(), "pkgs": set()}
    pkg_count = {}

    for rel in go_files():
        lines = open(os.path.join(ROOT, rel), encoding="utf-8", errors="ignore").read().splitlines()
        pkg = os.path.dirname(rel)
        pkg_count[pkg] = pkg_count.get(pkg, 0) + 1
        flim = file_limit(rel)
        if len(lines) > flim:
            seen["files"].add(rel)
            if rel not in allow["files"]:
                violations.append(f"文件过大 {len(lines)} 行 > {flim}：{rel}")
            else:
                budget = int(allow["files"][rel].get("lines", len(lines)) * 1.10)
                if len(lines) > budget:
                    violations.append(
                        f"白名单文件继续变长 {len(lines)} 行 > 登记 {allow['files'][rel].get('lines')} 行"
                        f"（+10% 容差 {budget}）：{rel}"
                    )
        for line_no, size, head in func_blocks(lines):
            if size > limit["max_func_lines"]:
                key = func_label(rel, line_no, head)
                seen["funcs"].add(key)
                if key not in allow["funcs"]:
                    violations.append(
                        f"函数过长 {size} 行 > {limit['max_func_lines']}：{rel}:{line_no} {head}"
                    )
                else:
                    budget = int(allow["funcs"][key].get("lines", size) * 1.10)
                    if size > budget:
                        violations.append(
                            f"白名单函数继续变长 {size} 行 > 登记 {allow['funcs'][key].get('lines')} 行"
                            f"（+10% 容差 {budget}）：{key}"
                        )

    web_limit = limit["max_web_lines"]
    for rel in web_files():
        size = web_size(rel)
        if size <= web_limit:
            continue
        seen["files"].add(rel)
        allow_entry = allow["files"].get(rel)
        if allow_entry is None:
            violations.append(f"前端文件过大 {size} 行 > {web_limit}：{rel}")
        else:
            budget = int(allow_entry.get("lines", size) * 1.10)
            if size > budget:
                violations.append(
                    f"白名单前端文件继续变长 {size} 行 > 登记 {allow_entry.get('lines')} 行"
                    f"（+10% 容差 {budget}）：{rel}"
                )

    for pkg, n in sorted(pkg_count.items()):
        if n > limit["max_pkg_files"]:
            seen["pkgs"].add(pkg)
            if pkg not in allow["pkgs"]:
                violations.append(f"包文件过多 {n} 个 > {limit['max_pkg_files']}：{pkg}")
            else:
                budget = int(allow["pkgs"][pkg].get("files", n) * 1.10)
                if n > budget:
                    violations.append(
                        f"白名单包继续变大 {n} 个 > 登记 {allow['pkgs'][pkg].get('files')} 个"
                        f"（+10% 容差 {budget}）：{pkg}"
                    )

    stale = []
    for key in ("files", "funcs", "pkgs"):
        for entry in allow[key]:
            if entry not in seen[key]:
                stale.append(f"{key}: {entry}")

    if violations:
        print("Go 结构预算超限（先评审职责，不要直接按行数硬拆）：")
        for v in violations[:40]:
            print("  " + v)
        if len(violations) > 40:
            print(f"  ……另有 {len(violations) - 40} 条")
        if advisory:
            print("\n提示：以上是结构预算提示，不阻塞；发版前用 --strict 复核。")
    else:
        print("Go 结构预算检查通过：无新增超限文件/函数/包")

    if stale:
        print("白名单里这些条目已经不再超限，可以删掉：")
        for s in stale:
            print("  " + s)

    if advisory:
        return 0
    return 1 if violations else 0


if __name__ == "__main__":
    sys.exit(main())


