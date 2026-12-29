<div align="center">

<img src="cmd/musiclibdoc/ui/icon-256.png" width="112" height="112" alt="乐库医生图标">

# 乐库医生 · MusicLibDoc

面向 NAS / 飞牛（fnOS）本地音乐库的歌词与标签整理工具。文件只在自己的设备上处理。

[![CI](https://github.com/fanyan1026/MusicLibDoc/actions/workflows/ci.yml/badge.svg)](https://github.com/fanyan1026/MusicLibDoc/actions/workflows/ci.yml)
[![License](https://img.shields.io/github/license/fanyan1026/MusicLibDoc)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.26.0+-00ADD8?logo=go)](go.mod)

[安装](docs/INSTALL.md) · [配置](docs/CONFIGURATION.md) · [开发](docs/DEVELOPMENT.md) · [更新日志](CHANGELOG.md) · [English](README.en.md)

</div>

> 本项目是第三方社区应用，不是飞牛官方产品。飞牛音乐、网易云音乐、QQ 音乐等平台接口可能随版本变化，歌词匹配结果需要人工试听核对。

## 能做什么

- **先体检**：扫一遍曲库（FLAC / MP3 / M4A / OGG / WAV / APE / WMA / DSF / DFF），列出缺歌词、乱码、没时间轴、时间轴错位、标签对不上、歌词配错；结果可导出 CSV。
- **再修歌词**：从 LRCLIB、网易云、QQ 音乐找词，按歌名、歌手、专辑、时长打分；缺的补、错的换、乱码修好，繁简和双语一起整理。
- **写进文件**：写前预检，只留一份 `LYRICS`，作词人字段保留；写完读回校验，不对就自动还原。
- **整理和标签**：专辑 / 歌手视图、批量改标签和封面、自动整理入库；低置信度的进「待确认」复核，「最近入库」里还能改路径、整张入库、撤销确认。
- **地区分类**：按国家码和内置艺人清单分成华语 / 日韩 / 欧美 / 其它，也能手工归类。
- **看真假无损**：全曲分段取证，频谱给时频谱和平均曲线两张图。
- **分清谁能写**：飞牛网关下管理员能改，普通用户只读；写操作都留记录，不记 Cookie 和密码。
- **装得轻**：Go 单文件，不依赖 Python，可装成 fnOS 应用，也能直接跑。

## 界面

React 单页。浅色 / 深色 / 跟随系统三选一，主题色 5 个预设加取色器，透明度可调，低于 100% 是毛玻璃。桌面端侧栏加专辑网格，窄屏收成单列。资源全部 `go:embed` 进二进制，不依赖外部 CDN；语言默认中文，可切 English。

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

要求 Go 1.26.0+（以 `go.mod` 为准；实际 `toolchain` 指定 Go 1.27.5，包含 4 个标准库安全公告的修复）。离线环境若没有 Go 1.27.5 且无法下载 toolchain，可临时用本机 Go 1.26.x 配合 `GOTOOLCHAIN=local` 开发调试，但不要用于正式构建或发布。前端另需 Node `^22.22.2 || ^24.15.0 || >=26.0.0`（jsdom 31.3.0 的下限；CI 使用 Node 24）。

```bash
go test ./cmd/... ./internal/... -coverprofile=coverage.out
go vet ./cmd/... ./internal/...
cd webapp && npm ci && npm run build    # 前端产物写进 cmd/musiclibdoc/web/dist
python3 tools/check_hardcode.py
python3 tools/check_docs.py
python3 tools/check_coverage.py coverage.out   # 覆盖率不倒退，基线见 tools/coverage_baseline.json
python3 tools/build_fpk.py --arch all --build
```

前端是 `webapp/src` 的 React + Vite 工程，`npm run build` 产出 `cmd/musiclibdoc/web/dist`（单入口 SPA：`index.html` 一份壳 + 带哈希资产，`/login.html` 由服务端返回同一份 `index.html`，前端按路径渲染登录页或主界面），语言词典位于 `webapp/src/i18n/` 并随 Vite 一起打包，最终由 `go:embed` 打进二进制。

产物：`dist/MusicLibDoc-<版本>-amd64.fpk`（x86）和 `dist/MusicLibDoc-<版本>-arm64.fpk`（ARM64）。

`tools/build_fpk.py` 会读取 `fpk/manifest` 的版本号，按架构生成带后缀的安装包。

打包方式默认对齐飞牛官方 `fnpack`：自动查找本机 `fnpack`（也可用 `--fnpack` 指定路径），
默认调用 `fnpack build` 自动使用本机开发者证书签名（可用 `--nosign` 生成未签名调试包），产物结构与飞牛应用中心上架包一致。
没有安装 fnpack 时会自动回退到内置纯 Python 打包（等价旧行为，且为未签名包），也可用 `--legacy` 强制回退。
在 Windows 上使用 `fnpack.exe` 时，它会丢失 Unix 执行位；脚本会自动修正脚本与二进制权限，并同步重新计算校验和与签名。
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
│   ├── main.go / serve.go / bootstrap.go
│   ├── web/                                       # 前端产物：dist/（Vite 单入口构建：index.html + assets/，含 i18n 词典）
│   └── ui/                                        # 桌面图标
├── webapp/                                        # React + Vite 前端源码
│   └── src/                                       # 页面、组件、动作菜单与样式
├── internal/
│   ├── core/                                      # 纯算法：LRC、繁简、匹配打分
│   ├── model/                                     # 类型化实体与 Obj 边界转换
│   ├── naming/                                    # 专辑名、数字、艺人名归一
│   ├── atomicfs/                                  # 原子文件原语
│   ├── storage/                                   # 目录探测、权限分类、跨盘搬移
│   ├── store/                                     # 配置、曲库、写入事务、路径安全
│   ├── library/                                   # 曲目仓储与试听路径自愈
│   ├── media/                                     # 标签读写、封面/缩略图、M4A box
│   ├── tagio/                                     # 标签库适配与格式能力表（唯一真源）
│   ├── avio/                                      # ffmpeg / ffprobe 封装
│   ├── lyrics/                                    # LRC 读取、摘要与双语合并
│   ├── playback/                                  # 试听探测、转码与前处理
│   ├── provider/                                  # LRCLIB / 网易云 / QQ 音乐
│   ├── match/                                     # 候选打分与专辑槽位
│   ├── scan/                                      # 扫描、命名、曲库视图
│   ├── albummeta/                                 # 平台专辑元数据与刮削
│   ├── auditmeta/                                 # 操作记录动作码
│   ├── fix/                                       # 本地歌词/标签修复动作
│   ├── lossless/                                  # 真假无损判据与频谱分析
│   ├── cue/                                       # CUE 分轨
│   ├── organize/                                  # 自动整理
│   ├── intake/                                    # 入库账本
│   ├── notify/                                    # 邮件与企业微信通知
│   ├── seed/                                      # 内置歌手/别名清单
│   ├── jobs/                                      # 任务队列、监听、自动刮削
│   ├── app/                                       # 曲库读模型与写标记
│   ├── httpapi/                                   # HTTP 路由、鉴权、试听缓存
│   ├── trimapi/                                   # 飞牛网关 / ACL 适配
│   ├── envkeys/                                   # 环境变量名收口
│   └── sysids/                                    # Unix 属主诊断信息
├── testdata/parity/                               # 等值对照测试数据
├── fpk/                                           # fnOS 安装包覆盖层
│   ├── manifest
│   ├── cmd/                                       # 启停脚本
│   ├── config/                                    # 权限与资源声明
│   └── wizard/                                    # 安装 / 升级 / 卸载向导
├── tools/                                         # 打包、门禁与审计脚本
├── docs/                                          # 安装、配置、开发、架构、模块、重构与国际化文档
└── .github/workflows/                             # CI（测试与构建检查，不再发布 Release）
```

## 安全与边界

- 应用默认只监听本机端口，并通过飞牛统一网关提供页面；不要直接暴露到公网。
- Cookie 只保存在应用数据目录的 `config.json`，不会写入仓库。提交 Issue 前请删除日志和截图里的 Cookie、路径、账号信息。
- 覆盖已有用户文件的写入走「留底 → 写入 → 读回校验 → 失败自动还原」，不生成长期备份副本；其他原子改名与恢复清单按各自语义处理。操作记录追加在 `data/audit.jsonl`，不记录请求正文。
- 路径校验会拒绝音乐库目录之外的音频和歌词路径，包括指向外部的软链接。
- 2.3.06 起按飞牛官方规范运行：`run-as: package`，服务与生命周期脚本都以应用账号 `musiclibdoc` 执行，不再使用 root。曲库走官方授权路径——在「系统设置 → 应用 → 乐库医生 → 访问权限」添加目录，授权路径会经 `TRIM_DATA_ACCESSIBLE_PATHS` 注入并自动成为音乐目录；也可以在文件管理里给「应用」加 读/写/执行 ACL（或用 `setfacl -R -m u:musiclibdoc:rwX` + `-d` 兜底）。`/api/audio`、`/api/cover`、`/api/lyrics` 以及 CUE、整理预览等入口会按当前用户 `uid` 调 `trim.file.checkUserACL` 校验可读性；开放 API 不可用或校验失败时普通网关用户会被拒绝（失败关闭），管理员、`gateway_admins` 白名单和本机直连登录不受影响。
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
- [模块规范与门禁](docs/MODULES.md)
- [重构状态与验证基线](docs/REFACTORING.md)
- [架构决策记录（ADR）](docs/adr/)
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
