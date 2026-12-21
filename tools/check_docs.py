#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""CI 文档一致性检查：go.mod 的 Go 版本、曲库文件名、会话时限与模块清单必须和代码一致。

不追求覆盖所有文档措辞，只锁住最容易让部署/排障走弯路的几处：
- go.mod 升级后 README / DEVELOPMENT / CONTRIBUTING 仍写旧的 Go 下限；
- 曲库默认已经是 tracks.sqlite，安装文档还让人备份 tracks.json；
- 会话实际是 7 天空闲 + 30 天绝对上限，架构文档还写 24 小时；
- internal 下每个包都要有标准 `// Package xxx` 包注释，并出现在 ARCHITECTURE 分层表里。
"""
import re
import sys
from pathlib import Path

# Windows 的 CI 控制台默认 cp1252，中文提示会直接 UnicodeEncodeError。
for _stream in (sys.stdout, sys.stderr):
    try:
        _stream.reconfigure(encoding="utf-8")
    except (AttributeError, ValueError):
        pass

ROOT = Path(__file__).resolve().parent.parent
errors = []


def read(rel):
    p = ROOT / rel
    if not p.is_file():
        errors.append(f"缺少文件：{rel}")
        return ""
    return p.read_text(encoding="utf-8")


def need(rel, text, marker):
    if marker not in text:
        errors.append(f"{rel} 缺少一致性标记：{marker}")


def forbid(rel, text, marker):
    if marker in text:
        errors.append(f"{rel} 仍包含过时说法：{marker}")


gomod = read("go.mod")
m = re.search(r"(?m)^go\s+(\d+\.\d+\.\d+)\s*$", gomod)
if not m:
    print("go.mod 中找不到 go <version> 指令", file=sys.stderr)
    sys.exit(1)
version = m.group(1)

readme = read("README.md")
need("README.md", readme, f"Go-{version}+")
need("README.md", readme, f"要求 Go {version}+")

dev = read("docs/DEVELOPMENT.md")
need("docs/DEVELOPMENT.md", dev, f"- Go {version}+")

contrib = read("CONTRIBUTING.md")
need("CONTRIBUTING.md", contrib, f"- Go {version}+")

arch = read("docs/ARCHITECTURE.md")
need("docs/ARCHITECTURE.md", arch, "tracks.sqlite")
need("docs/ARCHITECTURE.md", arch, "7 天无操作失效，最长 30 天")

install = read("docs/INSTALL.md")
need("docs/INSTALL.md", install, "tracks.sqlite")

conf = read("docs/CONFIGURATION.md")
need("docs/CONFIGURATION.md", conf, "tracks.sqlite")

for rel, text in [
    ("README.md", readme),
    ("docs/DEVELOPMENT.md", dev),
    ("docs/ARCHITECTURE.md", arch),
    ("docs/INSTALL.md", install),
    ("CONTRIBUTING.md", contrib),
    ("docs/CONFIGURATION.md", conf),
]:
    forbid(rel, text, "Go 1.22")
    forbid(rel, text, "24 小时空闲失效")
    forbid(rel, text, "tracks.json        曲库索引")

internal = ROOT / "internal"
if internal.is_dir():
    for pkg_dir in sorted(p for p in internal.iterdir() if p.is_dir()):
        pkg = pkg_dir.name
        if f"`internal/{pkg}`" not in arch:
            errors.append(f"docs/ARCHITECTURE.md 分层表缺少包：internal/{pkg}")
        has_doc = False
        for go_file in pkg_dir.glob("*.go"):
            if go_file.name.endswith("_test.go"):
                continue
            text = go_file.read_text(encoding="utf-8", errors="ignore")
            if re.search(rf"(?m)^// Package {re.escape(pkg)}\b", text):
                has_doc = True
                break
        if not has_doc:
            errors.append(f"internal/{pkg} 缺少标准包注释：// Package {pkg} ...")

if errors:
    for e in errors:
        print("FAIL:", e, file=sys.stderr)
    sys.exit(1)

print(f"文档一致性检查通过：Go {version}、tracks.sqlite、会话 7 天/30 天、包注释与分层表一致")
