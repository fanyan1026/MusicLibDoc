#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""把 Go 版乐库医生打成 fnOS 可安装的 .fpk

打包方式默认对齐飞牛官方 fnpack（https://developer.fnnas.com/docs/cli/fnpack/）：
组装 fnpack 所需的源码目录，调用 `fnpack build` 产出包。默认使用本机
fnpack 开发者证书自动签名；调试时可传 `--nosign` 产出未签名包。
找不到 fnpack 时会自动回退到内置的纯 Python 打包（legacy 模式，未签名），
保证没有安装 fnpack 的机器 / CI 仍能打包；也可用 --legacy 强制回退。

用法：
    python3 tools/build_fpk.py                      # 默认 amd64，要求 build/MusicLibDoc 已存在
    python3 tools/build_fpk.py --arch arm64 --build # 交叉编译 arm64 并打包
    python3 tools/build_fpk.py --arch all --build   # 同时生成 amd64 + arm64
    python3 tools/build_fpk.py --legacy             # 强制用旧的纯 Python 打包
    python3 tools/build_fpk.py --nosign             # 产出未签名包（仅调试）
    python3 tools/build_fpk.py --fnpack /path/fnpack  # 显式指定 fnpack 可执行文件

产物：
    dist/MusicLibDoc-<version>-amd64.fpk      x86_64（amd64，manifest platform=x86）
    dist/MusicLibDoc-<version>-arm64.fpk      ARM64（manifest platform=arm）

fnpack 查找顺序：--fnpack > 环境变量 FNPACK > PATH > 用户主目录 fnpack/ 或 ~/.local/bin/

目录约定：
    build/MusicLibDoc            amd64 交叉编译产物（GOOS=linux GOARCH=amd64 CGO_ENABLED=0）
    build/MusicLibDoc-arm64      arm64 交叉编译产物（GOOS=linux GOARCH=arm64 CGO_ENABLED=0）
    cmd/musiclibdoc/             程序入口与后端源码
    cmd/musiclibdoc/web/         前端产物（web/dist）与登录页，编译时通过 go:embed 嵌入二进制，不重复打包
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

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from fpk_permissions import repair_fpk_permissions, verify_fpk_package  # noqa: E402

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
OVERLAY = os.path.join(ROOT, "fpk")
BUILD_DIR = os.path.join(ROOT, "build")
UI_DIR = os.path.join(ROOT, "cmd", "musiclibdoc", "ui")
WEBAPP_DIR = os.path.join(ROOT, "webapp")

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


def overlay_static_files(sub):
    """列出 fpk/<sub>/ 下应打进包里的正式文件（排除隐藏文件与编辑器临时文件）。"""
    sdir = os.path.join(OVERLAY, sub)
    if not os.path.isdir(sdir):
        return []
    names = []
    for name in sorted(os.listdir(sdir)):
        fp = os.path.join(sdir, name)
        if not os.path.isfile(fp):
            continue
        if name.startswith((".", "__")) or name.endswith((".pyc", ".swp", ".tmp", "~")):
            continue
        names.append(name)
    return names


def expected_package_layout():
    """返回 FPK 应包含的外层/内层文件清单，供打包后自检逐项比对。"""
    outer = {"app.tgz", "manifest", "ICON.PNG", "ICON_256.PNG"}
    for sub in ("cmd", "config", "wizard"):
        outer.update(sub + "/" + name for name in overlay_static_files(sub))
    inner = {
        "server/MusicLibDoc",
        "ui/config",
        "ui/images/icon-64.png",
        "ui/images/icon-256.png",
    }
    return sorted(outer), sorted(inner)


def verify_built_package(out, version, platform, fnpack_mode=False):
    outer, inner = expected_package_layout()
    # 旧版 fnpack 会把顶层 config/ 同时打进 app.tgz；允许这两个已知文件出现，
    # 但其余任何多出/缺失条目都按清单不一致处理。
    optional_inner = tuple("config/" + n for n in overlay_static_files("config")) if fnpack_mode else ()
    return verify_fpk_package(
        out,
        expected_outer=outer,
        expected_inner=inner,
        expected_version=version,
        expected_platform=platform,
        optional_inner=optional_inner,
    )


def verify_built_package_or_die(out, version, platform, fnpack_mode=False):
    problems = verify_built_package(out, version, platform, fnpack_mode=fnpack_mode)
    if problems:
        raise SystemExit("FPK 自检失败：\n  - " + "\n  - ".join(problems))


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


def find_fnpack(explicit=None):
    """按 --fnpack > FNPACK 环境变量 > PATH > 用户主目录常见位置查找 fnpack。"""
    home = os.path.expanduser("~")
    candidates = [
        explicit,
        os.environ.get("FNPACK"),
        shutil.which("fnpack"),
        shutil.which("fnpack.exe"),
        os.path.join(home, "fnpack", "fnpack.exe"),
        os.path.join(home, "fnpack", "fnpack"),
        os.path.join(home, ".local", "bin", "fnpack"),
        "/usr/local/bin/fnpack",
    ]
    for c in candidates:
        if c and os.path.isfile(c):
            return c
    return None


def find_npm():
    """查找 npm；Windows 下实际是 npm.cmd，单独调用需经 cmd.exe。"""
    candidates = [os.environ.get("NPM"), shutil.which("npm")]
    if os.name == "nt":
        candidates += [shutil.which("npm.cmd"), shutil.which("npm.exe"),
                       r"C:\Program Files\nodejs\npm.cmd"]
    for c in candidates:
        if c and os.path.isfile(c):
            return c
    raise SystemExit("找不到 npm 可执行文件；请安装 Node.js 或把 npm 加入 PATH，"
                     "或用 --skip-web 明确跳过前端构建")


def run_npm(npm, script):
    cmd = [npm, "run", script]
    if os.name == "nt" and npm.lower().endswith((".cmd", ".bat")):
        cmd = [os.environ.get("COMSPEC", "cmd.exe"), "/c"] + cmd
    subprocess.run(cmd, cwd=WEBAPP_DIR, check=True)


def build_web():
    """--build 打包前先构建前端，避免 dist 混入旧版资源。

    cmd/musiclibdoc/web/dist 由 go:embed 打进二进制，不重新 npm run build
    就会出现后端已是新版本、页面仍是旧版的问题。
    """
    pkg = os.path.join(WEBAPP_DIR, "package.json")
    if not os.path.isfile(pkg):
        raise SystemExit("缺少前端工程 webapp/package.json")
    npm = find_npm()
    if not os.path.isdir(os.path.join(WEBAPP_DIR, "node_modules")):
        print("web     node_modules 缺失，先执行 npm ci")
        if os.name == "nt" and npm.lower().endswith((".cmd", ".bat")):
            cmd = [os.environ.get("COMSPEC", "cmd.exe"), "/c", npm, "ci"]
        else:
            cmd = [npm, "ci"]
        subprocess.run(cmd, cwd=WEBAPP_DIR, check=True)
    print("web     npm run build")
    run_npm(npm, "build")
    glue_web()


def glue_web():
    """打包前确认前端产物存在。

    前端源码在 webapp/src（React + Vite），构建产物落在 cmd/musiclibdoc/web/dist，
    由 go:embed 打进二进制。旧的 web-src/web/native 分段前端与 tools/build_web.py
    已删除；--build 时由 build_web() 自动重建，--skip-web 或只传 --binary 时
    只检查产物是否存在。
    """
    index = os.path.join(ROOT, "cmd", "musiclibdoc", "web", "dist", "index.html")
    assets = os.path.join(ROOT, "cmd", "musiclibdoc", "web", "dist", "assets")
    if not os.path.isfile(index) or not os.path.isdir(assets):
        raise SystemExit(
            "缺少前端产物 cmd/musiclibdoc/web/dist（先运行 `cd webapp && npm ci && npm run build`，"
            "或去掉 --skip-web 让打包脚本自动构建）"
        )
    print("web dist: %s" % index)


def build_binary(arch, binary, go):
    goarch = ARCHES[arch][0]
    glue_web()
    os.makedirs(BUILD_DIR, exist_ok=True)
    env = os.environ.copy()
    env.update({"GOOS": "linux", "GOARCH": goarch, "CGO_ENABLED": "0"})
    cmd = [
        go, "build", "-trimpath", "-ldflags", "-s -w",
        "-o", binary, "./cmd/musiclibdoc",
    ]
    print("building %s: GOOS=linux GOARCH=%s" % (arch, goarch))
    subprocess.run(cmd, cwd=ROOT, env=env, check=True)


# ---------------------------------------------------------------------------
# 方式一：fnpack（默认，对齐飞牛官方打包）
# ---------------------------------------------------------------------------

def set_exec(path):
    """把文件权限设为 0755。

    Linux/macOS 上 fnpack 会保留该权限；Windows 的 os.chmod 无法设置 Unix 执行位，
    由打包后的 repair_fpk_permissions 统一修正并同步重签。
    """
    set_mode(path, 0o755)


def set_mode(path, mode):
    try:
        os.chmod(path, mode)
    except OSError as e:
        raise SystemExit("设置文件权限失败：%s（%s）" % (path, e))


def prepare_fnpack_source(arch, binary, manifest_source, workdir):
    """组装 fnpack 要求的源码目录：app/(server+ui) + cmd/config/wizard/manifest/图标。"""
    _, platform, _, _, _ = ARCHES[arch]
    if os.path.isdir(workdir):
        shutil.rmtree(workdir)
    for d in ("app/server", "app/ui/images", "cmd", "config", "wizard"):
        os.makedirs(os.path.join(workdir, d), exist_ok=True)

    # 应用二进制
    shutil.copy2(binary, os.path.join(workdir, "app", "server", "MusicLibDoc"))
    set_exec(os.path.join(workdir, "app", "server", "MusicLibDoc"))
    # UI 入口配置与图标
    with open(os.path.join(workdir, "app", "ui", "config"), "w", encoding="utf-8") as f:
        f.write(UI_CONFIG)
    for icon in ("icon-64.png", "icon-256.png"):
        shutil.copy2(os.path.join(UI_DIR, icon),
                     os.path.join(workdir, "app", "ui", "images", icon))
    # 商店/详情图标
    for icon in ("ICON.PNG", "ICON_256.PNG"):
        shutil.copy2(os.path.join(OVERLAY, icon), os.path.join(workdir, icon))
    # cmd / config / wizard：只复制正式脚本，排除隐藏文件与编辑器临时文件。
    # 只有 cmd/ 是安装器要执行的脚本；config/ 与 wizard/ 是声明和向导 JSON，保持 0644，
    # 与 fpk_permissions.py 的校验口径一致。
    for sub in ("cmd", "config", "wizard"):
        sdir = os.path.join(OVERLAY, sub)
        for name in overlay_static_files(sub):
            fp = os.path.join(sdir, name)
            dest = os.path.join(workdir, sub, name)
            shutil.copy2(fp, dest)
            if sub == "cmd":
                set_exec(dest)
            else:
                set_mode(dest, 0o644)
    # manifest：fnpack 自己算 checksum（去掉旧占位行），platform 按架构改写
    man = re.sub(r"(?m)^checksum\s*=.*\n?", "", manifest_source)
    man = re.sub(r"(?m)^platform\s*=.*$", "platform              = " + platform, man)
    with open(os.path.join(workdir, "manifest"), "w", encoding="utf-8", newline="\n") as f:
        f.write(man)
    return workdir


def build_package_fnpack(arch, binary, version, manifest_source, fnpack, nosign=False):
    _, platform, suffix, _, expected_machine = ARCHES[arch]
    check_elf_machine(binary, expected_machine, arch)
    workdir = os.path.join(BUILD_DIR, "fnpack-src-" + arch)
    prepare_fnpack_source(arch, binary, manifest_source, workdir)

    print("fnpack %s" % os.path.basename(fnpack))
    # fnpack 1.3.x 才支持 --nosign；1.2.x 默认就是未签名包，传该参数会直接报错。
    # 先查 build 子命令帮助，按实际支持情况决定是否带 --nosign；默认不带，
    # 让 fnpack 使用本机开发者证书自动签名。
    help_txt = subprocess.run(
        [fnpack, "build", "--help"], cwd=workdir,
        capture_output=True, text=True, errors="replace",
    )
    build_args = [fnpack, "build"]
    supports_nosign = "--nosign" in (help_txt.stdout + help_txt.stderr)
    if nosign and supports_nosign:
        build_args.append("--nosign")
    mode = "未签名（--nosign）" if nosign else "自动签名"
    print("build  %s via fnpack build（%s，platform=%s）" % (arch, mode, platform))
    subprocess.run(build_args, cwd=workdir, check=True)

    made = os.path.join(workdir, "MusicLibDoc.fpk")
    if not os.path.isfile(made):
        raise SystemExit("fnpack 未产出 %s" % made)
    if repair_fpk_permissions(made, fnpack):
        print("fix     fnpack 在当前系统丢失 Unix 权限，已修复执行位并同步校验和/签名")

    out_dir = os.path.join(ROOT, "dist")
    os.makedirs(out_dir, exist_ok=True)
    out = os.path.join(out_dir, "MusicLibDoc-%s%s.fpk" % (version, suffix))
    shutil.copy2(made, out)
    verify_built_package_or_die(out, version, platform, fnpack_mode=True)
    report_package(out, arch, platform)
    return out


# ---------------------------------------------------------------------------
# 方式二：legacy（内置纯 Python 打包，无 fnpack 时的回退）
# ---------------------------------------------------------------------------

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


def build_package_legacy(arch, binary, version, manifest_source):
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
        for f in overlay_static_files(d):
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
    verify_built_package_or_die(out, version, platform)
    report_package(out, arch, platform)
    return out


def report_package(out, arch, platform):
    data = open(out, "rb").read()
    print("fpk     %s" % out)
    print("arch    %s / platform=%s" % (arch, platform))
    print("size    %d" % len(data))
    print("md5     %s" % hashlib.md5(data).hexdigest().upper())
    print("sha256  %s" % hashlib.sha256(data).hexdigest())
    print()


def binary_versions(path):
    """从二进制里粗略提取形如 2.3.56 的版本号集合。

    Go 的 const Version 会以纯字符串落在 rodata，-s -w 也不会抹掉；
    Go 运行时自身也可能带 1.25.x 之类的版本串，所以只要求目标版本在集合里。
    """
    with open(path, "rb") as f:
        data = f.read()
    return {m.decode("ascii") for m in re.findall(rb"(?<!\d)\d+\.\d+\.\d+(?!\d)", data)}


def check_binary_version(path, version):
    """打包前确认二进制实际版本与 manifest/源码一致，避免 old build + new manifest。"""
    if not os.path.isfile(path):
        raise SystemExit("缺少二进制 %s；请先交叉编译或加 --build" % path)
    found = binary_versions(path)
    if version not in found:
        listed = ", ".join(sorted(found)) or "未找到任何版本串"
        raise SystemExit(
            "二进制版本与 manifest 不一致：%s 里没有 %s（发现：%s）。"
            "请先重新交叉编译（--build），不要直接用 build/ 里的旧产物。"
            % (path, version, listed)
        )


def main():
    parser = argparse.ArgumentParser(description="打包 fnOS FPK（amd64 / arm64）")
    parser.add_argument("--arch", choices=["amd64", "arm64", "all"], default="amd64",
                        help="目标架构，默认 amd64")
    parser.add_argument("--build", action="store_true",
                        help="先重新构建前端（npm run build）并调用 go build 交叉编译目标二进制")
    parser.add_argument("--skip-web", action="store_true",
                        help="与 --build 配合时跳过 npm run build（默认会自动重建前端，避免打进旧 dist）")
    parser.add_argument("--binary", help="自定义二进制路径（仅 --arch amd64/arm64 时可用）")
    parser.add_argument("--go", help="go 可执行文件路径；默认从 PATH/GOROOT/常见安装目录查找")
    parser.add_argument("--fnpack", help="fnpack 可执行文件路径；默认从 PATH/FNPACK/常见位置查找")
    parser.add_argument("--legacy", action="store_true",
                        help="强制使用内置纯 Python 打包（不使用 fnpack）")
    parser.add_argument("--nosign", action="store_true",
                        help="fnpack 打包时不签名（仅用于调试；默认使用本机证书自动签名）")
    args = parser.parse_args()

    if args.binary and args.arch == "all":
        parser.error("--binary 不能和 --arch all 一起使用")

    fnpack = None
    if not args.legacy:
        fnpack = find_fnpack(args.fnpack)
        if args.fnpack and not fnpack:
            raise SystemExit("指定的 --fnpack 不存在或不可执行：%s" % args.fnpack)
        if fnpack:
            print("packer  fnpack: %s" % fnpack)
        else:
            print("packer  fnpack 未找到，回退到内置纯 Python 打包（--legacy 模式）")
            print("        如需对齐官方打包，请安装 fnpack 或用 --fnpack 指定路径")
    else:
        print("packer  legacy（内置纯 Python 打包）")

    go = find_go(args.go) if args.build else None
    if args.build:
        if args.skip_web:
            print("web     跳过构建（--skip-web），只检查现有 dist")
            glue_web()
        else:
            build_web()
    version = read_version()
    check_versions(version)
    manifest_source = open(os.path.join(OVERLAY, "manifest"), encoding="utf-8").read()
    targets = ["amd64", "arm64"] if args.arch == "all" else [args.arch]
    for arch in targets:
        binary = args.binary or binary_for_arch(arch)
        if args.build:
            build_binary(arch, binary, go)
        check_binary_version(binary, version)
        if fnpack:
            build_package_fnpack(arch, binary, version, manifest_source, fnpack, nosign=args.nosign)
        else:
            build_package_legacy(arch, binary, version, manifest_source)


if __name__ == "__main__":
    sys.exit(main())
