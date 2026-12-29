#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""CI 硬编码门禁：拦住新增的裸 URL、外部绝对路径、裸端口和裸环境变量名。

不是要求所有常量都变成配置项，而是要求它们至少集中到有名字的常量/注册表里：

- 外部 URL 只允许出现在 provider 的平台入口注册表；
- 可执行文件/系统绝对路径只允许出现在 avio 的发现候选，或 trimapi 的固定
  socket 路径；
- 监听端口只允许出现在 httpapi 的 DefaultListenPort 定义；`port`/`ListenPort`
  语境、URL 里的 `:port` 以及 `Addr: ":8899"` 这类裸冒号端口都会检查，
  标准协议端口（80/443/465 等）豁免；
- Windows 路径同时覆盖普通字符串 `"C:\\\\tools"` 和反引号 raw string
  `` `C:\\tools` ``；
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

URL_RE = re.compile(r'(?i)(?:"|`)(https?://[^"`\s]*)(?:"|`)')
PATH_RE = re.compile(r'(?:"|`)((?:/vol[0-9]+|/usr/|/var/|/home/|/opt/|/mnt/|[A-Za-z]:\\)[^"`]*)')
# 端口识别不靠“所有 4/5 位数字”，而是看它是否紧跟在 port/listen/addr/host
# 语境里，或写成 URL/裸冒号端口的 :port；避免把年份、超时、字节数误报成端口。
PORT_CONTEXT_RE = re.compile(r'(?i)(?:^|[^A-Za-z0-9])(?:[A-Za-z]*Port|port|listen|addr|host)\s*(?::=|:|=|is)?\s*(\d{2,5})\b')
PORT_URL_RE = re.compile(r'(?i)(?:https?://[^"`\s]+|(?=[\w.-]*[A-Za-z.])[\w.-]+):(\d{3,5})(?:["`/\s]|$)')
# Go 最常见的监听写法是 Addr: ":8899"；冒号前没有主机段、关键字后也没有
# 直接跟数字，必须按「引号 + :port + 引号/结尾」单独识别。
PORT_BARE_RE = re.compile(r'(?i)(?:"|`|\'):(\d{3,5})(?:["`\'/\s]|$)')
GETENV_RE = re.compile(r'(?:os\.Getenv|os\.LookupEnv)\s*\(\s*"')
# 协议标准端口（HTTP/HTTPS/SMTP/IMAP/POP3）不是业务监听端口，不要求收口。
ALLOW_PORT_VALUES = {"0", "1", "25", "80", "110", "143", "443", "465", "587", "993", "995", "65535"}

ALLOW_URL = {
    # 平台入口注册表：跨平台公用的外部主机名集中在这里。
    "internal/provider/provider_endpoints.go": {"*"},
    # 插件化之后各平台把自己的接口入口留在自己的模块里，仍属于注册表性质：
    # 只允许本文件的固定 endpoint，不允许在业务代码里临时拼 URL。
    "internal/provider/provider_kugou.go": {
        "https://mobilecdn.kugou.com/api/v3/search/song",
        "https://krcs.kugou.com/search",
        "https://lyrics.kugou.com/download",
        "https://m.kugou.com/",
    },
    "internal/provider/provider_kuwo.go": {
        "https://search.kuwo.cn/r.s",
        "https://m.kuwo.cn/newh5/singles/songinfoandlrc",
        "https://m.kuwo.cn/",
    },
    "internal/provider/provider_qq.go": {
        "https://c.y.qq.com/splcloud/fcgi-bin/smartbox_new.fcg",
        "https://c.y.qq.com/soso/fcgi-bin/client_search_cp",
        "https://c.y.qq.com/lyric/fcgi-bin/fcg_query_lyric_new.fcg",
        "https://c.y.qq.com/v8/fcg-bin/fcg_play_single_song.fcg",
        "https://u.y.qq.com/cgi-bin/musicu.fcg",
    },
    # 代理地址补协议前缀：只判断/拼接 "http://"，不涉及具体主机。
    "internal/provider/provider_runtime.go": {"http://"},
    # 飞牛本地开放 API 的固定入口。
    "internal/trimapi/trimapi.go": {"http://localhost/api/v1/trimapp"},
    # 封面 URL 的协议嗅探（只判断前缀，不拼主机）。
    "internal/provider/cover.go": {"http://", "https://"},
    # Webhook URL 的协议前缀校验。
    "internal/notify/notify.go": {"http://", "https://"},
}
ALLOW_PATH = {
    # ffmpeg/ffprobe 的候选路径集中在这里。
    "internal/avio/avio.go": {"*"},
    # 飞牛开放 API 的固定 Unix Socket。
    "internal/trimapi/trimapi.go": {"/var/run/trim_open_gateway_apiscope.socket"},
}
ALLOW_PORT = {
    # 默认监听端口只允许在这个定义里出现（拆包后常量落在 server_runtime.go）。
    "internal/httpapi/server_runtime.go": {"8899"},
}

errors = []


def rel_path(path):
    return path.relative_to(ROOT).as_posix()


def allowed(table, rel, value):
    rules = table.get(rel, set())
    return "*" in rules or value in rules


def allowed_port(rel, value):
    return value in ALLOW_PORT_VALUES or allowed(ALLOW_PORT, rel, value)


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
            scan_value(rel, line_no, m.group(1), ALLOW_URL, "URL")

        for m in PATH_RE.finditer(raw):
            scan_value(rel, line_no, m.group(1), ALLOW_PATH, "绝对路径")

        ports = {m.group(1) for m in PORT_CONTEXT_RE.finditer(raw)}
        ports |= {m.group(1) for m in PORT_URL_RE.finditer(raw)}
        ports |= {m.group(1) for m in PORT_BARE_RE.finditer(raw)}
        for port in sorted(ports):
            if not allowed_port(rel, port):
                errors.append(f"{rel}:{line_no} 出现裸端口：{port}")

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
