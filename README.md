<div align="center">

<img src="ui/icon-256.png" width="112" height="112" alt="乐库医生图标">

# 乐库医生 · MusicLibDoc

面向 fnOS / NAS 本地音乐库的歌词体检、匹配、修复与内嵌工具。

[![CI](https://github.com/fanyan1026/MusicLibDoc/actions/workflows/ci.yml/badge.svg)](https://github.com/fanyan1026/MusicLibDoc/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/fanyan1026/MusicLibDoc)](https://github.com/fanyan1026/MusicLibDoc/releases)
[![License](https://img.shields.io/github/license/fanyan1026/MusicLibDoc)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.22+-00ADD8?logo=go)](go.mod)

[安装](docs/INSTALL.md) · [配置](docs/CONFIGURATION.md) · [开发](docs/DEVELOPMENT.md) · [更新日志](CHANGELOG.md) · [English](README.en.md)

</div>

> 本项目是第三方社区应用，不是飞牛官方产品。飞牛音乐、网易云音乐、QQ 音乐等平台接口可能随版本变化，歌词匹配结果需要人工试听核对。

## 它能做什么

| 能力 | 说明 |
| --- | --- |
| **曲库体检** | 扫描 FLAC、MP3、M4A、OGG 等常见音频，配对同名 `.lrc`，检查缺歌词、乱码、无时间轴、时间轴异常、标签不一致和歌词错配。 |
| **多源匹配** | 接入 LRCLIB、网易云音乐、QQ 音乐，按歌名、歌手、专辑、时长综合打分，列出可下载候选。 |
| **歌词修复** | 补齐缺失歌词、替换错配歌词、修复乱码与抬头歌名，整理繁简和双语歌词。 |
| **内嵌歌词** | 写入前预检，统一只保留一份 `LYRICS`，保留作词人字段。 |
| **批量管理** | 专辑 / 歌手视图、问题清单、批量匹配、批量修复、全自动整理和后台任务队列。 |
| **安全备份** | 写操作前自动备份；音频、歌词和配置路径做边界校验，避免误改音乐库外文件。 |
| **轻量部署** | Go 单文件二进制，不依赖 NAS 上的 Python；可作为 fnOS FPK 安装，也可直接运行。 |

## 界面

单页界面采用「液态玻璃」风格，支持浅色 / 深色 / 跟随系统 / 自动切换；桌面端为侧栏 + 专辑网格，窄屏自动收成单列。所有页面资源通过 `go:embed` 打进二进制，不依赖外部 CDN。

## 安装

### 方式一：fnOS 应用中心（推荐）

1. 从 [Releases](https://github.com/fanyan1026/MusicLibDoc/releases) 下载 `MusicLibDoc-<版本>.fpk`。
2. 打开 fnOS「应用中心 → 手动安装」，选择 FPK。
3. 按向导填写音乐库绝对路径、管理员账号和直连端口（默认 `8899`）。
4. 安装完成后从飞牛桌面打开「乐库医生」；桌面图标走飞牛统一网关，自动继承飞牛登录身份。
5. 局域网直连地址为 `http://NAS_IP:8899`，首次打开需要用应用数据目录里的 `setup-code.txt` 完成管理员设置。

升级前建议先停止旧应用，尤其是直连端口被占用时。旧应用 `com.ryan.MusicLibDoc` 不会自动迁移数据，详见 [安装文档](docs/INSTALL.md)。

### 方式二：直接运行二进制

```bash
# Linux amd64
chmod +x MusicLibDoc-linux-amd64
./MusicLibDoc-linux-amd64 --data-dir ./data --port 8899 --serve
```

打开 `http://127.0.0.1:8899`，按页面提示完成首次设置。

## 首次使用

1. **设置音乐库目录**：在设置里添加 NAS 上的音乐库绝对路径，例如 `/vol1/1000/music`。
2. **选择歌词源**：默认开启 LRCLIB、网易云和 QQ 音乐；可在设置里单独关闭。
3. **按需填写 Cookie**：需要账号权益或高码率歌词时，在设置里粘贴网易云 / QQ 音乐 Web Cookie；页面会自动检测登录态。
4. **扫描曲库**：先跑一次全量扫描，确认统计和问题清单。
5. **先小范围试跑**：选一张专辑做「匹配专辑」或「下载歌词」，确认写入位置和备份正常后，再批量处理。

## 开发

要求 Go 1.22+。

```bash
go test ./...
go vet ./...
go build -trimpath -o build/MusicLibDoc .
python3 tools/build_fpk.py
```

`tools/build_fpk.py` 会读取 `fpk/manifest` 的版本号，生成 `dist/MusicLibDoc-<版本>.fpk`。

发布新版本：

```bash
git tag v2.2.16
git push origin v2.2.16
```

GitHub Actions 会运行测试、构建 Linux amd64/arm64 与 Windows 二进制，并打包 FPK 上传到 Release。

## 目录结构

```text
.
├── main.go / server.go / jobs.go / providers.go   # Go 后端
├── web/                                           # 前端静态资源（Go embed）
├── ui/                                            # 桌面图标
├── assets/                                        # 简繁转换词典
├── fpk/                                           # fnOS 安装包覆盖层
│   ├── manifest
│   ├── cmd/                                       # 启停脚本
│   ├── config/                                    # 权限与资源声明
│   └── wizard/                                    # 安装 / 升级 / 卸载向导
├── tools/build_fpk.py                             # FPK 打包脚本
├── docs/                                          # 安装、配置、开发文档
└── .github/workflows/                             # CI 与 Release
```

## 安全与边界

- 应用默认只监听本机端口，并通过飞牛统一网关提供页面；不要直接暴露到公网。
- Cookie 只保存在应用数据目录的 `config.json`，不会写入仓库。提交 Issue 前请删除日志和截图里的 Cookie、路径、账号信息。
- 所有写入歌词的操作默认先备份，备份位于数据目录 `backups/`。
- 路径校验会拒绝音乐库目录之外的音频和歌词路径，包括指向外部的软链接。
- 首次设置使用一次性设置码，完成后 `setup-code.txt` 会自动删除。

安全漏洞请按 [SECURITY.md](SECURITY.md) 私下报告，不要直接开公开 Issue。

## 文档

- [安装与升级](docs/INSTALL.md)
- [配置说明](docs/CONFIGURATION.md)
- [开发与发布](docs/DEVELOPMENT.md)
- [架构说明](docs/ARCHITECTURE.md)
- [更新日志](CHANGELOG.md)

## 致谢

- [LRCLIB](https://lrclib.net/) 提供开放歌词接口
- 网易云音乐、QQ 音乐提供歌词与元数据接口
- fnOS 提供应用运行环境
- 所有提交 Issue、反馈问题和提交 PR 的用户

## 维护者

- 开发者 / 发布者：[fanyan1026](https://github.com/fanyan1026/MusicLibDoc)
- 项目仓库：[fanyan1026/MusicLibDoc](https://github.com/fanyan1026/MusicLibDoc)

## License

[MIT](LICENSE) © 2026 fanyan1026
