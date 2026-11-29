#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""把 Go 版乐库医生打成 fnOS 可安装的 .fpk（x86_64 单架构）

用法：
    python3 tools/build_fpk.py
产物：
    dist/MusicLibDoc-<version>.fpk

目录约定：
    build/MusicLibDoc        交叉编译产物（GOOS=linux GOARCH=amd64 CGO_ENABLED=0）
    web/                     前端静态文件（index.html / app.js / style.css / login.html）
    ui/                      icon-64.png、icon-256.png
    fpk/manifest             应用清单（版本号在这里改）
    fpk/{cmd,config,wizard}  启停脚本、权限、向导
    fpk/ICON.PNG,ICON_256.PNG 商店/详情图标
"""
import gzip
import hashlib
import io
import os
import re
import sys
import tarfile

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
OVERLAY = os.path.join(ROOT, "fpk")
BINARY = os.path.join(ROOT, "build", "MusicLibDoc")

UI_CONFIG = """{
    ".url": {
        "MusicLibDoc.main": {
            "title": "乐库医生",
            "icon": "images/icon-{0}.png",
            "type": "iframe",
            "protocol": "",
            "gatewayPrefix": "/app/MusicLibDoc",
            "gatewaySocket": "app.sock",
            "url": "/app/MusicLibDoc/",
            "allUsers": true
        }
    }
}
"""


def read_version():
    man = open(os.path.join(OVERLAY, "manifest"), encoding="utf-8").read()
    m = re.search(r"^version\s*=\s*([0-9A-Za-z._-]+)", man, re.M)
    if not m:
        raise SystemExit("manifest 里找不到 version")
    return m.group(1)


def add_bytes(tar, name, data, mode=0o644):
    info = tarfile.TarInfo(name)
    info.size = len(data)
    info.mode = mode
    info.uid = 0
    info.gid = 0
    info.uname = ""
    info.gname = ""
    tar.addfile(info, io.BytesIO(data))


def build_app_tgz():
    if not os.path.isfile(BINARY):
        raise SystemExit("缺少 build/MusicLibDoc，请先交叉编译：GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o build/MusicLibDoc .")
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w:gz") as t:
        with open(BINARY, "rb") as f:
            add_bytes(t, "server/MusicLibDoc", f.read(), mode=0o755)
        for sub in ("web",):
            d = os.path.join(ROOT, sub)
            for f in sorted(os.listdir(d)):
                fp = os.path.join(d, f)
                if os.path.isfile(fp):
                    with open(fp, "rb") as fh:
                        add_bytes(t, sub + "/" + f, fh.read())
        add_bytes(t, "ui/config", UI_CONFIG.encode("utf-8"))
        for icon, arc in (("icon-64.png", "ui/images/icon-64.png"),
                          ("icon-256.png", "ui/images/icon-256.png")):
            fp = os.path.join(ROOT, "ui", icon)
            with open(fp, "rb") as fh:
                add_bytes(t, arc, fh.read())
        add_bytes(t, "data/MusicLibDoc.log", b"")
        add_bytes(t, "data/translate_cache.json", b"{}\n")
    return buf.getvalue()


def main():
    ver = read_version()
    app_bytes = build_app_tgz()

    entries = ["manifest", "ICON.PNG", "ICON_256.PNG"]
    for d in ("cmd", "config", "wizard"):
        dpath = os.path.join(OVERLAY, d)
        if not os.path.isdir(dpath):
            continue
        for f in sorted(os.listdir(dpath)):
            # 只打包正式脚本/配置：排除 __pycache__、编辑器临时文件、隐藏文件。
            fp = os.path.join(dpath, f)
            if not os.path.isfile(fp):
                continue
            if f.startswith((".", "__")) or f.endswith((".pyc", ".swp", ".tmp", "~")):
                continue
            entries.append(d + "/" + f)

    outer = io.BytesIO()
    with tarfile.open(fileobj=outer, mode="w") as t:
        add_bytes(t, "app.tgz", app_bytes)
        for name in entries:
            fp = os.path.join(OVERLAY, name)
            with open(fp, "rb") as fh:
                data = fh.read()
            info = tarfile.TarInfo(name)
            info.size = len(data)
            info.mode = 0o755 if name.startswith("cmd/") else 0o644
            info.uid = 0
            info.gid = 0
            info.uname = ""
            info.gname = ""
            t.addfile(info, io.BytesIO(data))
    raw = outer.getvalue()

    out_dir = os.path.join(ROOT, "dist")
    os.makedirs(out_dir, exist_ok=True)
    out = os.path.join(out_dir, "MusicLibDoc-%s.fpk" % ver)
    with open(out, "wb") as fh:
        with gzip.GzipFile(filename=os.path.basename(out), mode="wb", mtime=0, fileobj=fh) as gz:
            gz.write(raw)

    data = open(out, "rb").read()
    print("fpk     %s" % out)
    print("size    %d" % len(data))
    print("md5     %s" % hashlib.md5(data).hexdigest().upper())
    print("sha256  %s" % hashlib.sha256(data).hexdigest())
    print("app.tgz %d bytes / %d files" % (len(app_bytes), len(tarfile.open(fileobj=io.BytesIO(app_bytes)).getnames())))


if __name__ == "__main__":
    sys.exit(main())
