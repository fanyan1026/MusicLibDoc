"""平台名硬编码门禁：新增平台不能靠「到处找 switch 改」，也不能靠「到处补字符串」。

规则（三条）：

1. Go 侧：`internal/provider/provider_*.go` 之外的非测试文件里，平台名/平台键
   必须保持「不新增」。平台分派要读注册表（provider.Sources / SourceByAny /
   PrimaryAlbumLabel），不能写 `if source == "网易云"` 这类分支，也不能写
   `switch platform { case "qq" }`。
   允许保留的极少数点（事实标签、缺省打分表）登记在基线文件里，只许减不许增。

2. 注册表自检：每个 `var xxxSource = &Source{` 都必须在 `sources` 数组里登记，
   否则新增的平台文件不会被检索/体检用到（注册漏了没人发现）。

3. 前端侧：`cmd/musiclibdoc/web-src/` 与 `web/index.html` 只允许「表单行」
   保留平台名（配置页每个平台的说明文字天然不同）；逻辑里必须走
   `/api/sources` 的 list（00c-platforms.esm.js：platLabel / albumPlatformChoices）。
   同样用基线计数，新增即失败。

用法：
    python tools/check_platforms.py            # 校验
    python tools/check_platforms.py --update   # 重新生成基线（审过 diff 再提交）
"""

import json
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
BASELINE = ROOT / "tools" / "platforms_baseline.json"

# 平台名（展示名）与平台键。新增平台时把新名字补进这里——这是门禁的定义本身，
# 只在这里维护一份，比散落在业务代码里安全。
NAMES = ["网易云", "QQ音乐", "酷我音乐", "LRCLIB"]
KEYS = ["netease", "qq", "kuwo", "lrclib"]

GO_SCAN_ROOTS = [ROOT / "internal", ROOT / "cmd"]
PROVIDER_DIR = ROOT / "internal" / "provider"
WEB_SCAN = [ROOT / "cmd" / "musiclibdoc" / "web-src", ROOT / "cmd" / "musiclibdoc" / "web" / "index.html"]


def hit_count(text):
    """统计命中的平台字面量个数。"""
    n = 0
    for name in NAMES:
        n += text.count('"%s"' % name)
    for key in KEYS:
        n += text.count('"%s"' % key)
    return n


def go_files():
    for base in GO_SCAN_ROOTS:
        for p in base.rglob("*.go"):
            if p.name.endswith("_test.go"):
                continue
            if PROVIDER_DIR in p.parents:
                continue
            yield p


def web_files():
    out = []
    for base in WEB_SCAN:
        if base.is_file():
            out.append(base)
            continue
        for p in base.rglob("*"):
            if p.is_file() and p.suffix in {".js", ".mjs", ".html"}:
                out.append(p)
    return out


def collect():
    counts = {}
    for p in list(go_files()) + web_files():
        rel = p.relative_to(ROOT).as_posix()
        n = hit_count(p.read_text(encoding="utf-8", errors="replace"))
        if n:
            counts[rel] = n
    return counts


def check_registry():
    """provider 包里每个 xxxSource 都要出现在 sources 数组里。"""
    src_file = PROVIDER_DIR / "source.go"
    text = src_file.read_text(encoding="utf-8")
    m = re.search(r"var sources = \[\]\*Source\{([^}]*)\}", text)
    if not m:
        return ["source.go 里找不到 `var sources = []*Source{...}`，注册表被改了结构"]
    listed = [s.strip() for s in m.group(1).split(",") if s.strip()]
    problems = []
    for p in PROVIDER_DIR.glob("provider_*.go"):
        for var in re.findall(r"var (\w+Source) = &Source\{", p.read_text(encoding="utf-8")):
            if var not in listed:
                problems.append("%s 里的 %s 没有登记进 sources 数组（新平台会被静默跳过）"
                                % (p.name, var))
    for var in listed:
        if not any(var in p.read_text(encoding="utf-8")
                   for p in PROVIDER_DIR.glob("*.go")):
            problems.append("sources 里登记了 %s，但没有任何文件定义它" % var)
    return problems


def main():
    update = "--update" in sys.argv
    counts = collect()
    if update:
        BASELINE.write_text(json.dumps(counts, ensure_ascii=False, indent=2, sort_keys=True) + "\n",
                            encoding="utf-8")
        print("基线已更新：%d 个文件带平台字面量 -> %s" % (len(counts), BASELINE.relative_to(ROOT)))
        return 0

    if not BASELINE.exists():
        print("缺少基线文件，请先跑 python tools/check_platforms.py --update 并审 diff")
        return 1
    old = json.loads(BASELINE.read_text(encoding="utf-8"))

    problems = []
    for rel, n in sorted(counts.items()):
        before = old.get(rel, 0)
        if n > before:
            problems.append("%s：平台字面量 %d 处（基线 %d）——平台分派请改走注册表，"
                            "或先确认它只是展示/事实标签再更新基线" % (rel, n, before))
    # 注册表自检与字面量无关，任何情况下都跑
    problems += check_registry()

    if problems:
        print("平台门禁未通过：")
        for p in problems:
            print("  - " + p)
        return 1
    print("平台门禁通过：平台字面量未新增（%d 个文件在基线内），注册表完整" % len(counts))
    return 0


if __name__ == "__main__":
    sys.exit(main())
