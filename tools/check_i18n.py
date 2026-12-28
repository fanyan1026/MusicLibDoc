#!/usr/bin/env python3
"""前端文案门禁：查词典自身的一致性，以及组件里的中文有没有词典兜底。

只做五件可判定的事，不评判文案好坏：
  1. 英文词典里同一个中文 key 出现两次（后面的静默覆盖前面，改动生效与否看运气）；
  2. 英文 value 里还残留中文（翻了一半的条目，英文界面会中英混排）；
  3. 组件里交给界面/toast 的中文字面量在词典里既没有原文 key，也没有能全量匹配的
     `{var}` 模板（`t()` 的模板匹配是整句锚定的，`${x}` 会被当作数据代入，
     所以「固定中文后缀塞进模板变量」这种写法这里报出来并阻塞）；
     覆盖 `__t/t` 的三元/条件首参、`toast*` 裸模板以及 `setPreview/setDone`；
     确认框 `window.confirm(...)` 的首参同样纳入，避免确认文案绕过词典；
  4. 后端审计动作码（internal/auditmeta/actions.go）与词典里的 `@audit/<code>`
     双向一一对应：缺词条英文界面会露中文，多词条是没人引用的死配置；
  5. 后端错误码（WriteErrC / WriteErrE 的 code 实参）与词典里的 `@api/<code>`
     双向一一对应，判定口径与第 4 项相同。

词典本体在 webapp/src/i18n/legacy.ts；`trId("ui.reason." + code, 中文兜底)`
这类走 id 的文案不按中文 key 存，检查里已经排除。
"""

import re
import sys
from collections import Counter
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
WEB = ROOT / "webapp" / "src"
LEGACY = WEB / "i18n" / "legacy.ts"
ZH = re.compile(r"[\u4e00-\u9fff]")

# 组件里的中文字面量；__t(...) / t(...) 直接传中文字符串的写法都算。
CALL_ZH = re.compile(r"\b(?:__t|t)\(\s*[\"'`]([^\"'`]*[\u4e00-\u9fff][^\"'`]*)[\"'`]")

# 其它会把中文直接交给界面/toast 的调用：首参可能是模板字符串或三元/条件表达式，
# 需要把首参里所有中文字符串字面量都回查词典（CALL_ZH 看不到这类写法）。
UI_CALL = re.compile(
    r"(?<![\w$])(?:__t|t|tr|toastOk|toastErr|toastWarn|toastInfo|setPreview|setDone|window\.confirm)\s*\("
)
STRING_LITERAL = re.compile(
    r'''"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|`(?:\\.|[^`\\])*`''', re.S
)

# 后端操作审计的稳定动作码；前端按 "@audit/<code>" 查英文文案。
AUDIT_GO = ROOT / "internal" / "auditmeta" / "actions.go"
GO_ACTION = re.compile(r'\{"[^"]*",\s*"([a-z][a-z0-9_]*)"\}')
DICT_AUDIT = re.compile(r'"@audit/([a-z0-9_]+)"\s*:')

# 后端错误码；前端按 "@api/<code>" 查英文文案。WriteErrC(w, status, code, …) 的 code
# 是第 3 个实参，WriteErrE(w, status, err, fallbackCode) 是第 4 个。
DICT_API = re.compile(r'"@api/([a-z0-9_]+)"\s*:')
ERRC_CALL = re.compile(r"\b(WriteErrC|WriteErrE)\(")
ERRC_CODE_ARG = {"WriteErrC": 2, "WriteErrE": 3}
GO_LITERAL = re.compile(r'"([a-z][a-z0-9_]*)"')

# 英文值里允许出现中文的固定条目：英文界面也必须原样展示这些内容，
# 不是漏翻。新增白名单要写清理由，不要用模糊规则放行整类文案。
ZH_INTENTIONAL_KEYS = {
    # 模板占位符就是用户模板实际使用的中文词，翻译后反而无法与模板对应。
    "自定义模板：改下方输入框，用 / 分层，支持 {分类} {专辑艺人} {艺人} {年} {专辑} {碟盘} {曲号:02} {歌名}。",
    # 标签/模板输入框的示例值，保持用户真实可输入的中文示例。
    "专辑名，如 光辉岁月-二十周年精选",
    "歌名，如 海阔天空",
    # 模板预设的示例路径，展示的是中文曲库目录形状。
    "华语/周杰伦/2005 - 十一月的萧邦/01 - 夜曲.flac。当前默认，贴合「年份在前」的库。",
    "华语/周杰伦/十一月的萧邦 (2005)/01 - 夜曲.flac。MoviePilot 默认形状，从 MP 搬来的库多是这种。缺年份时括号整段消失，不会留下「专辑 ()」。",
    "华语/周杰伦/十一月的萧邦/01 - 夜曲.flac。年份不参与目录，完全靠标签和刮削管理。",
    "周杰伦/2005 - 十一月的萧邦/01 - 夜曲.flac。库根下直接按艺人分，没有华语/欧美这种分类层。",
    "周杰伦/十一月的萧邦/01. 夜曲.flac。最扁平：不带年份、不带分类、曲号后用点。",
    "周杰伦/2005/十一月的萧邦/01 - 夜曲.flac。年份单独一层，常见于 foobar / iTunes 早期的整理结果。",
    # 歌手别名归并示例必须展示真实的中文/英文写法。
    "繁简体会自动合并；「黑豹 / 黑豹乐队」「S.H.E. / S.H.E」这类只差标点、乐队后缀的写法也会自动归并。中英文名、艺名这种字面完全无关的写法没有可靠的自动识别方式，在这里手工合并最稳。保存后重新扫描音乐库生效。",
    # 地区分类规则示例：文件夹名「中文」是用户示例配置值。
    "：库里的文件夹叫「中文」，就在华语那行填「中文」，以后 CN / TW 的歌手都会落进",
    # 排障命令中的真实音乐目录名保持原样，复制即可在用户环境使用。
    "sudo chmod -R o+rX /vol2/1000/影视库2/音乐",
    # 语言名称按惯例用该语言自称（语言切换菜单展示）。
    "简体中文",
    # 模板占位符 {分类} 与模板实际词保持一致，不能改写成英文。
    "若它其实是分类，把最外层换成 {分类}",
}


def dict_keys(text):
    """中文 key 列表（按出现顺序）。只看 key 一侧：value 里可能有转义引号，
    连着 value 一起匹配会把正常条目漏掉。"""
    return re.findall(r'^\s*"([^"\n]*[\u4e00-\u9fff][^"\n]*)"\s*:', text, re.M)


def dict_values(text):
    """(中文 key, 英文 value) 里能可靠取到的那部分，仅用于「英文值残留中文」告警。"""
    return re.findall(r'^\s*"([^"\n]*[\u4e00-\u9fff][^"\n]*)"\s*:\s*"([^"\n]*)"\s*,?\s*$', text, re.M)


def norm(s):
    """把 ${x} 与 {x} 都归一成同一个占位符，空白忽略：模板与实参才能互相比对。"""
    s = re.sub(r"\$\{[^}]*\}", "\x01", s)
    s = re.sub(r"\{[A-Za-z_][\w]*\}", "\x01", s)
    return re.sub(r"\s+", "", s)


def split_args(src, start):
    """从 start（左括号之后）开始按顶层逗号切实参：跳过字符串、注释与嵌套括号。

    WriteErrC 的 msg 里带逗号、带 err.Error() 拼接是常态，正则直接切会错位。
    """
    args, buf, depth, i, quote = [], [], 0, start, ""
    while i < len(src):
        ch = src[i]
        if quote:
            buf.append(ch)
            if ch == "\\":
                buf.append(src[i + 1 : i + 2])
                i += 2
                continue
            if ch == quote:
                quote = ""
        elif ch in "\"'`":
            quote = ch
            buf.append(ch)
        elif ch in "([{":
            depth += 1
            buf.append(ch)
        elif ch in ")]}":
            if depth == 0:
                args.append("".join(buf))
                return args
            depth -= 1
            buf.append(ch)
        elif ch == "," and depth == 0:
            args.append("".join(buf))
            buf = []
        else:
            buf.append(ch)
        i += 1
    return args


def ui_call_zh_literals(src):
    """返回界面调用首参里的 (行号, 中文字面量原文)。

    覆盖 toast*/setPreview/setDone 的裸模板，以及 __t/t 的三元、&& 等非纯字面量
    首参；测试文件由调用方跳过，避免夹具里的任意中文被当成 UI 文案。
    """
    for m in UI_CALL.finditer(src):
        line_start = src.rfind("\n", 0, m.start()) + 1
        if src[line_start:m.start()].lstrip().startswith("//"):
            continue
        args = split_args(src, m.end())
        if not args:
            continue
        for sm in STRING_LITERAL.finditer(args[0]):
            content = sm.group(0)[1:-1]
            if ZH.search(content):
                yield src.count("\n", 0, m.start()) + 1, content


def go_sources():
    for root in (ROOT / "internal", ROOT / "cmd"):
        for path in sorted(root.rglob("*.go")):
            if not path.name.endswith("_test.go"):
                yield path


def api_codes_used():
    """后端实际会发给前端的错误码（只认字面量实参；动态拼的码这里不登记）。"""
    codes = set()
    for path in go_sources():
        src = path.read_text(encoding="utf-8", errors="ignore")
        for m in ERRC_CALL.finditer(src):
            idx = ERRC_CODE_ARG.get(m.group(1))
            args = split_args(src, m.end())
            if idx is None or len(args) <= idx:
                continue
            lit = re.fullmatch(r'\s*"([a-z][a-z0-9_]*)"\s*', args[idx])
            if lit:
                codes.add(lit.group(1))
    return codes


def referenced_literals():
    """Go 与前端源码（不含词典）里出现过的字符串字面量，用来判死词条。"""
    seen = set()
    for path in go_sources():
        seen.update(GO_LITERAL.findall(path.read_text(encoding="utf-8", errors="ignore")))
    for path in sorted(WEB.rglob("*.ts*")):
        if path.is_file() and "i18n" not in path.parts:
            seen.update(GO_LITERAL.findall(path.read_text(encoding="utf-8", errors="ignore")))
    return seen


def main():
    if not LEGACY.exists():
        print("找不到词典：%s" % LEGACY)
        return 1
    text = LEGACY.read_text(encoding="utf-8")
    keys_all = dict_keys(text)
    pairs = dict_values(text)
    problems = []

    # 1. 重复 key
    dup = [k for k, n in Counter(keys_all).items() if n > 1]
    for k in dup:
        problems.append("词典 key 重复：%s" % k)

    # 2. 英文值里残留中文：示例路径、模板占位符/示例曲名、Native 语言名、
    #    shell 路径命令属于有意保留，只对此外的条目告警。
    half = [k for k, v in pairs if ZH.search(v) and k not in ZH_INTENTIONAL_KEYS]

    # 4. 审计动作码与 @audit/<code> 词条一一对应（阻塞）：漏词条英文界面露中文，
    #    多词条是改了动作码没删旧词条的死配置。
    audit_keys = set(DICT_AUDIT.findall(text))
    if not AUDIT_GO.exists():
        problems.append("找不到后端审计动作表：%s" % AUDIT_GO)
    else:
        go_codes = set(GO_ACTION.findall(AUDIT_GO.read_text(encoding="utf-8")))
        for c in sorted(go_codes - audit_keys):
            problems.append("审计动作码 %s 没有英文词条：加上 \"@audit/%s\"" % (c, c))
        for c in sorted(audit_keys - go_codes):
            problems.append("词典里的 @audit/%s 在 internal/auditmeta 里已经没有对应动作码（死词条）" % c)

    # 5. 后端错误码与 @api/<code> 词条一一对应（阻塞），口径同第 4 项。
    api_keys = set(DICT_API.findall(text))
    api_codes = api_codes_used()
    referenced = referenced_literals()
    for c in sorted(api_codes - api_keys):
        problems.append("后端错误码 %s 没有英文词条：加上 \"@api/%s\"" % (c, c))
    for c in sorted(api_keys - referenced):
        problems.append("词典里的 @api/%s 在 Go 与前端里都没有引用（死词条）" % c)

    # 3. 组件里的中文有没有词典兜底（缺失阻塞）
    keys = set(keys_all)
    keys_norm = {norm(k) for k in keys}
    miss = []
    seen_miss = set()

    def add_miss(path, no, raw):
        rel = str(path.relative_to(ROOT))
        key = (rel, raw)
        if key in seen_miss:
            return
        seen_miss.add(key)
        miss.append("%s:%d: %s" % (rel, no, raw[:60]))

    for path in sorted(WEB.rglob("*.ts*")):
        if path.is_file() and "i18n" not in path.parts:
            src = path.read_text(encoding="utf-8", errors="ignore")
            for no, line in enumerate(src.splitlines(), 1):
                if line.strip().startswith("//"):
                    continue
                for m in CALL_ZH.finditer(line):
                    raw = m.group(1)
                    if raw in keys or norm(raw) in keys_norm:
                        continue
                    add_miss(path, no, raw)
            if ".test." in path.name:
                continue
            for no, raw in ui_call_zh_literals(src):
                if raw in keys or norm(raw) in keys_norm:
                    continue
                add_miss(path, no, raw)

    if problems or miss:
        print("前端文案门禁失败：")
        for p in problems[:60]:
            print("  " + p)
        if miss:
            print("以下组件中文没有词典兜底（英文界面会露中文）：")
            for m in miss[:40]:
                print("  " + m)
            if len(miss) > 40:
                print("  ……另有 %d 条" % (len(miss) - 40))
    else:
        print("前端文案门禁通过：词典无重复 key，组件中文均有兜底")

    if half:
        print("英文值里仍含中文（示例路径属有意保留，译文没写完是真问题）：")
        for k in half[:20]:
            print("  " + k)

    return 1 if (problems or miss) else 0


if __name__ == "__main__":
    sys.exit(main())
