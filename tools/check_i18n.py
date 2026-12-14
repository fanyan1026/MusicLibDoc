#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""前端文案门禁：新增中文界面字面量必须走 tr()，不能继续散落在页面代码里。

- 只扫 cmd/musiclibdoc/web-src/*.js；
- 00-i18n.js 是文案字典本身，豁免；
- 已经写成 tr("中文") / tr(`中文 ${x}`) 的不算裸文案；
- 基线只允许下降，不允许上升。迁移一批后运行 --write 更新基线。
"""
import json
import re
import sys
from collections import Counter
from html.parser import HTMLParser
from pathlib import Path

for _stream in (sys.stdout, sys.stderr):
    try:
        _stream.reconfigure(encoding="utf-8")
    except (AttributeError, ValueError):
        pass

ROOT = Path(__file__).resolve().parent.parent
SRC = ROOT / "cmd" / "musiclibdoc" / "web-src"
INDEX = ROOT / "cmd" / "musiclibdoc" / "web" / "index.html"
LOGIN = ROOT / "cmd" / "musiclibdoc" / "web" / "login.html"
BASELINE = ROOT / "tools" / "i18n_baseline.json"
KEY_BASELINE = ROOT / "tools" / "i18n_key_baseline.json"
EXEMPT = {"00-i18n.js"}
# 语言选择器用各语言的自称，不翻译，也不计入 HTML 裸文案。
HTML_ALLOW = {
    "简体中文", "English",
    # 输入框里的示例路径、模板、分类值属于数据，不翻译。
    "/vol2/1000/影视库2/音乐/待整理",
    "/vol2/1000/影视库2/音乐",
    "{分类}/{专辑艺人}/{年} - {专辑}/{碟盘}/{曲号:02} - {歌名}",
    "华语 | mandopop,国语,华语 | han 日韩 | jpop,kpop,k-rock | kana 欧美 | pop,rock,欧美",
    "其它", "男歌手", "女歌手", "组合",
    "周深 = Zhou Shen 周深 = 查无此神 张学友 = Jacky Cheung",
    "例如：1000 alice",
}

STR_RE = re.compile(
    r'''"(?:\\.|[^"\\])*?[\u4e00-\u9fff]+(?:\\.|[^"\\])*"'''
    r"""|'(?:\\.|[^'\\])*?[\u4e00-\u9fff]+(?:\\.|[^'\\])*'"""
    r"|`(?:\\.|[^`\\])*?[\u4e00-\u9fff]+(?:\\.|[^`\\])*`",
    re.S,
)
TR_RE = re.compile(
    r"""\btr\s*\(\s*(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|`(?:\\.|[^`\\])*`)\s*[,)]""",
    re.S,
)


def strip_js_comments(src):
    """去掉 // 与 /* */ 注释，保留字符串和模板字符串里的 //。"""
    out = []
    i = 0
    quote = None
    while i < len(src):
        c = src[i]
        nxt = src[i + 1] if i + 1 < len(src) else ""
        if quote:
            out.append(c)
            if c == "\\" and i + 1 < len(src):
                out.append(src[i + 1])
                i += 2
                continue
            if c == quote:
                quote = None
            i += 1
            continue
        if c in ('"', "'", "`"):
            quote = c
            out.append(c)
            i += 1
            continue
        if c == "/" and nxt == "/":
            while i < len(src) and src[i] != "\n":
                i += 1
            continue
        if c == "/" and nxt == "*":
            i += 2
            while i + 1 < len(src) and not (src[i] == "*" and src[i + 1] == "/"):
                if src[i] == "\n":
                    out.append("\n")
                i += 1
            i += 2
            continue
        out.append(c)
        i += 1
    return "".join(out)


# trId(id, "中文默认值") 的第二个参数按设计就是中文：它既不是裸文案，
# 也不该被收进「中文原文 key」冻结集合。这里只定位该参数的字符串起始引号。
TRID_DEFAULT_ARG_RE = re.compile(
    r"""\btrId\s*\(\s*(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|`(?:\\.|[^`\\])*`"""
    r"""|[A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)*)\s*,\s*"""
    r"""("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|`(?:\\.|[^`\\])*`)"""
)


def trid_default_starts(src):
    """trId 第二个参数（中文默认值）里字符串字面量的起始偏移集合。"""
    return {m.start(1) for m in TRID_DEFAULT_ARG_RE.finditer(src)}


def iter_js_strings(src):
    """逐个产出 JS 字符串字面量：(起始行, 内容, 是否 tr() 源文案, 是否 trId 默认值, 引号)。

    用帧栈扫描：代码 / 模板字符串 / 模板占位 ${...} 表达式。
    模板里嵌套模板（如 `${cond ? `<b>${x}</b>` : ""}`）时，
    内层反引号不会再把外层模板提前结束，避免整段代码被误当成一个字符串。
    """
    i = 0
    line = 1
    frames = [{"kind": "code", "quote": None, "buf": [], "start": 1,
               "is_tr": False, "is_trid_default": False}]
    trid_defaults = trid_default_starts(src)

    def at_tr_prefix(pos):
        return bool(re.search(r"\btr\s*\($", src[:pos]))

    def bump(n):
        nonlocal line
        line += n

    while i < len(src):
        f = frames[-1]
        c = src[i]
        nxt = src[i + 1] if i + 1 < len(src) else ""

        if f["kind"] in ("code", "expr"):
            if c in ('"', "'", "`"):
                frames.append({
                    "kind": "template" if c == "`" else "string",
                    "quote": c, "buf": [], "start": line,
                    "is_tr": at_tr_prefix(i), "is_trid_default": i in trid_defaults,
                    "depth": 1,
                })
                i += 1
                continue
            if c == "/" and nxt == "/":
                while i < len(src) and src[i] != "\n":
                    i += 1
                continue
            if c == "/" and nxt == "*":
                i += 2
                while i + 1 < len(src) and not (src[i] == "*" and src[i + 1] == "/"):
                    if src[i] == "\n":
                        bump(1)
                    i += 1
                i += 2
                continue
            if c == "/":
                prefix = src[:i].rstrip()
                prev = prefix[-1:] or ""
                # return /"/ 这类正则字面量前面是关键字而不是单个符号；
                # 只按上一个字符判断会把 / 当除法，随后 " 被误当成 JS 字符串。
                regex_context = bool(re.search(
                    r"(?:return|case|typeof|delete|void|throw|in|of|yield|await)\s*$", prefix))
                if prev == "" or prev in "([{:;,=!&|?+-*%<>~^" or regex_context:
                    i += 1
                    in_class = False
                    while i < len(src):
                        ch = src[i]
                        if ch == "\\":
                            i += 2
                            continue
                        if ch == "[":
                            in_class = True
                        elif ch == "]":
                            in_class = False
                        elif ch == "/" and not in_class:
                            i += 1
                            break
                        elif ch == "\n":
                            break
                        i += 1
                    continue
            if f["kind"] == "expr":
                if c == "{":
                    f["depth"] += 1
                elif c == "}":
                    f["depth"] -= 1
                    if f["depth"] == 0:
                        frames.pop()
                        i += 1
                        continue
            if c == "\n":
                bump(1)
            i += 1
            continue

        # 字符串 / 模板字符串内部
        if c == "\\":
            f["buf"].append(src[i:i + 2])
            if nxt == "\n":
                bump(1)
            i += 2
            continue
        if f["kind"] == "template" and c == "$" and nxt == "{":
            frames.append({"kind": "expr", "quote": None, "buf": [], "start": line,
                           "is_tr": False, "is_trid_default": False, "depth": 1})
            i += 2
            continue
        if c == f["quote"]:
            yield (f["start"], "".join(f["buf"]), f["is_tr"],
                   f["is_trid_default"], f["quote"])
            frames.pop()
            i += 1
            continue
        if c == "\n":
            bump(1)
        f["buf"].append(c)
        i += 1


def template_static_text(content):
    """去掉模板字符串里的 ${...} 表达式，只留静态文本。"""
    out = []
    i = 0
    while i < len(content):
        if content[i:i + 2] == "${":
            i += 2
            depth = 1
            quote = None
            while i < len(content) and depth:
                c = content[i]
                if quote:
                    if c == "\\":
                        i += 2
                        continue
                    if c == quote:
                        quote = None
                elif c in ('"', "'", "`"):
                    quote = c
                elif c == "{":
                    depth += 1
                elif c == "}":
                    depth -= 1
                i += 1
            continue
        out.append(content[i])
        i += 1
    return "".join(out)


_JS_SIMPLE_ESCAPES = {
    "b": "\b", "f": "\f", "n": "\n", "r": "\r", "t": "\t",
    "v": "\v", "0": "\0", "\\": "\\", "'": "'", '"': '"', "`": "`",
}


def decode_js_escapes(text):
    """把 JS 字符串里的转义还原成运行时文本。

    门禁必须和浏览器看到的值一致：`"\\u65b0\\u589e"` 运行时会显示「新增」，
    如果按原始反斜杠计数就会漏掉。顺带处理 \\xXX、\\u{...} 和常见单字符转义。
    """
    out = []
    i = 0
    n = len(text)
    while i < n:
        c = text[i]
        if c != "\\" or i + 1 >= n:
            out.append(c)
            i += 1
            continue
        nxt = text[i + 1]
        if nxt == "u":
            if i + 2 < n and text[i + 2] == "{":
                end = text.find("}", i + 3)
                if end != -1:
                    try:
                        cp = int(text[i + 3:end], 16)
                        if 0 <= cp <= 0x10FFFF:
                            out.append(chr(cp))
                            i = end + 1
                            continue
                    except ValueError:
                        pass
            hex4 = text[i + 2:i + 6]
            if len(hex4) == 4 and all(ch in "0123456789abcdefABCDEF" for ch in hex4):
                out.append(chr(int(hex4, 16)))
                i += 6
                continue
        elif nxt == "x":
            hex2 = text[i + 2:i + 4]
            if len(hex2) == 2 and all(ch in "0123456789abcdefABCDEF" for ch in hex2):
                out.append(chr(int(hex2, 16)))
                i += 4
                continue
        elif nxt in _JS_SIMPLE_ESCAPES:
            out.append(_JS_SIMPLE_ESCAPES[nxt])
            i += 2
            continue
        elif nxt == "\n":
            i += 2
            continue
        elif nxt == "\r":
            i += 2
            if i < n and text[i] == "\n":
                i += 1
            continue
        # 非转义字符：JS 会丢掉反斜杠，只保留字符本身。
        out.append(nxt)
        i += 2
    return "".join(out)


_GO_SIMPLE_ESCAPES = {
    "a": "\a", "b": "\b", "f": "\f", "n": "\n", "r": "\r", "t": "\t",
    "v": "\v", "\\": "\\", "'": "'", '"': '"',
}


def decode_go_escapes(text):
    """解码 Go 字符串字面量里的 \\uXXXX / \\UXXXXXXXX / \\xXX / 八进制等。

    Go 的 \\x 和八进制是字节转义，连续多字节要按 UTF-8 合成一个字符；
    \\u / \\U 才是 Unicode 码点。
    """
    out = []
    byte_buf = []

    def flush_bytes():
        if byte_buf:
            out.append(bytes(byte_buf).decode("utf-8", "replace"))
            byte_buf.clear()

    i = 0
    n = len(text)
    while i < n:
        c = text[i]
        if c != "\\" or i + 1 >= n:
            flush_bytes()
            out.append(c)
            i += 1
            continue
        nxt = text[i + 1]
        if nxt in ("u", "U"):
            width = 4 if nxt == "u" else 8
            hexs = text[i + 2:i + 2 + width]
            if len(hexs) == width and all(ch in "0123456789abcdefABCDEF" for ch in hexs):
                flush_bytes()
                out.append(chr(int(hexs, 16)))
                i += 2 + width
                continue
        elif nxt == "x":
            hexs = text[i + 2:i + 4]
            if len(hexs) == 2 and all(ch in "0123456789abcdefABCDEF" for ch in hexs):
                byte_buf.append(int(hexs, 16))
                i += 4
                continue
        elif nxt in "01234567":
            octs = text[i + 1:i + 4]
            if len(octs) == 3 and all(ch in "01234567" for ch in octs):
                byte_buf.append(int(octs, 8))
                i += 4
                continue
        elif nxt in _GO_SIMPLE_ESCAPES:
            flush_bytes()
            out.append(_GO_SIMPLE_ESCAPES[nxt])
            i += 2
            continue
        elif nxt == "\n":
            flush_bytes()
            i += 2
            continue
        flush_bytes()
        out.append(nxt)
        i += 2
    flush_bytes()
    return "".join(out)


def literal_has_chinese(content, is_template=False):
    text = template_static_text(content) if is_template else content
    return bool(re.search(r"[\u4e00-\u9fff]", decode_js_escapes(text)))


def count_file(path):
    return count_text(path.read_text(encoding="utf-8"))


def data_marked_lines(text):
    """`// i18n-data` 标记覆盖的行号集合（1 基）。

    有些中文字面量本来就**不该翻译**：内置类别名（华语/日韩/欧美/其它）与
    性别分类名（男歌手/女歌手/组合）既是 config.json 里的键，也是整理时直接
    创建的磁盘目录名。把它们搬进 tr() 会让英文界面下新建的目录变成英文，
    和已有库对不上，所以它们是数据而不是界面文案。

    标记形式（都只影响被覆盖的行）：
      - 单行：`"华语": [...],  // i18n-data`
      - 区块：`// i18n-data:start` 到 `// i18n-data:end` 之间
    区块必须成对：缺 `:end` 会被 unterminated_data_blocks() 拦下，
    避免一个忘了收尾的标记把文件后半段全放行。
    """
    marked = set()
    in_block = False
    for no, line in enumerate(text.splitlines(), 1):
        if "i18n-data:start" in line:
            in_block = True
            continue
        if "i18n-data:end" in line:
            in_block = False
            continue
        if in_block or "i18n-data" in line:
            marked.add(no)
    return marked


def unterminated_data_blocks(paths):
    """检查 i18n-data 区块是否都成对收尾。"""
    problems = []
    for path in paths:
        text = path.read_text(encoding="utf-8")
        opened = text.count("i18n-data:start")
        closed = text.count("i18n-data:end")
        if opened != closed:
            problems.append(f"{path.name}: i18n-data 区块 {opened} 开 / {closed} 收，必须成对")
    return problems


def bare_js_texts(text):
    """返回未经 tr() / trId() 的中文字面量集合；模板只取静态文本。

    trId 的第二个参数是中文默认值，按规范本来就该是中文，不算裸文案。
    """
    items = []
    marked = data_marked_lines(text)
    for line, content, is_tr, is_trid_default, quote in iter_js_strings(text):
        if line in marked:
            continue
        if is_tr or is_trid_default or not literal_has_chinese(content, quote == "`"):
            continue
        raw = template_static_text(content) if quote == "`" else content
        items.append(decode_js_escapes(raw))
    return sorted(set(items))


def count_text(text):
    return len(bare_js_texts(text))


class _HTMLText(HTMLParser):
    """收集可见文本节点，跳过 script/style。"""

    def __init__(self):
        super().__init__(convert_charrefs=True)
        self.skip = 0
        self.text = []
        self.attrs = []

    def handle_starttag(self, tag, attrs):
        if tag in ("script", "style"):
            self.skip += 1
        if not self.skip:
            for name, value in attrs:
                if name in ("title", "placeholder", "aria-label", "alt") and value:
                    value = " ".join(value.split())
                    if re.search(r"[\u4e00-\u9fff]", value):
                        self.attrs.append(value)

    def handle_endtag(self, tag):
        if tag in ("script", "style"):
            self.skip = max(0, self.skip - 1)

    def handle_data(self, data):
        if self.skip:
            return
        text = " ".join(data.split())
        if text and re.search(r"[\u4e00-\u9fff]", text):
            self.text.append(text)


def en_dict_keys():
    """00-i18n.js 的 en 表 key 集合，用来判断 HTML 文案是否有英文。"""
    src = (SRC / "00-i18n.js").read_text(encoding="utf-8")
    return {decode_js_escapes(k) for k in re.findall(r'\n    "((?:[^"\\]|\\.)*)"\s*:', src)}


def en_dict_duplicate_keys():
    """en 表重复 key 会静默覆盖前一条，直接判失败。"""
    src = (SRC / "00-i18n.js").read_text(encoding="utf-8")
    keys = [decode_js_escapes(k)
            for k in re.findall(r'\n    "((?:[^"\\]|\\.)*)"\s*:', src)]
    return sorted((key, n) for key, n in Counter(keys).items() if n > 1)


def html_missing_items(path):
    """静态 HTML 可见中文里，没有英文表 key 的部分。"""
    parser = _HTMLText()
    parser.feed(path.read_text(encoding="utf-8"))
    keys = en_dict_keys()
    items = parser.text + parser.attrs
    return sorted({text for text in items if text not in HTML_ALLOW and text not in keys})


def count_html(path):
    return len(html_missing_items(path))


def html_script_missing_items(path):
    text = path.read_text(encoding="utf-8")
    bodies = re.findall(r"<script(?:\s[^>]*)?>(.*?)</script>", text, re.S)
    items = []
    for body in bodies:
        items.extend(bare_js_texts(body))
    return sorted(set(items))


def count_html_scripts(path):
    """登录页/首页的内联脚本不在 web-src 里，单独按 JS 字面量统计。"""
    return len(html_script_missing_items(path))


def tr_keys_in_text(text):
    """text 里 tr("中文…") 的源文案 key（含行号）。"""
    out = []
    for line, content, is_tr, _, quote in iter_js_strings(text):
        if not is_tr or not literal_has_chinese(content, quote == "`"):
            continue
        key = template_static_text(content) if quote == "`" else content
        # 运行时 tr() 拿到的是解码后的文本；必须同样解码，否则 \u65b0 这类
        # 写法会被误判成已查表或漏查。
        key = decode_js_escapes(key)
        # 不做空白压缩：运行时 tr() 按原始整串精确查表，门禁压缩后会把
        # 多行/带空格的 key 误判为已翻译，实际运行时仍回退中文。
        if key:
            out.append((line, key))
    return out


def count_tr_missing_text(text, keys):
    return [(line, key) for line, key in tr_keys_in_text(text) if key not in keys]


def source_texts():
    """可能写界面文案的源码：(显示名, 文本)。

    login.html 是独立页面，不加载 app.js，但同样加载 i18n.js，内联脚本里
    也可以直接调用 tr/trId；不扫这里就会漏掉登录页的文案问题。
    """
    out = []
    for path in sorted(SRC.glob("*.js")):
        if path.name not in EXEMPT:
            out.append((path.name, path.read_text(encoding="utf-8")))
    if LOGIN.exists():
        text = LOGIN.read_text(encoding="utf-8")
        for body in re.findall(r"<script(?:\s[^>]*)?>(.*?)</script>", text, re.S):
            out.append(("login.html", body))
    return out


def chinese_dict_keys():
    """英文表里以中文原文做 key 的条目，作为「冻结集合」的来源。"""
    return [k for k in en_dict_keys() if re.search(r"[\u4e00-\u9fff]", k)]


def frozen_key_baseline():
    if not KEY_BASELINE.exists():
        return None
    data = json.loads(KEY_BASELINE.read_text(encoding="utf-8"))
    return set(data.get("keys", []))


def new_chinese_keys():
    """冻结之后新增的「中文原文当 key」文案：新文案必须改用 trId。"""
    frozen = frozen_key_baseline()
    if frozen is None:
        return [f"缺少 {KEY_BASELINE.relative_to(ROOT)}，先运行 python tools/check_i18n.py --freeze-keys"]
    hits = []
    for name, text in source_texts():
        for line, key in tr_keys_in_text(text):
            if key not in frozen:
                hits.append(f"{name}:{line} {key}")
    return hits


TRID_RE = re.compile(
    r"""\btrId\(\s*("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|`(?:\\.|[^`\\])*`)"""
)
TRID_ID_RE = re.compile(r"[a-z][a-z0-9]*(?:[._][a-z0-9]+)+")


def trid_problems():
    """trId 的 id 必须是稳定命名空间且已有英文条目，且带上中文默认值。"""
    keys = en_dict_keys()
    bad = []
    for name, text in source_texts():
        for m in TRID_RE.finditer(text):
            ident = decode_js_escapes(m.group(1)[1:-1])
            line = text.count("\n", 0, m.start()) + 1
            if re.search(r"[\u4e00-\u9fff]", ident):
                bad.append(f"{name}:{line} id 不能是中文：{ident}")
                continue
            if not TRID_ID_RE.fullmatch(ident):
                bad.append(f"{name}:{line} id 需形如 ui.main.xxx：{ident}")
                continue
            if ident not in keys:
                bad.append(f"{name}:{line} 缺英文条目：{ident}")
            if not text[m.end():m.end() + 4].lstrip().startswith(","):
                bad.append(f"{name}:{line} 缺少中文默认值：{ident}")
    return bad


def tr_missing():
    """所有 tr() 的中文 key 都必须有英文条目，避免运行时静默退回中文。"""
    keys = en_dict_keys()
    missing = []
    for name, text in source_texts():
        for line, key in count_tr_missing_text(text, keys):
            missing.append(f"{name}:{line} {key}")
    return missing


GO_BASELINE = ROOT / "tools" / "i18n_go_baseline.json"
GO_CN_ERR_RE = re.compile(
    r'(?:fmt\.Errorf|errors\.New)\(\s*("(?:\\.|[^"\\])*"|`(?:\\.|[^`\\])*`)'
)
GO_STR_LITERAL_RE = re.compile(r'"((?:[^"\\]|\\.)*)"|`([^`\\]*)`')

# 直接进界面的调用：参数里的中文会在英文界面原样显示，只能靠 trServer 的
# 历史句式兜底。历史上写死的中文冻结进基线，新增的必须走 code + params。
# 元组是 (函数名, code 参数下标, 需要检查的参数下标, 是否只算任务对象的方法调用)：
# None 表示「全部参数」或「没有 code 可放行」。Logf 要看接收者——store.Logf 是
# 服务端控制台日志，不进界面，只有 j.Logf（任务日志）才算 UI 边界。
UI_TEXT_CALLS = (
    ("SetSummary", None, None, False),
    ("SetStage", None, 1, False),
    ("SetStageC", 2, 1, False),
    ("LogP", 2, 1, False),
    ("Logf", None, 1, True),
)
# SetSummary 的结果对象里带了稳定码，中文就只是旧客户端兜底，和 LogP 同理放行。
UI_CODE_KEY_RE = re.compile(
    r'"(?:reason|error|message|details|title|verdict|log|stage)_code"\s*:'
)
CONSOLE_LOGGER = "store"


def _chinese_literals(expr):
    """表达式里的中文字符串字面量（解码后）；变量拼接的部分无法静态判断。"""
    out = []
    for m in GO_STR_LITERAL_RE.finditer(expr or ""):
        raw = m.group(1) if m.group(1) is not None else m.group(2)
        text = decode_go_escapes(raw)
        if re.search(r"[\u4e00-\u9fff]", text):
            out.append(text)
    return out


def _code_present(expr):
    """code 参数是否真的传了：空串 / nil 都算没传。"""
    e = (expr or "").strip()
    return bool(e) and e not in ('""', "``", "nil")


def _receiver_of(text, pos):
    """调用点前面的接收者标识符（`j.Logf` → j）；不是方法调用返回空串。"""
    i = pos - 1
    if i < 0 or text[i] != ".":
        return ""
    i -= 1
    end = i + 1
    while i >= 0 and (text[i].isalnum() or text[i] in "_$"):
        i -= 1
    return text[i + 1:end]


def go_ui_boundary_items():
    """UI 边界调用里写死的中文（文件::函数::文本）。

    只扫会直接进界面的入口，不把全仓库的 fmt.Errorf 都算进来——内部诊断中文
    不需要为了英文界面改英文。带 code 的 LogP / SetStageC 放行：中文只是旧
    客户端兜底，前端按 code 本地化。SetSummary 的结果对象里出现 *_code 时
    同样放行。store.Logf 是控制台日志，不算界面。
    """
    items = set()
    for base in ("internal", "cmd"):
        for path in sorted((ROOT / base).rglob("*.go")):
            if path.name.endswith("_test.go") or "testdata" in path.parts:
                continue
            text = path.read_text(encoding="utf-8")
            rel = path.relative_to(ROOT).as_posix()
            for name, code_idx, text_idx, need_method in UI_TEXT_CALLS:
                for pos, args in go_call_sites(text, name):
                    if need_method and _receiver_of(text, pos) in ("", CONSOLE_LOGGER):
                        continue
                    if code_idx is not None and len(args) > code_idx and _code_present(args[code_idx]):
                        continue
                    targets = args if text_idx is None else args[text_idx:text_idx + 1]
                    for arg in targets:
                        if text_idx is None and UI_CODE_KEY_RE.search(arg):
                            continue
                        for msg in _chinese_literals(arg):
                            items.add(f"{rel}::{name}::{msg}")
    return items


def go_chinese_error_items():
    """生产代码里会透到界面的中文文本（文件::文本）。

    两来源：
    - fmt.Errorf / errors.New 直接用中文构造的错误（可能包成 AppError / DetailError）；
    - SetSummary / SetStage / Logf 等 UI 边界调用里写死的中文。
    新增必须走 code+params，否则英文界面会退回中文。
    """
    items = set()
    for base in ("internal", "cmd"):
        for path in sorted((ROOT / base).rglob("*.go")):
            if path.name.endswith("_test.go") or "testdata" in path.parts:
                continue
            text = path.read_text(encoding="utf-8")
            rel = path.relative_to(ROOT).as_posix()
            for m in GO_CN_ERR_RE.finditer(text):
                msg = decode_go_escapes(m.group(1)[1:-1])
                if re.search(r"[\u4e00-\u9fff]", msg):
                    items.add(f"{rel}::{msg}")
    return items | go_ui_boundary_items()


def go_chinese_error_new():
    """冻结之外新增的中文错误文本：界面文案应改成错误码。"""
    if not GO_BASELINE.exists():
        return [f"缺少 {GO_BASELINE.relative_to(ROOT)}，先运行 python tools/check_i18n.py --write-go"]
    frozen = set(json.loads(GO_BASELINE.read_text(encoding="utf-8")).get("items", []))
    return sorted(go_chinese_error_items() - frozen)


def go_err_missing():
    """httpapi 里 WriteErr 的单一中文字面量必须能在英文表里查到。"""
    keys = en_dict_keys()
    missing = []
    for path in sorted((ROOT / "internal" / "httpapi").glob("*.go")):
        text = path.read_text(encoding="utf-8")
        for m in re.finditer(r"WriteErr\(([^\n]*?)\)", text):
            lm = re.search(r'"((?:[^"\\]|\\.)*)"\s*$', m.group(1))
            if not lm:
                continue
            msg = decode_go_escapes(lm.group(1))
            if re.search(r"[\u4e00-\u9fff]", msg) and msg not in keys:
                line = text.count("\n", 0, m.start()) + 1
                missing.append(f"{path.name}:{line} {msg}")
    return missing


def go_code_missing():
    """WriteErrC / WriteErrE 的错误码必须有 @api/<code> 英文模板。"""
    keys = en_dict_keys()
    missing = []
    for path in sorted((ROOT / "internal" / "httpapi").glob("*.go")):
        text = path.read_text(encoding="utf-8")
        # WriteErrE 的 fallback code 也决定英文界面看到哪条模板：漏了就会
        # 把中文 error 原文直接顶上去，和 WriteErrC 一样必须纳入门禁。
        for pat in (r'WriteErrC\(\s*[^,]+,\s*[^,]+,\s*"([a-z_]+)"',
                    r'WriteErrE\(\s*[^,]+,\s*[^,]+,\s*[^,]+,\s*"([a-z_]+)"'):
            for m in re.finditer(pat, text):
                code = m.group(1)
                if "@api/" + code not in keys:
                    line = text.count("\n", 0, m.start()) + 1
                    missing.append(f"{path.name}:{line} @api/{code}")
    return missing


JOB_TEXT_PATTERNS = (
    re.compile(r'SetStage\(\s*"([^"]*)"\s*,\s*"([^"]*)"\s*\)'),
    re.compile(r'Tick\(\s*[^,]+,\s*"([^"]*)"\s*\)'),
    re.compile(r'Logf\(\s*"[^"]*"\s*,\s*"([^"]*)"\s*\)'),
    re.compile(r'NewJob\(\s*"([^"]*)"\s*,'),
)


def go_apperr_code_missing():
    """core.NewAppError 的领域错误码必须有 @api/<code> 英文模板。"""
    keys = en_dict_keys()
    missing = []
    for path in sorted((ROOT / "internal").rglob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        text = path.read_text(encoding="utf-8")
        for m in re.finditer(r'NewAppError\(\s*"([a-z][a-z0-9_]+)"', text):
            code = m.group(1)
            if "@api/" + code not in keys:
                line = text.count("\n", 0, m.start()) + 1
                missing.append(f"{path.relative_to(ROOT)}:{line} @api/{code}")
    return missing


def go_detail_code_missing():
    """detail_code 与 NewDetailError 的码必须有 @detail/<code> 英文模板。"""
    keys = en_dict_keys()
    missing = []
    patterns = (
        r'"detail_code"\s*:\s*"([a-z][a-z0-9_]+)"',
        r'NewDetailError\(\s*"([a-z][a-z0-9_]+)"',
    )
    for path in sorted((ROOT / "internal").rglob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        text = path.read_text(encoding="utf-8")
        for pat in patterns:
            for m in re.finditer(pat, text):
                code = m.group(1)
                if "@detail/" + code not in keys:
                    line = text.count("\n", 0, m.start()) + 1
                    missing.append(f"{path.relative_to(ROOT)}:{line} @detail/{code}")
    return missing


def go_tx_derived_detail_code_missing():
    """txwrite.go 动态派生的事务码也必须有 @detail/<code> 模板。

    这里的 code 是 base + "_restored"/"_deleted" 拼出来的，普通
    NewDetailError("...") 字面量扫描看不到。直接读 base 列表和后缀常量，
    以后在 txDetailBaseCodes 里加码会自动被拦住。
    """
    src = ROOT / "internal" / "store" / "txwrite.go"
    if not src.exists():
        return []
    text = src.read_text(encoding="utf-8")
    base_block = re.search(
        r"txDetailBaseCodes\s*=\s*\[\]string\{([\s\S]*?)\}", text)
    if not base_block:
        return ["internal/store/txwrite.go 找不到 txDetailBaseCodes"]
    bases = re.findall(r'"([a-z][a-z0-9_]+)"', base_block.group(1))
    suffixes = re.findall(
        r'txDetail(?:Restored|Deleted)Suffix\s*=\s*"([^"]+)"', text)
    if not suffixes:
        return ["internal/store/txwrite.go 找不到 txDetail 状态后缀"]
    keys = en_dict_keys()
    missing = []
    for base in bases:
        for suffix in suffixes:
            code = base + suffix
            if "@detail/" + code not in keys:
                missing.append(f"internal/store/txwrite.go @detail/{code}")
    return missing


def go_job_missing():
    """任务标题/阶段/固定消息/固定日志必须有英文条目。

    只检查直接写成单个字符串字面量的调用；拼接和 fmt.Sprintf 生成的
    动态消息后续改 code+params，不在这里强求。
    """
    keys = en_dict_keys()
    missing = []
    for path in sorted((ROOT / "internal" / "jobs").glob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        text = path.read_text(encoding="utf-8")
        for pat in JOB_TEXT_PATTERNS:
            for m in pat.finditer(text):
                groups = m.groups()
                for s in groups:
                    if not s:
                        continue
                    s = decode_go_escapes(s)
                    if not re.search(r"[\u4e00-\u9fff]", s):
                        continue
                    if s not in keys:
                        line = text.count("\n", 0, m.start()) + 1
                        missing.append(f"{path.name}:{line} {s[:40]}")
    return missing


def _call_body(text, open_idx):
    """返回 open_idx 处 '(' 对应的完整参数串（按括号平衡，跳过字符串）。"""
    depth = 1
    i = open_idx + 1
    quote = ""
    while i < len(text):
        ch = text[i]
        if quote:
            if ch == "\\" and quote == '"':
                i += 2
                continue
            if ch == quote:
                quote = ""
        elif ch in ('"', "`"):
            quote = ch
        elif ch == "(":
            depth += 1
        elif ch == ")":
            depth -= 1
            if depth == 0:
                return text[open_idx + 1:i]
        i += 1
    return text[open_idx + 1:]


def _call_codes(text, func_name):
    """取出 func_name(...) 调用里形如 "code", params 的最后一段字面量码。

    必须按括号平衡截取调用体：宽松的「向后 800 字符」匹配会把相邻
    LogP/SetStageC 的码算到别的调用头上。
    """
    out = []
    for m in re.finditer(r"\b" + func_name + r"\(", text):
        body = _call_body(text, m.end() - 1)
        for cm in re.finditer(r'"([a-z][a-z0-9_]+)"\s*,\s*(?:core\.Obj|nil|params)\b', body):
            out.append((m.start(), cm.group(1)))
    return out


def go_job_code_missing():
    """SetStageC / TickC 的任务消息 code 必须有 @job/<code> 英文模板。"""
    keys = en_dict_keys()
    missing = []
    for path in sorted((ROOT / "internal" / "jobs").glob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        text = path.read_text(encoding="utf-8")
        for func_name in ("SetStageC", "TickC"):
            for pos, code in _call_codes(text, func_name):
                if "@job/" + code not in keys:
                    line = text.count("\n", 0, pos) + 1
                    missing.append(f"{path.name}:{line} @job/{code}")
        # 动态标题走 StartAuto/NewJobC 的 title_code，同样要有 @job 模板。
        for m in re.finditer(r'"title_code":\s*"([a-z][a-z0-9_]+)"', text):
            code = m.group(1)
            if "@job/" + code not in keys:
                line = text.count("\n", 0, m.start()) + 1
                missing.append(f"{path.name}:{line} @job/{code}")
    return missing


def go_reason_code_missing():
    """任务/预览里失败、跳过行的中文 reason 必须带 reason_code，且有 @api 模板。"""
    keys = en_dict_keys()
    missing = []
    paths = sorted((ROOT / "internal" / "jobs").glob("*.go")) + [ROOT / "internal" / "httpapi" / "server.go"]
    for path in paths:
        if path.name.endswith("_test.go"):
            continue
        text = path.read_text(encoding="utf-8")
        for m in re.finditer(r'"reason":\s*"([^"]*[\u4e00-\u9fa5][^"]*)"', text):
            window = text[max(0, m.start() - 240):m.end() + 240]
            if '"reason_code"' not in window:
                line = text.count("\n", 0, m.start()) + 1
                missing.append(f"{path.name}:{line} 缺少 reason_code：{m.group(1)[:24]}")
        for m in re.finditer(r'"reason_code":\s*"([a-z][a-z0-9_]+)"', text):
            code = m.group(1)
            if "@api/" + code not in keys:
                line = text.count("\n", 0, m.start()) + 1
                missing.append(f"{path.name}:{line} @api/{code}")
    return missing


def go_message_code_missing():
    """接口成功/诊断消息的 message_code、fix 的成功码必须有 @api/<code> 模板。

    码写成局部变量（`code := "cover_gc_done"`、`code := map[string]string{...}[k]`）
    时按所在函数的字面量赋值展开；多返回值（`ok, code, msg := fix.SetFlag(...)`）
    解析不到就跳过，这类码由下面 fix 包 return true/false 的扫描兜住。
    """
    keys = en_dict_keys()
    missing = []
    http_files = sorted((ROOT / "internal" / "httpapi").glob("*.go"))
    for path in http_files:
        text = path.read_text(encoding="utf-8")
        for m in re.finditer(
                r'"(?:message|verdict)_code"\s*:\s*'
                r'(?:"([a-z][a-z0-9_]+)"|([A-Za-z_][A-Za-z0-9_]*)(?![.\w]))', text):
            lit, ident = m.group(1), m.group(2)
            codes = [lit] if lit else sorted(go_ident_code_values(text, ident, m.start()) or ())
            for code in codes:
                if "@api/" + code not in keys:
                    line = text.count("\n", 0, m.start()) + 1
                    missing.append(f"{path.name}:{line} @api/{code}")
    # fix.SetFlag 的消息码经多返回值透传给前端（message_code / reason_code），
    # 成功与失败分支都要能翻译。
    for path in sorted((ROOT / "internal" / "fix").glob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        text = path.read_text(encoding="utf-8")
        for m in re.finditer(r'return (?:true|false), "([a-z][a-z0-9_]+)"', text):
            code = m.group(1)
            if "@api/" + code not in keys:
                line = text.count("\n", 0, m.start()) + 1
                missing.append(f"{path.name}:{line} @api/{code}")
    # Cookie 登录态体检的码由 provider 返回、httpapi 原样透传，同样要能翻译。
    for path in sorted((ROOT / "internal" / "provider").glob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        text = path.read_text(encoding="utf-8")
        for m in re.finditer(r'"(cookie_[a-z0-9_]+)"(?![ \t]*:)' , text):
            code = m.group(1)
            if "@api/" + code not in keys:
                line = text.count("\n", 0, m.start()) + 1
                missing.append(f"{path.name}:{line} @api/{code}")
    return missing


def go_scan_code_missing():
    """scan 进度事件里带 Code 的固定句式必须有 @job/<code> 英文模板。"""
    keys = en_dict_keys()
    missing = []
    for path in sorted((ROOT / "internal" / "scan").glob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        text = path.read_text(encoding="utf-8")
        for m in re.finditer(r'Code:\s*"([a-z][a-z0-9_]+)"', text):
            code = m.group(1)
            if "@job/" + code not in keys:
                line = text.count("\n", 0, m.start()) + 1
                missing.append(f"{path.name}:{line} @job/{code}")
    return missing


def go_autoscrape_code_missing():
    """自动刮削状态摘要的段 code 必须有 @autoscrape/<code> 英文模板。"""
    keys = en_dict_keys()
    missing = []
    for path in sorted((ROOT / "internal" / "jobs").glob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        text = path.read_text(encoding="utf-8")
        for m in re.finditer(r'autoStatePart\(\s*"([a-z][a-z0-9_]+)"', text):
            code = m.group(1)
            if "@autoscrape/" + code not in keys:
                line = text.count("\n", 0, m.start()) + 1
                missing.append(f"{path.name}:{line} @autoscrape/{code}")
    return missing


def go_job_log_missing():
    """LogC / LogP 的任务日志 code 必须有 @joblog/<code> 英文模板。"""
    keys = en_dict_keys()
    missing = []
    for path in sorted((ROOT / "internal" / "jobs").glob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        text = path.read_text(encoding="utf-8")
        for pat in (r'LogP\([\s\S]{0,500}?"([a-z][a-z0-9_]+)"\s*,\s*(?:core\.Obj|nil|params)\b',
                    r'LogC\([\s\S]{0,500}?"([a-z][a-z0-9_]+)"\s*\)'):
            for m in re.finditer(pat, text):
                code = m.group(1)
                if "@joblog/" + code not in keys:
                    line = text.count("\n", 0, m.start()) + 1
                    missing.append(f"{path.name}:{line} @joblog/{code}")
    return missing


def go_job_raw_failure():
    """失败任务和错误/告警日志不能绕过稳定 code 直接写中文。"""
    missing = []
    patterns = (
        (r'SetStage\(\s*"失败"', "失败任务必须使用 SetStageC"),
        (r'Logf\(\s*"(?:error|warn)"', "error/warn 日志必须使用 LogC/LogP"),
    )
    for path in sorted((ROOT / "internal" / "jobs").glob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        text = path.read_text(encoding="utf-8")
        for pat, message in patterns:
            for m in re.finditer(pat, text):
                line = text.count("\n", 0, m.start()) + 1
                missing.append(f"{path.name}:{line} {message}")
    return missing


def go_item_code_missing():
    """逐项错误/提示 code 必须有 @api/<code> 英文模板。"""
    keys = en_dict_keys()
    missing = []
    for path in sorted((ROOT / "internal").rglob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        text = path.read_text(encoding="utf-8")
        for m in re.finditer(r'"(?:error|note|message)_code"\s*:\s*"([a-z][a-z0-9_]+)"', text):
            code = m.group(1)
            if "@api/" + code not in keys:
                line = text.count("\n", 0, m.start()) + 1
                missing.append(f"{path.relative_to(ROOT)}:{line} @api/{code}")
    return missing


# 前端由 trApiParams() 生成的派生占位符，不需要后端单独给参数。
TEMPLATE_PARAM_DERIVED = {"detail", "detail_text", "detail_reason", "detail_reason_text"}
TEMPLATE_PLACEHOLDER_RE = re.compile(r"\{([a-z][a-z0-9_]*)\}")
GO_OBJ_LITERAL_RE = re.compile(r"(?:core\.)?Obj\s*\{")
GO_CODE_ARG_RE = re.compile(r'^"([a-z][a-z0-9_]+)"$')


def en_dict_texts():
    """00-i18n.js 的 en 表 key → 模板文本（单行字符串）。"""
    src = (SRC / "00-i18n.js").read_text(encoding="utf-8")
    out = {}
    for m in re.finditer(r'\n    "((?:[^"\\]|\\.)*)"\s*:\s*"((?:[^"\\]|\\.)*)"', src):
        out[decode_js_escapes(m.group(1))] = decode_js_escapes(m.group(2))
    return out


def go_balanced_body(text, open_idx):
    """从 { 或 ( 的位置取到配对的右括号之间的内容，跳过字符串里的括号。"""
    depth = 0
    i = open_idx
    quote = None
    while i < len(text):
        c = text[i]
        if quote:
            if c == "\\":
                i += 2
                continue
            if c == quote:
                quote = None
            i += 1
            continue
        if c in ('"', "'", "`"):
            quote = c
            i += 1
            continue
        if c in "{(":
            depth += 1
        elif c in "})":
            depth -= 1
            if depth == 0:
                return text[open_idx + 1:i]
        i += 1
    return None


def go_call_sites(text, name):
    """逐个调用点产出 (起始偏移, 顶层参数列表)；函数声明里的形参不是字面量码，会被跳过。"""
    calls = []
    for m in re.finditer(r"\b" + re.escape(name) + r"\(", text):
        open_idx = m.end() - 1
        depth = 0
        args = []
        cur = []
        quote = None
        i = open_idx
        while i < len(text):
            c = text[i]
            if quote:
                cur.append(c)
                if c == "\\":
                    if i + 1 < len(text):
                        cur.append(text[i + 1])
                    i += 2
                    continue
                if c == quote:
                    quote = None
                i += 1
                continue
            if c in ('"', "'", "`"):
                quote = c
                cur.append(c)
                i += 1
                continue
            if c in "{(":
                depth += 1
                if depth > 1:
                    cur.append(c)
                i += 1
                continue
            if c in "})":
                depth -= 1
                if depth == 0:
                    args.append("".join(cur))
                    calls.append((m.start(), [a.strip() for a in args]))
                    break
                cur.append(c)
                i += 1
                continue
            if c == "," and depth == 1:
                args.append("".join(cur))
                cur = []
                i += 1
                continue
            cur.append(c)
            i += 1
    return calls


def go_calls(text, name):
    """只要参数列表的便捷封装。"""
    return [args for _, args in go_call_sites(text, name)]


def go_obj_keys(expr):
    """core.Obj{...} 字面量的顶层 key；不是字面量返回 None（交给调用方跳过）。"""
    expr = expr.strip()
    m = GO_OBJ_LITERAL_RE.match(expr)
    if not m:
        return None
    body = go_balanced_body(expr, m.end() - 1)
    if body is None:
        return None
    keys = set(re.findall(r'"([a-z_][a-z0-9_]*)"\s*:', body))
    if not keys and body.strip():
        return None
    return keys


def go_ident_obj_keys(text, ident):
    """params 变量的同名赋值字面量 key 并集；找不到字面量赋值返回 None。"""
    keys = None
    for m in re.finditer(r"\b" + re.escape(ident) + r"\s*:?=\s*(?:core\.)?Obj\s*\{", text):
        body = go_balanced_body(text, m.end() - 1)
        if body is None:
            continue
        got = set(re.findall(r'"([a-z_][a-z0-9_]*)"\s*:', body))
        keys = got if keys is None else keys | got
    return keys


# xxx_code / xxx_params 键对：模板占位符同样必须由 params 提供，
# 否则 formatText 会把缺失的 {x} 原样显示在英文界面上。
KV_CODE_PREFIX = {
    "message": "@api/",
    "reason": "@api/",
    "title": "@job/",
    "verdict": "@api/",
}
KV_CODE_RE = re.compile(
    r'"(message|reason|title|verdict)_code"\s*:\s*'
    r'(?:"([a-z][a-z0-9_]+)"|([A-Za-z_][A-Za-z0-9_]*)(?![.\w]))')


_FUNC_RE = re.compile(r"\bfunc\b")


def _func_scope_start(text, pos):
    """pos 最近的外层函数（含闭包）体起点；找不到返回 0。

    只取「用到这个标识符的地方」所在的函数，避免把同名变量在别的 handler 里的
    赋值也算进来。注释里出现 func 时只会把范围切小（解析不到就跳过），不误报。
    """
    idx = -1
    for m in _FUNC_RE.finditer(text, 0, pos):
        idx = m.start()
    if idx < 0:
        return 0
    brace = text.find("{", idx)
    if brace < 0 or brace > pos:
        return 0
    return brace + 1


def _split_top_commas(s):
    """按同层逗号切分表达式列表，忽略字符串和括号里的逗号。"""
    parts, cur, depth, quote = [], [], 0, None
    i = 0
    while i < len(s):
        c = s[i]
        if quote:
            cur.append(c)
            if c == "\\" and i + 1 < len(s):
                cur.append(s[i + 1])
                i += 2
                continue
            if c == quote:
                quote = None
            i += 1
            continue
        if c == "/" and s[i:i + 2] == "//":
            break
        if c in ('"', "`"):
            quote = c
            cur.append(c)
            i += 1
            continue
        if c in "{[(":
            depth += 1
        elif c in "}])":
            depth -= 1
        elif c == "," and depth == 0:
            parts.append("".join(cur))
            cur = []
            i += 1
            continue
        cur.append(c)
        i += 1
    parts.append("".join(cur))
    return parts


def _statement_rhs(scope, i):
    """从 i 起取一条赋值语句的右侧源码：同层换行或分号收尾，支持跨行的复合字面量。"""
    start = i
    depth = 0
    quote = None
    while i < len(scope):
        c = scope[i]
        if quote:
            if c == "\\":
                i += 2
                continue
            if c == quote:
                quote = None
            i += 1
            continue
        if c in ('"', "`"):
            quote = c
            i += 1
            continue
        if c in "{([":
            depth += 1
        elif c in "})]":
            if depth == 0:
                break
            depth -= 1
        elif c in "\n;" and depth == 0:
            break
        i += 1
    return scope[start:i]


def _value_after_colon(s):
    """取 map 字面量一项里冒号后面的值源码；没有同层冒号返回 None。"""
    depth = 0
    quote = None
    i = 0
    while i < len(s):
        c = s[i]
        if quote:
            if c == "\\":
                i += 2
                continue
            if c == quote:
                quote = None
            i += 1
            continue
        if c in ('"', "`"):
            quote = c
            i += 1
            continue
        if c in "{[(":
            depth += 1
        elif c in "}])":
            depth -= 1
        elif c == ":" and depth == 0:
            return s[i + 1:]
        i += 1
    return None


def _literal_code_values(raw):
    """赋值右侧能静态确定的码集合；不是可判断的字面量形状就返回 None。

    支持字符串字面量、`map[string]string{...}`（取冒号后的值）、`[]string{...}`
    （取全部元素），以及它们后面紧跟的索引（`map[...]{...}[flag]`）。
    """
    lm = re.fullmatch(r'"((?:[^"\\]|\\.)*)"', raw)
    if lm:
        value = decode_go_escapes(lm.group(1))
        return {value} if value else set()

    mm = re.match(r"(map\[string\]string\s*|\[\]string\s*)\{", raw)
    if not mm:
        return None
    brace = mm.end() - 1
    body = go_balanced_body(raw, brace)
    if body is None:
        return None
    rest = raw[brace + 2 + len(body):].strip()
    if rest and not rest.startswith("["):
        return None
    is_map = mm.group(1).startswith("map")
    values = set()
    for entry in _split_top_commas(body):
        if not entry.strip():
            continue
        expr = _value_after_colon(entry) if is_map else entry
        if expr is None:
            return None
        em = re.fullmatch(r'"((?:[^"\\]|\\.)*)"', expr.strip())
        if not em:
            return None
        value = decode_go_escapes(em.group(1))
        if value:
            values.add(value)
    return values


def _assign_value(scope, m):
    """取 ident 在本次赋值里对应的 RHS 表达式与它在 LHS 里的下标。

    三种形状：`code := "x"`、`a, b = "x", "y"`、`ok, code, msg := fix.SetFlag(...)`。
    最后一种是单表达式多返回值，RHS 只有一段，靠下标对齐返回位置。
    """
    i = m.start()
    while i > 0 and scope[i - 1] in "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_, \t":
        i -= 1
    # LHS 起点紧跟在括号后面时是调用实参（如 `f(a, code, b)`），不是赋值。
    if i > 0 and scope[i - 1] in "([{":
        return None
    index = scope[i:m.start()].count(",")
    line_end = len(scope)
    for stop in ("\n", ";"):
        k = scope.find(stop, m.end())
        if k >= 0:
            line_end = min(line_end, k)
    op = re.search(r"(?::=|=)(?!=)", scope[m.end():line_end])
    if not op:
        return None
    parts = _split_top_commas(_statement_rhs(scope, m.end() + op.end()))
    if len(parts) == 1:
        return parts[0].strip(), index
    if index >= len(parts):
        return None
    return parts[index].strip(), index


_RETURN_CODES = None


def go_return_codes():
    """函数名 -> {返回值下标: 码集合}，只认 `return true/false, "code", ...` 形状。

    典型是 `fix.SetFlag` 这类 `(bool, code, msg)` 的函数：调用点
    `ok, code, msg := fix.SetFlag(...)` 的 code 无法从字面量赋值解析，
    靠这里的返回值展开，才能把 reason_code / message_code 的模板占位符
    和调用方 params 对上。
    """
    global _RETURN_CODES
    if _RETURN_CODES is not None:
        return _RETURN_CODES
    out = {}
    for path in sorted((ROOT / "internal").rglob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        text = path.read_text(encoding="utf-8")
        funcs = [(m.start(), m.group(1)) for m in
                 re.finditer(r"\bfunc\s+(?:\([^)]*\)\s*)?([A-Za-z_]\w*)\s*\(", text)]
        for m in re.finditer(r"\breturn\s+", text):
            name = next((n for pos, n in reversed(funcs) if pos < m.start()), None)
            if name is None:
                continue
            parts = _split_top_commas(_statement_rhs(text, m.end()))
            if len(parts) < 2 or parts[0].strip() not in ("true", "false"):
                continue
            slots = out.setdefault(name, {})
            for pos, part in enumerate(parts[1:], start=1):
                lm = re.fullmatch(r'"((?:[^"\\]|\\.)*)"', part.strip())
                if not lm:
                    continue
                code = decode_go_escapes(lm.group(1))
                if code and re.fullmatch(r"[a-z][a-z0-9_]+", code):
                    slots.setdefault(pos, set()).add(code)
    _RETURN_CODES = out
    return out


def _call_return_codes(raw, index):
    """多返回值赋值：RHS 是函数调用时取该函数第 index 个返回值的码集合。"""
    m = re.match(r"(?:[A-Za-z_]\w*\.)?([A-Za-z_]\w*)\s*\(", raw or "")
    if not m:
        return None
    slots = go_return_codes().get(m.group(1))
    if not slots:
        return None
    return set(slots.get(index, ()))


def go_ident_code_values(text, ident, pos):
    """列出 pos 所在函数里 ident 能取到的码。

    认字符串字面量、`map[string]string{...}[k]`、`[]string{...}` 这类可静态确定
    的赋值，以及 `ok, code, msg := fix.SetFlag(...)` 这种按返回位置展开的调用；
    其它无法确定的形状返回 None，调用方跳过，避免误报。空串表示「没有码」，忽略。
    """
    start = _func_scope_start(text, pos)
    scope = text[start:pos]
    pattern = re.compile(
        r"(?<![\w.])" + re.escape(ident) + r"\s*(?::=|=|,)")
    values = set()
    found = False
    for m in pattern.finditer(scope):
        found = True
        got = _assign_value(scope, m)
        if got is None:
            return None
        raw, index = got
        resolved = _literal_code_values(raw)
        if resolved is None:
            resolved = _call_return_codes(raw, index)
        if resolved is None:
            return None
        values |= resolved
    return values if found else None


def _balanced_expr(text, i):
    """取一个表达式源码：到同层的逗号或收尾括号为止。"""
    start = i
    depth = 0
    quote = None
    while i < len(text):
        c = text[i]
        if quote:
            if c == "\\":
                i += 2
                continue
            if c == quote:
                quote = None
            i += 1
            continue
        if c in ('"', "`"):
            quote = c
            i += 1
            continue
        if c in "{([":
            depth += 1
        elif c in "})]":
            if depth == 0:
                break
            depth -= 1
        elif c == "," and depth == 0:
            break
        i += 1
    return text[start:i].strip()


def _sibling_value(text, pos, key):
    """从 pos 起在同一个对象字面量内找 "key": value；出了这个字面量返回 None。"""
    i = pos
    depth = 0
    quote = None
    target = '"' + key + '"'
    while i < len(text):
        c = text[i]
        if quote:
            if c == "\\":
                i += 2
                continue
            if c == quote:
                quote = None
            i += 1
            continue
        if c in ('"', "`"):
            if c == '"' and text.startswith(target, i):
                j = i + len(target)
                while j < len(text) and text[j] in " \t":
                    j += 1
                if j < len(text) and text[j] == ":":
                    return _balanced_expr(text, j + 1)
            quote = c
            i += 1
            continue
        if c in "{([":
            depth += 1
        elif c in "})]":
            if depth == 0:
                return None
            depth -= 1
        i += 1
    return None


def go_kv_code_params(text):
    """产出 (偏移, 键名, code, params 表达式)：同一对象里的 xxx_code 与 xxx_params。

    code 写成局部变量（`msgCode` / `verdictCode` 这类）时按所在函数的字面量赋值
    展开；解析不到字面量就跳过，不误报。
    """
    for m in KV_CODE_RE.finditer(text):
        name, lit, ident = m.group(1), m.group(2), m.group(3)
        codes = [lit] if lit else sorted(go_ident_code_values(text, ident, m.start()) or ())
        if not codes:
            continue
        expr = _sibling_value(text, m.end(), name + "_params")
        for code in codes:
            yield m.start(), name, code, expr


def go_template_param_missing():
    """模板占位符必须由调用方参数或前端派生值提供。

    过去只校验「code 有模板」，模板里写 {path} 而后端改成别的参数名时，
    英文界面会原样显示 {path}。这里对参数是字面量（或能解析到同文件赋值）
    的调用点逐条校验；动态构造的参数无法静态判断，跳过不误报。

    关键：不能按 code 把多个调用点的参数并集起来——A 调用点传了 {path}、
    B 调用点没传也会过。每个调用点单独一条，报错带 文件:行，直接定位漏传处。

    除 WriteErrC / NewAppError / NewDetailError / SetStageC / LogP 这些调用外，
    也校验 message_code / reason_code / title_code / verdict_code 与同对象
    xxx_params 的键对：动态消息走的都是这四种形状。
    """
    texts = en_dict_texts()
    sites = []

    def add(key, params_expr, file_text, rel, pos):
        expr = (params_expr or "").strip()
        if expr == "nil":
            return
        keys = go_obj_keys(expr) if expr else set()
        if keys is None and expr and re.fullmatch(r"[A-Za-z_][A-Za-z0-9_]*", expr):
            keys = go_ident_obj_keys(file_text, expr)
        sites.append({
            "key": key,
            "keys": keys or set(),
            "unknown": keys is None,
            "where": f"{rel}:{file_text.count(chr(10), 0, pos) + 1}",
        })

    specs = (
        ((ROOT / "internal" / "httpapi").glob("*.go"), (
            ("WriteErrC", 2, 4, "@api/"),
            ("NewAppError", 0, 2, "@api/"),
            ("NewDetailError", 0, 2, "@detail/"),
        )),
        ((ROOT / "internal" / "jobs").glob("*.go"), (
            ("SetStageC", 2, 3, "@job/"),
            ("LogP", 2, 3, "@joblog/"),
        )),
    )
    for files, calls in specs:
        for path in sorted(files):
            if path.name.endswith("_test.go"):
                continue
            text = path.read_text(encoding="utf-8")
            rel = path.relative_to(ROOT).as_posix()
            for name, code_idx, param_idx, prefix in calls:
                for pos, args in go_call_sites(text, name):
                    if len(args) <= code_idx:
                        continue
                    cm = GO_CODE_ARG_RE.match(args[code_idx])
                    if not cm:
                        continue
                    params_expr = args[param_idx] if len(args) > param_idx else ""
                    add(prefix + cm.group(1), params_expr, text, rel, pos)

    for path in sorted((ROOT / "internal").rglob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        text = path.read_text(encoding="utf-8")
        rel = path.relative_to(ROOT).as_posix()
        for pos, name, code, params_expr in go_kv_code_params(text):
            add(KV_CODE_PREFIX[name] + code, params_expr, text, rel, pos)

    missing = []
    for site in sites:
        if site["unknown"]:
            continue
        tpl = texts.get(site["key"])
        if tpl is None:
            continue
        need = set(TEMPLATE_PLACEHOLDER_RE.findall(tpl)) - TEMPLATE_PARAM_DERIVED - site["keys"]
        if need:
            shown = "、".join("{" + name + "}" for name in sorted(need))
            missing.append(f"{site['where']} 调用 {site['key']} 缺占位符 {shown}")
    return missing


def go_common_response_code_missing():
    """审计动作码与通知测试 result code 也必须有英文模板。

    auditmeta 的 action_code 不在 WriteErrC 里，notify 的 email_code/wecom_code
    也不是错误码，之前的门禁都扫不到；新增漏翻会静默显示英文表里的原码。
    """
    keys = en_dict_keys()
    missing = []
    audit_src = ROOT / "internal" / "auditmeta" / "actions.go"
    if audit_src.exists():
        text = audit_src.read_text(encoding="utf-8")
        codes = set(re.findall(r'(?:Code:\s*|,\s*)"([a-z][a-z0-9_]+)"', text))
        for code in sorted(codes):
            if "@audit/" + code not in keys:
                missing.append(f"internal/auditmeta/actions.go @audit/{code}")
    for path in sorted((ROOT / "internal").rglob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        text = path.read_text(encoding="utf-8")
        for m in re.finditer(r'"(?:email|wecom)_code"\s*:\s*"([a-z][a-z0-9_]+)"', text):
            code = m.group(1)
            if "@api/" + code not in keys:
                line = text.count("\n", 0, m.start()) + 1
                missing.append(f"{path.relative_to(ROOT)}:{line} @api/{code}")
    return missing


def go_bare_error():
    """错误响应必须走 WriteErr/WriteErrC，不能直接 WriteJSON 一个 error 字段。"""
    missing = []
    for path in sorted((ROOT / "internal" / "httpapi").glob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        text = path.read_text(encoding="utf-8")
        for m in re.finditer(r'WriteJSON\([\s\S]{0,160}?core\.Obj\{"error"', text):
            line = text.count("\n", 0, m.start()) + 1
            missing.append(f"{path.name}:{line} 直接 WriteJSON error")
    return missing


def scan_items():
    items = {}
    for path in sorted(SRC.glob("*.js")):
        if path.name in EXEMPT:
            continue
        items[path.name] = bare_js_texts(path.read_text(encoding="utf-8"))
    if INDEX.exists():
        items["index.html"] = html_missing_items(INDEX)
        items["index.html#script"] = html_script_missing_items(INDEX)
    if LOGIN.exists():
        items["login.html"] = html_missing_items(LOGIN)
        items["login.html#script"] = html_script_missing_items(LOGIN)
    return items


def scan():
    return {name: len(values) for name, values in scan_items().items()}


def main():
    dupes = en_dict_duplicate_keys()
    if dupes:
        print("英文表存在重复 key（对象字面量会静默覆盖前一条）：", file=sys.stderr)
        for key, n in dupes:
            print(f"  {key} ×{n}", file=sys.stderr)
        return 1

    if "--freeze-keys" in sys.argv:
        KEY_BASELINE.write_text(
            json.dumps({"keys": sorted(chinese_dict_keys())}, ensure_ascii=False, indent=2) + "\n",
            encoding="utf-8", newline="\n",
        )
        print(f"已写入 {KEY_BASELINE.relative_to(ROOT)}（冻结 {len(chinese_dict_keys())} 个中文 key）")
        return 0

    if "--write-go" in sys.argv:
        items = sorted(go_chinese_error_items())
        GO_BASELINE.write_text(
            json.dumps({"items": items}, ensure_ascii=False, indent=2) + "\n",
            encoding="utf-8", newline="\n",
        )
        print(f"已写入 {GO_BASELINE.relative_to(ROOT)}（冻结 {len(items)} 条中文错误文本）")
        return 0

    bad_blocks = unterminated_data_blocks(sorted(SRC.glob("*.js")))
    if bad_blocks:
        print("i18n-data 区块未成对收尾（会把文件后半段全部放行）：", file=sys.stderr)
        for item in bad_blocks:
            print("  " + item, file=sys.stderr)
        return 1

    items = scan_items()
    counts = {name: len(values) for name, values in items.items()}
    if "--write" in sys.argv:
        data = {name: {"count": len(values), "items": values}
                for name, values in sorted(items.items())}
        BASELINE.write_text(
            json.dumps(data, ensure_ascii=False, indent=2) + "\n",
            encoding="utf-8", newline="\n",
        )
        print(f"已写入 {BASELINE.relative_to(ROOT)}")
        return 0

    if not BASELINE.exists():
        print(f"缺少基线文件 {BASELINE.relative_to(ROOT)}，先运行 --write", file=sys.stderr)
        return 1

    baseline = json.loads(BASELINE.read_text(encoding="utf-8"))
    errors = []
    for name, count in counts.items():
        old = baseline.get(name)
        if old is None:
            if count:
                errors.append(f"{name}: 新文件有 {count} 个裸中文文案")
            continue
        if isinstance(old, int):
            old_count = old
            old_items = None
        else:
            old_count = int(old.get("count", len(old.get("items", []))))
            old_items = set(old.get("items", []))
        if count > old_count:
            errors.append(f"{name}: 裸中文文案从 {old_count} 增加到 {count}")
        if old_items is not None:
            added = sorted(set(items.get(name, [])) - old_items)
            if added:
                sample = "、".join(added[:3])
                errors.append(f"{name}: 出现基线外的新裸文案：{sample}")

    if errors:
        print("前端文案门禁未通过：", file=sys.stderr)
        for e in errors:
            print("  " + e, file=sys.stderr)
        print("\n新文案请写成 tr(\"中文\") 或 tr(\"中文 {变量}\", {变量: ...})，"
              "并同步补 00-i18n.js 的英文表。", file=sys.stderr)
        return 1

    missing = tr_missing()
    if missing:
        print("以下 tr() 文案缺少英文条目：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        return 1

    missing = new_chinese_keys()
    if missing:
        print("以下文案用中文原文做了新 key（已冻结，新文案请改用 trId）：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        print("\n写法：trId(\"ui.main.xxx\", \"中文默认值\", {变量: ...})，"
              "并在 00-i18n.js 的英文表补同名 id 条目。", file=sys.stderr)
        return 1

    bad = trid_problems()
    if bad:
        print("以下 trId 用法不合规：", file=sys.stderr)
        for item in bad[:20]:
            print("  " + item, file=sys.stderr)
        if len(bad) > 20:
            print(f"  ……共 {len(bad)} 条", file=sys.stderr)
        return 1

    missing = go_chinese_error_new()
    if missing:
        print("以下新增错误文本用中文直接构造（可能经 AppError / 任务详情透到界面）：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        print("\n界面文案改用错误码（@api/<code> + params）；确属内部诊断的，"
              "在 tools/i18n_go_baseline.json 用 --write-go 收编前先确认不会展示给用户。",
              file=sys.stderr)
        return 1

    missing = go_err_missing()
    if missing:
        print("以下后端 WriteErr 中文没有英文条目：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        return 1

    missing = go_code_missing()
    if missing:
        print("以下 WriteErrC 错误码缺少 @api/<code> 英文模板：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        return 1

    missing = go_apperr_code_missing()
    if missing:
        print("以下领域错误码缺少 @api/<code> 英文模板：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        return 1

    missing = go_detail_code_missing()
    if missing:
        print("以下明细错误码缺少 @detail/<code> 英文模板：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        return 1

    missing = go_tx_derived_detail_code_missing()
    if missing:
        print("以下事务派生的明细码缺少 @detail/<code> 英文模板：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        return 1

    missing = go_job_missing()
    if missing:
        print("以下任务标题/阶段/固定消息缺少英文条目：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        return 1

    missing = go_job_code_missing()
    if missing:
        print("以下任务消息 code 缺少 @job/<code> 英文模板：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        return 1

    missing = go_job_log_missing()
    if missing:
        print("以下任务日志 code 缺少 @joblog/<code> 英文模板：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        return 1

    missing = go_autoscrape_code_missing()
    if missing:
        print("以下自动刮削状态摘要 code 缺少 @autoscrape/<code> 英文模板：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        return 1

    missing = go_scan_code_missing()
    if missing:
        print("以下扫描进度 code 缺少 @job/<code> 英文模板：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        return 1

    missing = go_message_code_missing()
    if missing:
        print("以下接口消息 code 缺少 @api/<code> 英文模板：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        return 1

    missing = go_reason_code_missing()
    if missing:
        print("以下失败/跳过行文案缺少 reason_code 或对应 @api 模板：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        return 1

    missing = go_template_param_missing()
    if missing:
        print("以下英文模板的占位符在调用方参数里找不到：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        return 1

    missing = go_job_raw_failure()
    if missing:
        print("以下任务失败/错误日志绕过了稳定 code：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        return 1

    missing = go_item_code_missing()
    if missing:
        print("以下逐项错误 code 缺少 @api/<code> 英文模板：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        return 1

    missing = go_bare_error()
    if missing:
        print("以下错误响应绕过了统一写入函数：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        return 1

    missing = go_common_response_code_missing()
    if missing:
        print("以下审计/通知稳定码缺少英文模板：", file=sys.stderr)
        for item in missing[:20]:
            print("  " + item, file=sys.stderr)
        if len(missing) > 20:
            print(f"  ……共 {len(missing)} 条", file=sys.stderr)
        return 1

    total = sum(counts.values())
    print(f"前端文案门禁通过：{total} 个待迁移裸文案（基线未上升）")
    return 0


if __name__ == "__main__":
    sys.exit(main())

