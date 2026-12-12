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
from pathlib import Path

for _stream in (sys.stdout, sys.stderr):
    try:
        _stream.reconfigure(encoding="utf-8")
    except (AttributeError, ValueError):
        pass

ROOT = Path(__file__).resolve().parent.parent
SRC = ROOT / "cmd" / "musiclibdoc" / "web-src"
BASELINE = ROOT / "tools" / "i18n_baseline.json"
EXEMPT = {"00-i18n.js"}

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


def count_file(path):
    text = path.read_text(encoding="utf-8")
    text = TR_RE.sub("", text)
    return len(STR_RE.findall(text))


def scan():
    counts = {}
    for path in sorted(SRC.glob("*.js")):
        if path.name in EXEMPT:
            continue
        counts[path.name] = count_file(path)
    return counts


def main():
    counts = scan()
    if "--write" in sys.argv:
        BASELINE.write_text(
            json.dumps(counts, ensure_ascii=False, indent=2) + "\n",
            encoding="utf-8",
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
        elif count > old:
            errors.append(f"{name}: 裸中文文案从 {old} 增加到 {count}")

    if errors:
        print("前端文案门禁未通过：", file=sys.stderr)
        for e in errors:
            print("  " + e, file=sys.stderr)
        print("\n新文案请写成 tr(\"中文\") 或 tr(\"中文 {变量}\", {变量: ...})，"
              "并同步补 00-i18n.js 的英文表。", file=sys.stderr)
        return 1

    total = sum(counts.values())
    print(f"前端文案门禁通过：{total} 个待迁移裸文案（基线未上升）")
    return 0


if __name__ == "__main__":
    sys.exit(main())
