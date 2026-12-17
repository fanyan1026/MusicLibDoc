<div align="center">

<img src="cmd/musiclibdoc/ui/icon-256.png" width="112" height="112" alt="乐库医生图标">

# 乐库医生 · MusicLibDoc

面向 fnOS / NAS 本地音乐库的歌词体检、匹配、修复与内嵌工具。

[![CI](https://github.com/fanyan1026/MusicLibDoc/actions/workflows/ci.yml/badge.svg)](https://github.com/fanyan1026/MusicLibDoc/actions/workflows/ci.yml)
[![License](https://img.shields.io/github/license/fanyan1026/MusicLibDoc)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.26.0+-00ADD8?logo=go)](go.mod)

[安装](docs/INSTALL.md) · [配置](docs/CONFIGURATION.md) · [开发](docs/DEVELOPMENT.md) · [更新日志](CHANGELOG.md) · [English](README.en.md)

</div>

> 本项目是第三方社区应用，不是飞牛官方产品。飞牛音乐、网易云音乐、QQ 音乐等平台接口可能随版本变化，歌词匹配结果需要人工试听核对。

## 它能做什么

| 能力 | 说明 |
| --- | --- |
| **曲库体检** | 扫描 FLAC、MP3、M4A、OGG/OPUS、WAV、APE、WMA、DSF、DFF 等常见音频（OGG/OPUS/WMA/ASF 只读，DFF 只写标题与歌手），配对同名 `.lrc`，检查缺歌词、乱码、无时间轴、时间轴异常、标签不一致和歌词错配，并导出 CSV 报告。 |
| **多源匹配** | 接入 LRCLIB、网易云音乐、QQ 音乐，按歌名、歌手、专辑、时长综合打分，列出可下载候选。 |
| **歌词修复** | 补齐缺失歌词、替换错配歌词、修复乱码与抬头歌名，整理繁简和双语歌词。 |
| **内嵌歌词** | 写入前预检，统一只保留一份 `LYRICS`，保留作词人字段。 |
| **批量管理** | 专辑 / 歌手视图、问题清单、批量匹配、批量修复、批量改标签与封面、全自动整理和后台任务队列；独立「待确认」队列集中复核低置信度或版本差异大的专辑。 |
| **最近入库** | 自动整理或手动入库后的曲目进入独立工作台，待确认 / 已确认分开查看；可逐条改目标路径和标签、按专辑整张入库、批量改标签、撤销确认，已确认记录保留 30 天后自动归档。 |
| **地区分类** | 按国家码与内置艺人清单把歌手分到华语 / 日韩 / 欧美 / 其它；设置里可维护地区类别目录名和国家码，地区分配表支持手工归类与忘记，分类规则用「目录 \| 关键词 \| 字形」描述。 |
| **失败重试** | 修复、下载和专辑匹配任务结束后，可按失败明细只重跑失败项，不重复处理已经成功的曲目。 |
| **写入事务** | 写文件前在同目录留底、写后读回校验，校验不过自动还原；校验通过即删留底，不长期占用空间。操作记录在设置「操作记录」里可查。 |
| **操作记录** | 保存设置、扫描、修复、写歌词、标签编辑、备份还原等写操作会追加到 `data/audit.jsonl`，可在设置里查看最近记录，不保存 Cookie、密码或请求正文。 |
| **中英双语界面** | 界面语言可切换「简体中文 / English」；设置、任务明细、错误提示和修复说明共用一份文案表，英文模式下后端错误码与动态明细也会按语言显示。 |
| **皮肤与外观** | 内置浅色 / 深色两套默认皮肤，支持跟随系统切换；主题色提供 5 个预设 + 取色器自定义，透明度 30%–100% 可调，低于 100% 启用 Apple 风格毛玻璃效果，登录页同步生效。 |
| **无损检测** | 全曲五段取证判断真假无损，支持强制重测；频谱弹窗提供时频谱与平均曲线双图、参考线与单帧查看。 |
| **轻量部署** | Go 单文件二进制，不依赖 NAS 上的 Python；可作为 fnOS FPK 安装，也可直接运行。 |

## 界面

单页界面采用「液态玻璃」风格，支持浅色 / 深色两套默认皮肤与跟随系统切换；设置里可调主题色（5 个预设 + 取色器）与透明度（30%–100%），低于 100% 时启用 Apple 风格半透明毛玻璃。桌面端为侧栏 + 专辑网格，窄屏自动收成单列。所有页面资源通过 `go:embed` 打进二进制，不依赖外部 CDN。界面语言默认简体中文，可在设置里切换为 English。

## 安装

### 方式一：fnOS 应用中心（推荐）

1. 打开 fnOS「应用中心」，搜索「乐库医生」并直接安装。
2. 向导「运行设置」页只说明访问方式，默认不需要填端口（8899，留空即不变），需要浏览器直连时可在那一页改；装完直接到「系统设置 → 应用 → 乐库医生 → 访问权限」授权曲库目录（或在应用内设置曲库路径）。
3. 安装完成后从飞牛桌面打开「乐库医生」；桌面图标走飞牛统一网关，自动继承飞牛登录身份。
4. 服务默认只监听 `127.0.0.1`，局域网直连（`http://NAS_IP:8899`）默认关闭；确需开启时，在应用数据目录写好 `bind` 文件为 `0.0.0.0` 后重启应用。

本项目已上架飞牛应用中心，GitHub 仅托管源码与问题反馈，不再通过 GitHub Release 分发 FPK。升级前建议先停止旧应用，尤其是直连端口被占用时。旧应用 `com.ryan.MusicLibDoc` 不会自动迁移数据，详见 [安装文档](docs/INSTALL.md)。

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
5. **先小范围试跑**：选一张专辑做「匹配专辑」或「下载歌词」，确认写入位置正确后，再批量处理；之后可在「设置 → 操作记录」查看每次写入的动作与结果。

## 开发

要求 Go 1.26.0+（以 `go.mod` 为准），前端另需 Node 22+。

```bash
go test ./... -coverprofile=coverage.out
go vet ./...
cd webapp && npm ci && npm run build    # 前端产物写进 cmd/musiclibdoc/web/dist
python3 tools/check_hardcode.py
python3 tools/check_docs.py
python3 tools/check_coverage.py coverage.out   # 覆盖率不倒退，基线见 tools/coverage_baseline.json
python3 tools/build_fpk.py --arch all --build
```

前端只有一套：`webapp/src` 的 React + Vite 工程，`npm run build` 产出 `cmd/musiclibdoc/web/dist`（单入口 SPA：`index.html` 一份壳 + 带哈希资产，`/login.html` 由服务端返回同一份 `index.html`，前端按路径渲染登录页或主界面），由 `go:embed` 打进二进制。旧的 `web-src` 分段脚本、`web/native/`、`web/index.html`、`web/style.css`、`web/login.html` 与 `tools/build_web.py` 已全部删除；独立的 `web/i18n.js` 也已并入 React 前端，语言词典位于 `webapp/src/i18n/` 并随 Vite 一起打包。

产物：`dist/MusicLibDoc-<版本>-amd64.fpk`（x86）和 `dist/MusicLibDoc-<版本>-arm64.fpk`（ARM64）。

`tools/build_fpk.py` 会读取 `fpk/manifest` 的版本号，按架构生成带后缀的安装包。

打包方式默认对齐飞牛官方 `fnpack`：自动查找本机 `fnpack`（也可用 `--fnpack` 指定路径），
默认调用 `fnpack build` 自动使用本机开发者证书签名（可用 `--nosign` 生成未签名调试包），产物结构与飞牛应用中心上架包一致。
没有安装 fnpack 时会自动回退到内置纯 Python 打包（等价旧行为，且为未签名包），也可用 `--legacy` 强制回退。
注意：`--nosign` 或 `--legacy` 生成的未签名包仅供本地调试/手动安装；上架飞牛应用中心需使用签名包。

发布：本项目已上架飞牛应用中心，GitHub 仅托管源码与问题反馈，GitHub Release 只上传编译后的二进制文件，不包含 FPK。代码合并到主分支后由 CI 运行测试与构建检查；发版时在本地打包签名 FPK 并提交飞牛应用中心审核。

```bash
git push origin main
```

GitHub Actions 运行测试、静态检查与前端构建校验；推送 `v*` 标签时 Release 只上传 Linux/Windows 编译二进制与校验文件，不上传 FPK。

## 目录结构

```text
.
├── cmd/musiclibdoc/                               # 程序入口与装配（Go）
│   ├── main.go / serve.go / bootstrap.go / aliases.go
│   ├── web/                                       # 前端产物：dist/（Vite 单入口构建：index.html + assets/，含 i18n 词典）
│   └── ui/                                        # 桌面图标
├── webapp/                                        # React + Vite 前端源码
│   └── src/                                       # 页面、组件、动作菜单与样式
├── internal/
│   ├── core/                                      # 纯算法：LRC、繁简、匹配打分
│   ├── store/                                     # 配置、曲库、备份、写入事务、路径安全
│   ├── media/                                     # 标签读写、封面/缩略图、M4A box
│   ├── tagio/                                     # 标签库适配与格式能力表（唯一真源）
│   ├── avio/                                      # ffmpeg / ffprobe 封装
│   ├── provider/                                  # LRCLIB / 网易云 / QQ 音乐
│   ├── match/                                     # 候选打分与专辑槽位
│   ├── scan/                                      # 扫描、命名、曲库视图
│   ├── albummeta/                                 # 平台专辑元数据与刮削
│   ├── auditmeta/                                 # 操作记录动作码
│   ├── fix/                                       # 本地歌词/标签修复动作
│   ├── organize/                                  # 自动整理
│   ├── intake/                                    # 入库账本
│   ├── cue/                                       # CUE 分轨
│   ├── notify/                                    # 邮件与企业微信通知
│   ├── jobs/                                      # 任务队列、监听、自动刮削
│   ├── httpapi/                                   # HTTP 路由、鉴权、试听缓存
│   ├── trimapi/                                   # 飞牛网关 / ACL 适配
│   └── envkeys/                                   # 环境变量名收口
├── testdata/parity/                               # 等值对照测试数据
├── fpk/                                           # fnOS 安装包覆盖层
│   ├── manifest
│   ├── cmd/                                       # 启停脚本
│   ├── config/                                    # 权限与资源声明
│   └── wizard/                                    # 安装 / 升级 / 卸载向导
├── tools/                                         # 打包、门禁与审计脚本
├── docs/                                          # 安装、配置、开发、国际化文档
└── .github/workflows/                             # CI（测试与构建检查，不再发布 Release）
```

## 安全与边界

- 应用默认只监听本机端口，并通过飞牛统一网关提供页面；不要直接暴露到公网。
- Cookie 只保存在应用数据目录的 `config.json`，不会写入仓库。提交 Issue 前请删除日志和截图里的 Cookie、路径、账号信息。
- 所有写入都走「留底 → 写入 → 读回校验 → 失败自动还原」，不再生成备份副本；操作记录追加在 `data/audit.jsonl`，不记录请求正文。
- 路径校验会拒绝音乐库目录之外的音频和歌词路径，包括指向外部的软链接。
- 2.3.06 起按飞牛官方规范运行：`run-as: package`，服务与生命周期脚本都以应用账号 `musiclibdoc` 执行，不再使用 root。曲库走官方授权路径——在「系统设置 → 应用 → 乐库医生 → 访问权限」添加目录，授权路径会经 `TRIM_DATA_ACCESSIBLE_PATHS` 注入并自动成为音乐目录；也可以在文件管理里给「应用」加 读/写/执行 ACL（或用 `setfacl -R -m u:musiclibdoc:rwX` + `-d` 兜底）。`/api/audio`、`/api/cover`、`/api/lyrics` 会按当前用户 `uid` 调 `trim.file.checkUserACL` 校验可读性。
- 默认只监听 `127.0.0.1`，页面通过飞牛统一网关访问；需要局域网直连 8899 时，在数据目录写 `bind` 文件为 `0.0.0.0` 后重启。
- 飞牛网关的真实 socket 位于数据目录 `TRIM_PKGVAR/app.sock`；安装目录 `$TRIM_APPDEST/app.sock` 是指向它的软链。`ui/config` 只能写相对 `app.sock`，绝对 `/var/apps/.../var/app.sock` 会被安装校验拒绝。真机对照确认不需要再往 `/var/apps` 写额外软链。
- 飞牛网关多用户边界：`allUsers` 让所有飞牛用户都能打开应用；普通用户是只读访客，可浏览、搜索、试听、查看歌词和任务状态，写操作只允许飞牛管理员或 `gateway_admins` 白名单。只读访客拿到的 `/api/config` 会剥离管理员名单、通知、Cookie 和代理设置。
- 首次设置口令、设置页改密、`--set-password`、`--reset-auth` 统一要求至少 8 个字符；初始密码只向网关管理员显示，本机回环只返回密码文件路径。
- 首次设置使用一次性设置码，完成后 `setup-code.txt` 会自动删除。

安全漏洞请按 [SECURITY.md](SECURITY.md) 私下报告，不要直接开公开 Issue。

## 文档

- [安装与升级](docs/INSTALL.md)
- [配置说明](docs/CONFIGURATION.md)
- [开发与发布](docs/DEVELOPMENT.md)
- [架构说明](docs/ARCHITECTURE.md)
- [国际化文案](docs/I18N.md)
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
