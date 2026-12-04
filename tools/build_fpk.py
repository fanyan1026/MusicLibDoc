#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""把 Go 版乐库医生打成 fnOS 可安装的 .fpk

用法：
    python3 tools/build_fpk.py                     # 默认 amd64，要求 build/MusicLibDoc 已存在
    python3 tools/build_fpk.py --arch arm64 --build # 交叉编译 arm64 并打包
    python3 tools/build_fpk.py --arch all --build   # 同时生成 amd64 + arm64

产物：
    dist/MusicLibDoc-<version>-amd64.fpk      x86_64（amd64，manifest platform=x86）
    dist/MusicLibDoc-<version>-arm64.fpk      ARM64（manifest platform=arm）

目录约定：
    build/MusicLibDoc            amd64 交叉编译产物（GOOS=linux GOARCH=amd64 CGO_ENABLED=0）
    build/MusicLibDoc-arm64      arm64 交叉编译产物（GOOS=linux GOARCH=arm64 CGO_ENABLED=0）
    cmd/musiclibdoc/             程序入口与后端源码
    cmd/musiclibdoc/web/         前端源码（编译时通过 go:embed 嵌入二进制，不重复打包）
    cmd/musiclibdoc/ui/          icon-64.png、icon-256.png
    fpk/manifest                 应用清单（版本号在这里改）
    fpk/{cmd,config,wizard}      启停脚本、权限、向导
    fpk/ICON.PNG,ICON_256.PNG    商店/详情图标
"""
import argparse
import gzip
import hashlib
import io
import os
import re
import shutil
import struct
import subprocess
import sys
import tarfile

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
OVERLAY = os.path.join(ROOT, "fpk")
BUILD_DIR = os.path.join(ROOT, "build")
UI_DIR = os.path.join(ROOT, "cmd", "musiclibdoc", "ui")

# arch -> (GOARCH, fnOS manifest platform, 包名后缀, 二进制名, ELF e_machine)
ARCHES = {
    "amd64": ("amd64", "x86", "-amd64", "MusicLibDoc", 0x3E),
    "arm64": ("arm64", "arm", "-arm64", "MusicLibDoc-arm64", 0xB7),
}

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


def read_go_version():
    path = os.path.join(ROOT, "internal", "core", "helpers.go")
    text = open(path, encoding="utf-8").read()
    m = re.search(r'const\s+Version\s*=\s*"([^"]+)"', text)
    if not m:
        raise SystemExit("internal/core/helpers.go 找不到 const Version")
    return m.group(1)


def check_versions(version):
    go_ver = read_go_version()
    if go_ver != version:
        raise SystemExit(
            "版本不一致：fpk/manifest=%s，internal/core/helpers.go=%s；"
            "请同时修改两处后再打包" % (version, go_ver)
        )


def add_bytes(tar, name, data, mode=0o644):
    info = tarfile.TarInfo(name)
    info.size = len(data)
    info.mode = mode
    info.mtime = 0
    info.uid = 0
    info.gid = 0
    info.uname = ""
    info.gname = ""
    tar.addfile(info, io.BytesIO(data))


def check_elf_machine(path, expected, arch):
    """确认待打包二进制确实是目标架构，避免把 x86 二进制塞进 arm64 包。"""
    with open(path, "rb") as f:
        head = f.read(20)
    if len(head) < 20 or head[:4] != b"\x7fELF":
        raise SystemExit("%s 不是 Linux ELF 二进制，无法确认 %s 架构" % (path, arch))
    if head[4] != 2:
        raise SystemExit("%s 不是 64 位 ELF，无法确认 %s 架构" % (path, arch))
    if head[5] not in (1, 2):
        raise SystemExit("%s 的 ELF 字节序无效，无法确认 %s 架构" % (path, arch))
    endian = "<" if head[5] == 1 else ">"
    machine = struct.unpack(endian + "H", head[18:20])[0]
    if machine != expected:
        raise SystemExit("%s 的 ELF 架构为 0x%X，期望 0x%X（%s）" % (path, machine, expected, arch))


def binary_for_arch(arch):
    return os.path.join(BUILD_DIR, ARCHES[arch][3])


def find_go(explicit=None):
    candidates = [explicit, os.environ.get("GO"), shutil.which("go")]
    goroot = os.environ.get("GOROOT")
    if goroot:
        candidates.append(os.path.join(goroot, "bin", "go"))
    if os.name == "nt":
        candidates.extend([
            r"C:\Program Files\go\bin\go.exe",
            r"C:\Program Files\Go\bin\go.exe",
        ])
    else:
        candidates.append("/usr/local/go/bin/go")
    for c in candidates:
        if c and os.path.isfile(c):
            return c
    raise SystemExit("找不到 go 可执行文件，请用 --go 指定，或把 Go 的 bin 目录加入 PATH")


def build_binary(arch, binary, go):
    goarch = ARCHES[arch][0]
    os.makedirs(BUILD_DIR, exist_ok=True)
    env = os.environ.copy()
    env.update({"GOOS": "linux", "GOARCH": goarch, "CGO_ENABLED": "0"})
    cmd = [
        go, "build", "-trimpath", "-ldflags", "-s -w",
        "-o", binary, "./cmd/musiclibdoc",
    ]
    print("building %s: GOOS=linux GOARCH=%s" % (arch, goarch))
    subprocess.run(cmd, cwd=ROOT, env=env, check=True)


def build_app_tgz(binary, arch):
    if not os.path.isfile(binary):
        raise SystemExit(
            "缺少 %s，请先交叉编译：GOOS=linux GOARCH=%s CGO_ENABLED=0 "
            "go build -trimpath -ldflags '-s -w' -o %s ./cmd/musiclibdoc"
            % (binary, ARCHES[arch][0], binary)
        )
    check_elf_machine(binary, ARCHES[arch][4], arch)
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w") as t:
        with open(binary, "rb") as f:
            add_bytes(t, "server/MusicLibDoc", f.read(), mode=0o755)
        add_bytes(t, "ui/config", UI_CONFIG.encode("utf-8"))
        for icon, arc in (("icon-64.png", "ui/images/icon-64.png"),
                          ("icon-256.png", "ui/images/icon-256.png")):
            fp = os.path.join(UI_DIR, icon)
            with open(fp, "rb") as fh:
                add_bytes(t, arc, fh.read())
    gz = io.BytesIO()
    with gzip.GzipFile(filename="app.tgz", mode="wb", mtime=0, fileobj=gz) as f:
        f.write(buf.getvalue())
    return gz.getvalue()


def build_package(arch, binary, version, manifest_source):
    _, platform, suffix, _, _ = ARCHES[arch]
    app_bytes = build_app_tgz(binary, arch)
    app_md5 = hashlib.md5(app_bytes).hexdigest()

    if not re.search(r"(?m)^checksum\s*=", manifest_source):
        raise SystemExit("manifest 里找不到 checksum 字段")
    manifest_text = re.sub(
        r"(?m)^checksum\s*=.*$", "checksum              = " + app_md5, manifest_source
    )
    if not re.search(r"(?m)^platform\s*=", manifest_text):
        raise SystemExit("manifest 里找不到 platform 字段")
    manifest_text = re.sub(
        r"(?m)^platform\s*=.*$", "platform              = " + platform, manifest_text
    )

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
            if name == "manifest":
                data = manifest_text.encode("utf-8")
            else:
                fp = os.path.join(OVERLAY, name)
                with open(fp, "rb") as fh:
                    data = fh.read()
            info = tarfile.TarInfo(name)
            info.size = len(data)
            info.mode = 0o755 if name.startswith("cmd/") else 0o644
            info.mtime = 0
            info.uid = 0
            info.gid = 0
            info.uname = ""
            info.gname = ""
            t.addfile(info, io.BytesIO(data))
    raw = outer.getvalue()

    out_dir = os.path.join(ROOT, "dist")
    os.makedirs(out_dir, exist_ok=True)
    out = os.path.join(out_dir, "MusicLibDoc-%s%s.fpk" % (version, suffix))
    with open(out, "wb") as fh:
        with gzip.GzipFile(filename=os.path.basename(out), mode="wb", mtime=0, fileobj=fh) as gz:
            gz.write(raw)

    data = open(out, "rb").read()
    print("fpk     %s" % out)
    print("arch    %s / platform=%s" % (arch, platform))
    print("size    %d" % len(data))
    print("md5     %s" % hashlib.md5(data).hexdigest().upper())
    print("sha256  %s" % hashlib.sha256(data).hexdigest())
    print("app.tgz %d bytes / %d files" % (
        len(app_bytes), len(tarfile.open(fileobj=io.BytesIO(app_bytes)).getnames())
    ))
    print("manifest checksum (app.tgz md5) %s" % app_md5)
    print()


def main():
    parser = argparse.ArgumentParser(description="打包 fnOS FPK（amd64 / arm64）")
    parser.add_argument("--arch", choices=["amd64", "arm64", "all"], default="amd64",
                        help="目标架构，默认 amd64")
    parser.add_argument("--build", action="store_true",
                        help="先调用 go build 交叉编译目标二进制")
    parser.add_argument("--binary", help="自定义二进制路径（仅 --arch amd64/arm64 时可用）")
    parser.add_argument("--go", help="go 可执行文件路径；默认从 PATH/GOROOT/常见安装目录查找")
    args = parser.parse_args()

    if args.binary and args.arch == "all":
        parser.error("--binary 不能和 --arch all 一起使用")

    go = find_go(args.go) if args.build else None
    version = read_version()
    check_versions(version)
    manifest_source = open(os.path.join(OVERLAY, "manifest"), encoding="utf-8").read()
    targets = ["amd64", "arm64"] if args.arch == "all" else [args.arch]
    for arch in targets:
        binary = args.binary or binary_for_arch(arch)
        if args.build:
            build_binary(arch, binary, go)
        build_package(arch, binary, version, manifest_source)


if __name__ == "__main__":
    sys.exit(main())
