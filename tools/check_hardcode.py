#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""CI 硬编码门禁：拦住新增的裸 URL、外部绝对路径、裸端口和裸环境变量名。

不是要求所有常量都变成配置项，而是要求它们至少集中到有名字的常量/注册表里：

- 外部 URL 只允许出现在 provider 的平台入口注册表；
- 可执行文件/系统绝对路径只允许出现在 avio 的发现候选，或 trimapi 的固定
  socket 路径；
- 监听端口只允许出现在 httpapi 的 DefaultListenPort 定义；
- 生产代码不再直接 os.Getenv("...")，统一走 internal/envkeys。

测试文件不扫：测试里的样例路径和临时端口本来就是可读性优先。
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
SCAN_DIRS = [ROOT / "internal", ROOT / "cmd"]

URL_RE = re.compile(r'"(?:https?://)([^"\s]+)"')
PATH_RE = re.compile(r'"(?:/vol[0-9]+|/usr/|/var/|/home/|/opt/|/mnt/|[A-Za-z]:\\\\)([^"]*)"')
PORT_RE = re.compile(r"\b8899\b")
GETENV_RE = re.compile(r'(?:os\.Getenv|os\.LookupEnv)\s*\(\s*"')

ALLOW_URL = {
    # 平台入口注册表：外部主机名集中在这里。
    "internal/provider/providers.go": {"*"},
    # 飞牛本地开放 API 的固定入口。
    "internal/trimapi/trimapi.go": {"http://localhost/api/v1/trimapp"},
}
ALLOW_PATH = {
    # ffmpeg/ffprobe 的候选路径集中在这里。
    "internal/avio/avio.go": {"*"},
    # 飞牛开放 API 的固定 Unix Socket。
    "internal/trimapi/trimapi.go": {"/var/run/trim_open_gateway_apiscope.socket"},
}
ALLOW_PORT = {
    # 默认监听端口只允许在这个定义里出现。
    "internal/httpapi/server.go": {"8899"},
}

errors = []


def rel_path(path):
    return path.relative_to(ROOT).as_posix()


def allowed(table, rel, value):
    rules = table.get(rel, set())
    return "*" in rules or value in rules


def scan_value(rel, line_no, value, table, label):
    if allowed(table, rel, value):
        return
    errors.append(f"{rel}:{line_no} 出现裸{label}：{value}")


def scan_file(path):
    rel = rel_path(path)
    for line_no, raw in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
        stripped = raw.lstrip()
        # 注释里的 URL/路径/端口不算代码硬编码。
        if stripped.startswith("//") or stripped.startswith("/*") or stripped.startswith("*"):
            continue

        for m in URL_RE.finditer(raw):
            scan_value(rel, line_no, m.group(0)[1:-1], ALLOW_URL, "URL")

        for m in PATH_RE.finditer(raw):
            scan_value(rel, line_no, m.group(0)[1:-1], ALLOW_PATH, "绝对路径")

        if PORT_RE.search(raw):
            scan_value(rel, line_no, "8899", ALLOW_PORT, "端口")

        if GETENV_RE.search(raw):
            errors.append(f'{rel}:{line_no} 直接写了环境变量名，应改用 internal/envkeys')


def main():
    if not any(p.exists() for p in SCAN_DIRS):
        print("找不到 internal/ 或 cmd/，请在仓库根目录运行", file=sys.stderr)
        return 1

    for base in SCAN_DIRS:
        if not base.exists():
            continue
        for path in sorted(base.rglob("*.go")):
            if path.name.endswith("_test.go"):
                continue
            scan_file(path)

    if errors:
        print("硬编码检查未通过：", file=sys.stderr)
        for e in errors:
            print("  " + e, file=sys.stderr)
        print("\n如果确实是固定协议常量/固定系统路径，请把它集中到对应的注册表文件，"
              "并同步更新 tools/check_hardcode.py 的允许清单。", file=sys.stderr)
        return 1

    print("硬编码检查通过：URL、绝对路径、监听端口和环境变量名均已收口。")
    return 0


if __name__ == "__main__":
    sys.exit(main())
