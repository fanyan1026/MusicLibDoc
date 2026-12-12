#!/usr/bin/env python3
"""MusicLibDoc 审计探针。

只读、可重复执行。它 import 同目录下真实的门禁模块，因此正则/解码逻辑
不会随仓库演进和本脚本脱节。

覆盖门禁自身无法自证的部分：
  1. EN 字典重复 key
  2. Go 错误码 -> @api/ / @detail/ 模板 覆盖率
  3. 用真实门禁正则跑"绕过用例"，确认该抓的抓、不该抓的不误报
  4. 启动期/缓存设计底线（不启动全库遍历、封面内容寻址、GC 用 cutoff）

用法:
  python tools/audit_probe.py [--root REPO]

退出码: 有 FAIL 时返回 1。
"""
import argparse
import importlib.util
import re
import sys
from collections import Counter
from pathlib import Path

if hasattr(sys.stdout, "reconfigure"):
    sys.stdout.reconfigure(encoding="utf-8")

FAILS = []
WARNS = []


def ok(cond, label, detail=""):
    print(("PASS  " if cond else "FAIL  ") + label + (("  -> " + detail) if not cond and detail else ""))
    if not cond:
        FAILS.append(label)


def warn(cond, label, detail=""):
    if cond:
        print("PASS  " + label)
    else:
        print("WARN  " + label + (("  -> " + detail) if detail else ""))
        WARNS.append(label)


def find_root(start):
    """从脚本位置向上找含 go.mod 的仓库根，不依赖固定层级。"""
    for c in [Path(start).resolve(), *Path(start).resolve().parents]:
        if (c / "go.mod").exists():
            return c
    return Path.cwd()


def load(path, name):
    spec = importlib.util.spec_from_file_location(name, str(path))
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def go_codes(root):
    api, detail = set(), set()
    for p in (root / "internal").rglob("*.go"):
        if p.name.endswith("_test.go"):
            continue
        t = p.read_text(encoding="utf-8", errors="replace")
        api |= set(re.findall(r'WriteErrC?\(\s*[^,]+,\s*(?:http\.Status\w+|\d+),\s*"([a-z][a-z0-9_]+)"', t))
        api |= set(re.findall(r'NewAppError\("([a-z][a-z0-9_]+)"', t))
        detail |= set(re.findall(r'NewDetailError\("([a-z][a-z0-9_]+)"', t))
    return api, detail


def hardcode_probe(gate):
    """用真实正则跑命中/误报用例。缺属性时降级为 WARN，不误判 FAIL。"""
    needed = ("URL_RE", "PATH_RE", "PORT_CONTEXT_RE", "PORT_URL_RE", "PORT_BARE_RE", "GETENV_RE")
    missing = [n for n in needed if not hasattr(gate, n)]
    if missing:
        warn(False, "check_hardcode 探针", "门禁缺少属性: " + ", ".join(missing))
        return
    allowed = getattr(gate, "allowed_port", lambda _f, _p: False)

    def scan(raw):
        found = []
        if gate.URL_RE.search(raw):
            found.append("URL")
        if gate.PATH_RE.search(raw):
            found.append("PATH")
        ports = {m.group(1) for m in gate.PORT_CONTEXT_RE.finditer(raw)}
        ports |= {m.group(1) for m in gate.PORT_URL_RE.finditer(raw)}
        ports |= {m.group(1) for m in gate.PORT_BARE_RE.finditer(raw)}
        for p in ports:
            if not allowed("x.go", p):
                found.append("PORT")
        if gate.GETENV_RE.search(raw):
            found.append("GETENV")
        return found

    hits = [
        "x := `https://evil.com/api`",
        'x := "https://" + host',
        "p := `C:\\tools\\ffmpeg`",
        'srv := &http.Server{Addr: ":8899"}',
        'os.Getenv("FOO")',
    ]
    for raw in hits:
        ok(bool(scan(raw)), "硬编码应命中: " + raw)

    # 只看端口误报
    for raw in ('t := "12:30"', 's := "0:00:30"', 'v := "2024-01"'):
        got = [x for x in scan(raw) if x == "PORT"]
        ok(not got, "端口不应误报: " + raw)


def i18n_probe(gate):
    count = getattr(gate, "count_text", None)
    if count is None:
        warn(False, "check_i18n 探针", "门禁缺少 count_text")
        return
    ok(count('const a = "\\u65b0\\u589e\\u4e2d\\u6587"') >= 1, "i18n 应解码 \\uXXXX 转义中文")
    ok(count('function f(){ return /"/; }\nconst a = "新增中文"') >= 1, "i18n 应跳过正则字面量后的正文")
    ok(count('x = tr("新增中文")') == 0, "i18n 不应把 tr() 包裹的文案计为裸文案")


def strip_go_comments(s):
    """去掉注释，避免把"刻意不 os.Chtimes"这类说明误判成真实调用。"""
    s = re.sub(r"/\*.*?\*/", "", s, flags=re.S)
    return re.sub(r"//[^\n]*", "", s)


def design_invariants(root):
    main_go = root / "cmd/musiclibdoc/main.go"
    tx_go = root / "internal/store/txwrite.go"
    cover_go = root / "internal/media/cover.go"
    coverstore_go = root / "internal/media/coverstore.go"

    if main_go.exists():
        t = strip_go_comments(main_go.read_text(encoding="utf-8", errors="replace"))
        ok("WalkDir(" not in t, "启动流程不得含全库 WalkDir")
        ok("SweepStaleTxFiles(" not in t, "启动流程不得调用全库留底清扫")

    if tx_go.exists():
        t = strip_go_comments(tx_go.read_text(encoding="utf-8", errors="replace"))
        warn("sweepStaleTxInDir(" in t, "TxWrite 应做同目录懒清理")

    src = ""
    for p in (cover_go, coverstore_go):
        if p.exists():
            src += strip_go_comments(p.read_text(encoding="utf-8", errors="replace"))
    if src:
        warn("sha256" in src.lower(), "封面缓存应内容寻址")
        warn("Chtimes" not in src, "封面缓存不应 os.Chtimes 唤醒磁盘")


def main():
    default_root = find_root(Path(__file__).parent)
    ap = argparse.ArgumentParser()
    ap.add_argument("--root", default=str(default_root))
    root = Path(ap.parse_args().root).resolve()
    print("repo:", root)

    tools = root / "tools"
    gate_hc = load(tools / "check_hardcode.py", "gate_hc")
    gate_i18n = load(tools / "check_i18n.py", "gate_i18n")

    # 1. 重复 key
    src = (root / "cmd/musiclibdoc/web-src/00-i18n.js").read_text(encoding="utf-8")
    decode = getattr(gate_i18n, "decode_js_escapes", lambda s: s)
    keys = [decode(k) for k in re.findall(r'\n    "((?:[^"\\]|\\.)*)"\s*:', src)]
    dup = sorted(k for k, n in Counter(keys).items() if n > 1)
    ok(not dup, "EN 字典无重复 key", ", ".join(dup[:10]))

    # 2. 错误码覆盖率
    en_keys = set(keys)
    api, detail = go_codes(root)
    miss_api = sorted(c for c in api if "@api/" + c not in en_keys)
    miss_detail = sorted(c for c in detail if "@detail/" + c not in en_keys)
    ok(not miss_api, "Go API 错误码都有 @api/ 模板", ", ".join(miss_api[:10]))
    ok(not miss_detail, "Go detail 错误码都有 @detail/ 模板", ", ".join(miss_detail[:10]))
    print("      (api codes=%d, detail codes=%d)" % (len(api), len(detail)))

    # 3/4. 门禁探针
    hardcode_probe(gate_hc)
    i18n_probe(gate_i18n)
    design_invariants(root)

    print()
    if FAILS:
        print("FAILED %d 项: %s" % (len(FAILS), "; ".join(FAILS)))
        return 1
    print("ALL PASS (%d warnings)" % len(WARNS))
    return 0


if __name__ == "__main__":
    sys.exit(main())
