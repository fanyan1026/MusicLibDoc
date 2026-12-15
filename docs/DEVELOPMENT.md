# 开发与发布

## 环境

- Go 1.26.0+（与 `go.mod` 的 `go` 指令一致）
- Python 3.9+（仅打包 FPK 时需要）
- Git
- 可选：fnOS 设备 / Linux 虚拟机，用于验证安装包和网关

Windows 下 Go 一般在：

```text
C:\Users\<你>\DoubaoWork\tools\go\bin\go.exe
```

如果 `go` 不在 PATH，请使用绝对路径或把 Go 的 `bin` 加进 PATH。

## 本地开发

```bash
python tools/run_go_coverage.py     # 全量测试 + 覆盖率 ratchet（Windows/POSIX 通用）
go vet ./...
python tools/check_coverage.py coverage.out --targets
python tools/check_docs.py
python tools/check_hardcode.py
python tools/check_i18n.py
go run ./cmd/musiclibdoc --data-dir ./data --port 8899 --serve
```

打开 `http://127.0.0.1:8899`。首次启动需要一个设置码，本地会在数据目录生成 `setup-code.txt`。

覆盖率门禁是**按包 ratchet**：`tools/coverage_baseline.json` 记每个包的基线，只拦「比基线更低」（有人删断言或漏跑测试）。`-coverprofile` 只统计包内自测，跨包调用不算，所以数字偏低是正常的，别拿它当绝对目标。基线按**各环境最小值**维护：本机 Windows 有 ffmpeg 时 `internal/cue` 能跑到 57%，Linux CI 上相关用例会 skip（46%），所以 `--write` 默认只降不升；确需上调（比如给 CI 装了 ffmpeg）再加 `--raise-floors`。

`tools/run_go_coverage.py` 会先 `go list ./...` 再排除 `node_modules`（`flatted` 自带的 Go 代码不属于本仓库，且会让 `go test ./...` 卡住），然后带 `-coverprofile` 跑同一批测试，最后过 ratchet；CI 用同一口径，见 `.github/workflows/ci.yml` 的 `Test with coverage` 与 `Coverage ratchet`。`internal/scan` 的软链用例在 Windows 上需要额外权限、会 skip（本机 70.2% vs CI 71.6%），所以基线按各环境最小值维护；`targets` 是「想锁住但暂不阻塞」的数字，目前为空——原来挂在这里的 `internal/fix` 41.6 已经补上歌词写盘、同名歌词接管、占位歌词、标签预检、手工标记回挂、核对结论回挂等用例，实测 71.6%，已改为真正的阻塞基线 70.0（仍缺联网重新下载歌词与内嵌歌词导出两条路径，需要真实音频/平台）。

`cmd/musiclibdoc` 以前只有 15% 左右：入口的一次性动作全靠装到飞牛后手测，改一行参数解析也可能要让用户重装一次才发现。现在 `--version`、向导写配置（`--add-music-dir` / `--set-music-dirs` / `--set-username` / `--set-password` / `--reset-auth`）、网关与 TCP 占坑（`openListeners`）、优雅关闭（`runServers`）都有用例，见 `cmd/musiclibdoc/main_lifecycle_test.go`。为此把 `startServers` 里两段逻辑抽成了可注入函数：`openListeners` 只负责按「先 TCP、后网关 Socket」占坑并回收监听器，`runServers` 只接收 `context.Context` 后阻塞，所以进程内就能断言「端口冲突不会动网关 Socket」「ctx 取消后端口真的关掉了」。会 `os.Exit` 的分支（写配置失败、端口占用、Socket 权限失败）仍然只能靠 E2E 与安装脚本覆盖。

留意 `main()` 在测试里只能调用一次：它向全局 `flag.CommandLine` 注册参数，第二次会 panic（当前唯一调用方是 `TestMainVersionFlagPrintsVersionAndReturns`）。

## 构建

### 当前平台

```bash
go build -trimpath -ldflags "-s -w" -o build/MusicLibDoc ./cmd/musiclibdoc
```

Windows 产物为 `build/MusicLibDoc.exe`。

### Linux amd64（FPK 使用）

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o build/MusicLibDoc ./cmd/musiclibdoc
```

### Linux arm64 / Windows amd64（Release 附带）

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o dist/MusicLibDoc-linux-arm64 ./cmd/musiclibdoc
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o dist/MusicLibDoc-windows-amd64.exe ./cmd/musiclibdoc
```

## 打包 FPK

```bash
python3 tools/build_fpk.py
```

脚本会：

1. 读取 `fpk/manifest` 的 `version`。
2. 检查 `build/MusicLibDoc` 是否存在。
3. 打包 `server/MusicLibDoc`，并从 `cmd/musiclibdoc/web`、`cmd/musiclibdoc/ui` 读取前端与图标。
4. 生成 `dist/MusicLibDoc-<version>-amd64.fpk`（或 `-arm64.fpk`），并打印 MD5 / SHA256。

FPK 内部仍然是中文显示名「乐库医生」，外层文件名使用 ASCII，方便 GitHub Release 和命令行下载。

## 版本号

发版前用脚本一次性同步 4 处（漏一处会被 `check_version.py` / `release_notes.py` 拦在发布前）：

```bash
python tools/bump_version.py 2.3.20 --summary "这一版修复入库通知重复推送"
python tools/bump_version.py 2.3.20 --summary "……" --dry-run   # 只看计划，不写文件
```

脚本会改：

- `internal/core/helpers.go` 的 `const Version`（`cmd/musiclibdoc/server.go` 的 `VERSION` 只是转引它）
- `fpk/manifest` 的 `version` 与 `changelog` 首段（应用商店里显示的一行）
- `CHANGELOG.md` 新增 `## <version>` 段落骨架，发布前按实际改动补条目（Release 正文直接取这一段）

会拒绝「不大于当前版本」「摘要为空」「段落已存在」「当前版本本身就不一致」四种情况。
建议使用 `v<version>` 作为 Git tag；`python tools/check_version.py` 校验 tag / manifest / 代码三处一致，
`python tools/release_notes.py --check` 校验 CHANGELOG 段落是否存在，两者都在 CI 里跑。

## 发布流程

```bash
git switch main
git pull
# 修改版本号、changelog（脚本会生成骨架），跑测试
python tools/bump_version.py 2.2.16 --summary "这一版的更新摘要"
go test ./...
go vet ./...
git add .
git commit -m "release: v2.2.16"
git tag v2.2.16
git push origin main
git push origin v2.2.16
```

推送 tag 后，GitHub Actions 的 `Release` 工作流会：

- 按 CI 同一口径跑测试（装 ffmpeg，排除 `node_modules`，带覆盖率并过基线）
- 校验版本一致性、`CHANGELOG.md` 段落、文档 / 硬编码 / 前端文案、前端产物是否已重建
- 构建 Linux amd64、Linux arm64、Windows amd64 二进制
- 打包 FPK
- 生成 `SHA256SUMS.txt`
- 用 `CHANGELOG.md` 当前版本段落作为正文，创建 GitHub Release 并上传产物

只想验证发布链路、不发正式版本时，在 Actions 里手动运行 `Release`（workflow_dispatch）：
它会跑完校验、测试、构建与打包，产物作为 Actions artifact 保留 7 天，不创建 Release；
可在 `version` 输入框填要验证的版本号，留空则用仓库当前版本。

## 代码约定

- `gofmt` 格式化 Go 代码。
- 新增文件写入逻辑必须走写入事务（`store.TxWrite` 或 `fix.WriteTextVerified` / `WriteTextLocked`）、做路径边界校验，失败要能回滚或清理半成品；不再引入长期备份。
- 测试不要写死本机路径；用 `t.TempDir()`。
- 不要提交真实 Cookie、账号、NAS 路径、日志、`*.fpk`、`*.exe`。
- 前端保持单页、无构建链；新增依赖前先说明原因。

## 目录说明

| 路径 | 作用 |
| --- | --- |
| `cmd/musiclibdoc/` | 程序入口与依赖装配（`package main`） |
| `cmd/musiclibdoc/main.go` | 启动参数、安装向导动作 |
| `cmd/musiclibdoc/serve.go` | TCP / 网关 Socket 启动 |
| `cmd/musiclibdoc/bootstrap.go` | 跨包回调装配 |
| `cmd/musiclibdoc/embed.go` | 前端与图标 `go:embed` |
| `cmd/musiclibdoc/compat_*.go` | 旧函数名兼容层 |
| `cmd/musiclibdoc/web/` | 前端页面，`go:embed` 进二进制 |
| `cmd/musiclibdoc/ui/` | 桌面图标 |
| `internal/core/` | 纯算法：LRC 解析、繁简转换、匹配打分 |
| `internal/store/` | 配置、曲库、锁与备份 |
| `internal/media/` | 音频标签读写、内嵌封面、M4A 标签与 box 重排 |
| `internal/provider/` | LRCLIB、网易云、QQ 音乐接口 |
| `internal/match/` | 候选打分、专辑槽位、在线别名 |
| `internal/scan/` | 扫描、命名、艺人分组、曲库视图 |
| `internal/albummeta/` | 平台专辑搜索/详情、槽位解析、标签刮削 |
| `internal/fix/` | 本地歌词/标签/改名修复动作 |
| `internal/notify/` | 邮件与企业微信通知 |
| `internal/jobs/` | 任务队列、监听、自动刮削、预览核对 |
| `internal/httpapi/` | HTTP 路由、鉴权、网关、试听缓存 |
| `testdata/parity/` | 等值对照测试数据 |
| `fpk/` | fnOS 安装包覆盖层 |
| `tools/build_fpk.py` | FPK 打包 |

## 回归验证清单

- `go test ./...`
- `go vet ./...`
- 本地启动，登录，扫描一个小目录
- 匹配一首歌并确认备份生成
- 预览 / 编辑 / 保存歌词
- 浅色 / 深色 / 窄屏各看一遍
- 打包 FPK，检查 manifest、图标和二进制都在包内
