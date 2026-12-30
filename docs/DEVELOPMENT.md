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
python tools/run_go_coverage.py     # 全量测试 + 覆盖率报告（默认只提示；--strict 才阻塞）
go vet ./cmd/... ./internal/...
python tools/check_coverage.py coverage.out --targets
python tools/check_docs.py
python tools/check_hardcode.py
python tools/check_i18n.py            # 阻塞：AST 检查词典一致性、t() 静态 key、兼容边界兜底、审计动作码/错误码双向对齐
python tools/check_structure.py       # 工程预算提示：单文件 1200 / 单函数 200 / 单包 200 / 前端 1000（本地默认提示，CI 用 --strict 阻塞）
python tools/test_fpk_permissions.py  # FPK 打包权限位与校验和回归测试（CI 也跑）
python tools/check_dead_exports.py    # 仅前端 TS/TSX：导出了却没有其它模块引用；不检查 Go 导出
python tools/check_module_deps.py     # LAYERS 分层：只允许依赖同层或更低层
python tools/check_primitive_calls.py # 原语禁用调用门禁：os.Rename/fsnotify/EvalSymlinks 不得重新散落
python tools/check_typed_boundaries.py --strict  # 导出面动态 map 门禁：识别 any/interface{}/core.Obj；基线只减不增
python tools/release_notes.py --check # CHANGELOG 当前版本段落必须在
go run ./cmd/musiclibdoc --data-dir ./data --port 8899 --serve
```

打开 `http://127.0.0.1:8899`。首次启动需要一个设置码，本地会在数据目录生成 `setup-code.txt`。

覆盖率检查是**按包 ratchet 的预算**：`tools/coverage_baseline.json` 记每个包的基线，零测试包或基线包消失始终失败，低于基线默认提示、`--strict` 时阻塞；本地 `run_go_coverage.py` 默认带 `--targets` 提示，CI 用 `--strict` 阻断。`-coverprofile` 只统计包内自测，跨包调用不算，所以数字偏低是正常的，别拿它当绝对目标。基线按**各环境最小值**维护：例如 `internal/cue` 依赖 ffmpeg 的用例在缺少 ffmpeg 的环境会 skip，所以 `--write` 默认只降不升；确需上调（比如给 CI 装了 ffmpeg）再加 `--raise-floors`。

`tools/run_go_coverage.py` 固定列出 `./cmd/...` 与 `./internal/...`（不纳入 `node_modules` 里 `flatted` 自带的 Go 代码），带 `-coverprofile` 跑同一批测试，最后调用 `check_coverage.py` 并始终带 `--targets`；默认提示并校验 `targets`，`--strict` 按基线阻塞，`--write --raise-floors` 才允许上调基线。CI 用 `--strict`，见 `.github/workflows/ci.yml` 的 `Test with coverage` 与 `Coverage guard`。`internal/scan` 的软链用例在 Windows 上需要额外权限、会 skip，所以基线按各环境最小值维护；`targets` 记录带 ffmpeg 环境的实测值（`internal/cue` 与 `internal/lossless`），缺 ffmpeg 时只告警不阻塞，严格模式按基线 floor 阻塞。`tools/coverage_baseline.json` 与 `tools/structure_whitelist.json` 的改动都在 `.github/CODEOWNERS` 的 owner 评审范围内，下调基线属于放松门禁，必须人工确认原因，不能用 `--write` 掩盖覆盖率倒退。

`cmd/musiclibdoc` 的 `--version`、向导写配置（`--add-music-dir` / `--set-music-dirs` / `--set-username` / `--set-password` / `--reset-auth`）、网关与 TCP 占坑（`openListeners`）、优雅关闭（`runServers`）都有用例，见 `cmd/musiclibdoc/main_lifecycle_test.go`。`openListeners` 负责按「先 TCP、后网关 Socket」占坑并回收监听器，`runServers` 只接收 `context.Context` 后阻塞，所以进程内能断言「端口冲突不会动网关 Socket」「ctx 取消后端口真的关掉了」。会 `os.Exit` 的分支（写配置失败、端口占用、Socket 权限失败）仍由 E2E 与安装脚本覆盖。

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
python3 tools/build_fpk.py --arch all --build
```

脚本会：

1. 读取 `fpk/manifest` 的 `version`。
2. 重新构建前端 `cmd/musiclibdoc/web/dist`，再交叉编译 amd64 / arm64 二进制到 `build/`（默认不加 `--build` 时要求 `build/MusicLibDoc` 已存在）。
3. 打包 `server/MusicLibDoc`，并从 `cmd/musiclibdoc/web`、`cmd/musiclibdoc/ui` 读取前端与图标。
4. 生成 `dist/MusicLibDoc-<version>-amd64.fpk` 与 `dist/MusicLibDoc-<version>-arm64.fpk`，并打印 MD5 / SHA256。
5. 自动修正 Windows 版 `fnpack` 丢失的 Unix 执行位（`cmd/*` 与 `app.tgz` 内的服务二进制），必要时同步更新 `manifest` 的 MD5、`checksums.json` 与签名；打包末尾会自检权限、校验和与签名，失败即终止。对应回归测试：`python tools/test_fpk_permissions.py`。

FPK 内部仍然是中文显示名「乐库医生」，外层文件名使用 ASCII。FPK 仅用于提交飞牛应用中心上架与本机手动安装，不再上传 GitHub Release。

## 版本号

版本号固定为 `2.3.21`，后续改动不自增；更新内容补在 `CHANGELOG.md` 的 `## 2.3.21` 段落里，并同步 `fpk/manifest` 的 `changelog` 一行摘要。

模块职责、公开接口和门禁性质见 [`docs/MODULES.md`](MODULES.md)。结构检查（`tools/check_structure.py`）是**防碎片化的粗粒度护栏**，不是需要靠硬拆去满足的规范：Go 单文件 1200 行、单函数 200 行、单包 200 个非测试文件、前端 `webapp/src` 单文件 1000 行（`legacyText.ts` 为冻结兼容边界，单独登记）。重构和类型化迁移优先按职责/不变量拆分，不要为了行数预算写出 `part1/part2`、空包或纯转发层；预算放宽正是为了给配置/路径/运行时等唯一实现点留空间。本地默认只提示，CI 用 `--strict` 阻塞极端超限；白名单只登记仍超出现行预算的冻结条目，已不超限的旧条目应删除。

`python tools/check_version.py` 校验 `fpk/manifest` 与 `internal/core/helpers.go` 的 `const Version` 一致（tag 触发时还会校验 tag）；`python tools/release_notes.py --check` 校验 `CHANGELOG.md` 当前版本段落存在；`python tools/check_docs.py` 还会校验每个 `internal` 包都有标准 `// Package` 注释并登记在 `docs/ARCHITECTURE.md` 分层表。CI 的 `test` 任务里实际跑的 Python 检查是：`check_version`、`check_docs`、`check_hardcode`、`check_structure --strict`（阻塞）、`test_fpk_permissions`、`check_dead_exports`（仅前端）、`release_notes --check`、`check_coverage --strict`、`check_module_deps`、`check_primitive_calls`、`check_typed_boundaries --strict`；`check_i18n`（调用 `webapp/scripts/check-i18n.mjs` 做 TypeScript AST 检查：词典 key/占位符一致、英文值残留中文阻塞、`t()` 必须静态语义 key、兼容边界中文有旧词典兜底、审计动作码与错误码双向对齐）在已安装 webapp 依赖的 `frontend` 任务里运行（见 `.github/workflows/ci.yml`）。前端 CI 构建后用 `git status --porcelain --untracked-files=all -- cmd/musiclibdoc/web/dist` 校验产物（`release.yml` 同样校验），既看已跟踪差异也看未跟踪新资产；根 `package.json` 的 `Root lint` 步骤已改名 `ESLint config self-check`，只校验根 ESLint 配置本身，`webapp` 未接 ESLint。Linux 还会跑 `staticcheck` 和 `go test -race -shuffle=on ./internal/jobs ./internal/scan ./internal/store/... ./internal/httpapi`；普通测试也带 `-shuffle=on`，`gosec` 作为本地发版前复核项。

前端（`webapp/`）没有接 ESLint，但已有单元测试：`npm test`（vitest）跑 `src/**/*.test.ts(x)`，目前 50 个测试文件、321 个用例（以 `npm test` 输出为准）。覆盖率用 `npm run coverage` 出报告并启用最低阈值（行/语句 96%、分支 85%、函数 73%，低于阈值失败；`vitest.config.ts` 合并 Vite 配置，测试环境仍按各文件头的 `// @vitest-environment` 切换）。纯函数、i18n 运行时与请求层 74 例：`views/settings/model.test.ts`（30 例，覆盖默认值与只写字段清空、脏段保存、按段过滤与空值不下发、合并脏段）、`views/album/lyricsPreview.test.ts`（4 例，覆盖分页百分比、歌词页元信息与可挑选行）、`ui/anchoredMenu.test.ts`（4 例，覆盖菜单锚点定位）、`api/client.test.ts`（8 例，覆盖 GET 超时、网络错误与 502 的重试策略、`waitJob` 在途取消返回 `null`，以及 `detail_code` 到英文错误明细的映射）、`api/client.extra.test.ts`（17 例，覆盖请求体/方法封装、非 JSON 与解析兜底、401/取消/超时重试、纯文本读取、任务轮询与结论文案）、`App.test.ts`（3 例，覆盖 `/dirs` 路由的只读访客重定向）、`views/album/common.test.ts`（2 例，覆盖手动写入租约文案）、`i18n/index.test.ts`（6 例，覆盖严格 `t(key, vars)` 中英文格式化、未提供占位符保留、`formatText` 同名多占位符替换、issue/审计动作/API 错误回退、`detail_code` 单独出现时回填 detail 系列与 `initI18n`）。组件与状态层交互 244 例：`components/feedback.test.tsx`（1 例，覆盖 `JobBar` 只读门控与取消请求）、`components/hooks.test.tsx`（3 例，覆盖任务轮询的 404 永久错误停止、5xx 退避重试与取消场景）、`components/spectrum.test.tsx`（1 例，覆盖非法频谱数据的容错）、`components/overlay.test.tsx`（1 例，覆盖 `MoreMenu` 菜单 key 去重）、`views/StatsView.test.tsx`（2 例，覆盖统计加载失败提示与重试、批量修复重复提交锁与二次确认）、`views/album/CandidatePicker.test.tsx`（1 例，覆盖候选保存载荷与失败 toast）、`views/album/LyricEditor.test.tsx`（7 例，覆盖偏移后重载成功/失败提示、偏移量为 0、未保存修改确认）、`views/SettingsView.test.tsx`（2 例，覆盖音乐库分段保存载荷与只读访客隐藏保存入口）、`views/settings/Panels.test.tsx`（2 例，覆盖外链 `javascript:` 拒绝与 `https` 放行）、`views/PendingView.test.tsx`（3 例，覆盖截断提示与行级入库锁去重）、`views/PendingView.actions.test.tsx`（7 例，覆盖目录过滤与加载空态、冲突/失败徽标与只读隐藏写操作、选择与批量改标签、整批整理、改路径入库、单条入库各状态提示）、`views/IntakeView.test.tsx`（11 例，覆盖加载更多按 id 去重、截断提示等）、`login/Login.test.tsx`（1 例，覆盖登录请求 45 秒超时中断）、`App.test.tsx`（1 例，中英文切换即时生效）、核心视图回归 35 例：`views/AlbumsView.test.tsx`（8 例，筛选/搜索/全选批量/分页/只读/详情入口/超 300 张批量不截断/URL 状态同步/所选专辑无损检测）、`views/AlbumDetail.test.tsx`（4 例，详情展示/匹配/整张修复与解除匹配/只读）、`views/DirsView.test.tsx`（8 例，目录筛选/搜索/错误重试/批量修复/快速改标签/分页/只读/URL 状态同步）、`views/JobsView.test.tsx`（7 例，任务状态/取消日志/扫描强制应用/恢复/重试续扫/快捷操作/只读）、`views/LosslessView.test.tsx`（5 例，计数展示/筛选分页/错误重试/重新检测/只读）、`views/CueView.test.tsx`（4 例，空与错误/分割/写标签/只读）、专辑弹窗与标签编辑回归 23 例：`views/album/AlbumTagEditor.test.tsx`（4 例，预检载荷/无变化/写入成功失败/partial 超时）、`views/album/TagEditor.test.tsx`（5 例，字段预填/预检全字段/写入与异常/封面上传撤销/超 12MB 拒绝）、`views/shared/TagEditorModal.test.tsx`（6 例，单个差异提交/无变化与缺 src/成功提示与异常/批量公共字段与空值拦截/批量部分失败）、`views/album/AlbumPreviewModal.test.tsx`（5 例，自动预览任务/对比明细与勾选/覆盖曲目/失败重试与进度/空状态与下载失败）、`views/album/LyricsListModal.test.tsx`（4 例，无专辑报错/多专辑合并与错误汇总/展开与下载/请求失败与下载失败）、试听与专辑弹窗及状态层回归 42 例：`components/audition.test.tsx`（6 例，原文歌词加载与原文优先/音量记忆与滑杆/点击与键盘跳转/播放跟随与当前句/打点平移与保存或失败/只读隐藏打点/显示歌词回落与空错误态/切换曲目重置滚动）、`views/AlbumExtra.test.tsx`（8 例，版本查询与平台过滤/采用版本载荷与失败/手动改名回车查询与空版本/刮削预览明细与逐首写入/未匹配与加载失败/写入 partial·失败明细·无变化·异常/歌词预览加载编码转码与错误）、`stores/library.test.ts`（9 例，曲库骨架加载与失败/旧请求不覆盖/配置加载与失败/刷新统计与 revision/复用已有统计不再请求 status/并发刷新/目录树聚合与根目录过滤）、`stores/auth.test.ts`（3 例，初始只读与角色切换/并发探测复用/指数退避重试与恢复）、`stores/status.test.ts`（7 例，任务选择器与进度/刷新失效与在线状态/相同快照跳过写入/待整理未加载不触发刷新/并发刷新/活动与空闲轮询及可见性暂停）、`stores/ui.test.ts`（4 例，主题主色透明度初始化与样式应用/非法值回落与重置/语言切换/提示条自动消失）、`trackActions.test.ts`（7 例，菜单权限与标记文案/修复·刮削·重命名/内嵌歌词写入与导出确认/单曲与批量标记），设置与登录流程回归 36 例：`views/settings/NetPanels.test.tsx`（7 例，接口体检/来源探测与 Cookie 检测·保存·清除）、`views/settings/SectionAccount.test.tsx`（7 例，账号端口展示/改密与退出/测试通知/通知配置保存/只读隐藏）、`views/settings/RegionsPanel.test.tsx`（6 例，地区分配加载与筛选/手工分类与回滚/识别·重查·忘记确认/AliasSuggest 任务轮询与追加）、`login/Login.flows.test.tsx`（17 例，体检分流与配置损坏恢复/首次登录与改密校验/普通登录与首次设置/语言切换），设置动作面板与频谱绘制回归 30 例：`views/settings/Panels.actions.test.tsx`（19 例，目录体检/缓存清理/日志/扫描诊断/目录统计/更新/配置恢复/封面诊断）、`views/settings/Sections.forms.test.tsx`（5 例，网络与 Cookie/别名合并/自动刮削状态轮询/整理规则表单）、`components/Spectrum.draw.test.tsx`（6 例，曲线与时频图绘制/页签切换/单帧缓存/错误与切曲目中止），应用外壳、歌词编辑器分支与工具状态层补充 33 例：`App.shell.test.tsx`（16 例，只读访客重定向与入口隐藏/顶栏统计·主题语言·离线提示/扫描与全量重扫菜单及关闭路径/扫描进度与任务条/全自动整理成功失败/歌手·目录·待整理·CUE·入库侧栏与手机抽屉）、`views/album/LyricEditor.extra.test.tsx`（4 例，摘要与全文加载失败及无 .lrc 提示/乱码样本与元数据/预检与正式保存/查找替换·保存失败·重载与偏移失败/离开页拦截与负偏移确认）、`stores/tools.test.ts`（13 例，待整理·音轨分割·最近入库加载与错误保留清空/过期响应丢弃/加载更多去重与 has_more/路径分组与 key 兜底），组件测试使用文件级 `// @vitest-environment jsdom` 和 `@testing-library/react`，不影响 node 环境的纯函数测试。改设置页、菜单定位、请求重试或只读门控逻辑先改测试再改实现。其余把关：`tsc -b`（`noUnusedLocals` + `strict`）、`check_i18n.py`、`check_dead_exports.py`，以及 CI 的「`web/dist` 必须与源码一致」。`tools/test_e2e.py` 是 Go 版的端到端自测（真起进程、真扫描、需要 ffmpeg），手测用，没进 CI。

## 发布流程

```bash
git switch main
git pull
# 修改 CHANGELOG.md 的 2.3.21 段落（以及 fpk/manifest 摘要）
go test ./cmd/... ./internal/...
go vet ./cmd/... ./internal/...
git add .
git commit -m "feat: 2.3.21 更新说明"
git push origin main
```

推到主分支后，GitHub Actions 只运行测试、静态检查与前端构建校验，不创建 GitHub Release、不上传 FPK。

更新分发走飞牛应用中心：

1. 本地执行 `python3 tools/build_fpk.py --arch all --build` 生成并自动签名 amd64 / arm64 两个 FPK（不要加 `--legacy`：它会跳过 fnpack 且不签名）。
2. 提交飞牛开发者中心审核上架；用户从 fnOS 应用中心更新。
3. 软件内「设置 → 更新与恢复」只显示当前版本、项目地址与「请前往飞牛应用中心检查更新」的提示，不再联网查询 GitHub Release。

## 代码约定

- `gofmt` 格式化 Go 代码。
- 新增文件写入逻辑必须走写入事务（`store.TxWrite` 或 `fix.WriteTextVerified` / `WriteTextLocked`）、做路径边界校验，失败要能回滚或清理半成品；不再引入长期备份。
- 测试不要写死本机路径；用 `t.TempDir()`。
- **测试专用入口按作用域分两个文件，不要新建 `export.go` 之类的「导出垃圾场」**：
  - 只被**同包**测试用到 → 放 `<pkg>/export_test.go`。文件名以 `_test.go` 结尾，生产构建完全不含。
  - 被**跨包**测试用到（`cmd/musiclibdoc` 的集成测试在 `package main`，拿不到 `_test.go` 里的符号）→ 放 `<pkg>/testing.go`，并在文件头写明「生产路径不调用」。这些函数没有任何生产调用点，链接器会在构建时丢弃，不进二进制（可用 `go tool nm build/MusicLibDoc | grep 符号名` 验证为零）。
  - 生产代码真要跨包用的访问器/常量，一律**在定义处直接导出**，不在测试文件里做转发壳；两套变量（小写实现 + 导出别名）更是禁止，改一边忘另一边就会静默走错路径。
  - 测试本身能放进被测包就放进被测包（优先 `package <pkg>_test` 黑盒测试；需要白盒时 `package <pkg>`），这样内部实现可以直接调用，不必为测试造任何导出壳。只有入口确实在 `package main`（要跑真实启动流程、`go:embed` 资源、参数/装配/鉴权集成）时才留在 `cmd/musiclibdoc`，这类测试一旦发现自己只是在转调某个 internal 包的内部函数，就该搬回那个包。目前 `cmd/musiclibdoc` 只保留 `main_lifecycle`、`auth_setup`、`gateway`、`security`、`hardening_regression`、`review_fixes`、`regression`、`startup_cover`、`socket_alive`、`cpuprofile`、`data_dir` 这些入口/集成类测试；纯领域测试已迁回对应包。
- 不要提交真实 Cookie、账号、NAS 路径、日志、`*.fpk`、`*.exe`。
- **SQLite 结构版本（`PRAGMA user_version`）现在到 v9**：v3 加 `lossless_level`，v4 加扫描断点表，v5 给曲库列表加 `album_dir_norm` 生成列 + `idx_tracks_dir_norm` / `idx_tracks_order` 两条索引，v6 加关键词检索列 `search_norm`，v7 把 `search_norm` 的口径扩到全角→半角折叠（`core.FoldWidth`，与 `PSim` 同一份实现），v8 给关键词检索补 FTS5 trigram 虚拟表 `tracks_fts` 与增/删/改三个同步触发器，旧库升级时在事务内建表并 `rebuild` 一次；v9 把更新触发器改成 `WHEN old.search_norm IS NOT new.search_norm`，改标记/歌词/无损结论不再重写 trigram（v8 旧库只替换触发器，不重建 FTS 表/索引）。
  - `search_norm` 是写入时由 Go 算好的归一化文本（`internal/store/repo/repo_sqlite_search.go` 的 `searchNormText`，口径必须与内存回退 `matchBaseTrack` 逐字一致）。不要改回 SQL 里的 `LOWER()`：SQLite 的 lower 只折叠 ASCII，俄文/德文/希腊文标题用小写关键词会搜不到。旧库打开时 `ensureSearchNorm` 自动补列并分批回填（只处理 NULL 行，幂等）；从 v6 升到 v7 时 `migrateSearchNormWidth` 按 `tkey` 游标分批重算全表（跑完才写 `user_version`，中途中断下次继续）。`tracks_fts` 是外部内容表（`content='tracks'`，`tokenize='trigram'`），由触发器随 `search_norm` 增删改同步；trigram 要求关键词至少 3 个字符，1~2 字（如两字中文）和无目录条件以外的过滤仍走 `LIKE`。查当前库是否具备表和 3 个触发器才走 FTS，极端环境无 FTS5/trigram 时记录 WARN 并回退 LIKE，不阻断启动。版本号统一由 `ensureSchemaVersion` 写，别再在每个 ensure* 里顺手提版本。结构升级一律写在 `internal/store/repo/repo_sqlite_index.go` 的 `ensureQueryIndexes` 里，表达式口径（`albumDirNormSQL` / `trackOrderSQL`）在 `internal/store/repo/repo_sqlite_query.go`，排序索引由 `trackOrderTerms` 派生，禁止另写一份 ORDER BY。生成列不能进 `trackColumns`（INSERT 会带上它），判存在性要用 `pragma_table_xinfo` 而不是 `PRAGMA table_info`（后者不列生成列）。FTS 分支的 `pageFilter.fts` 决定 `trackScanFrom` 不加 `NOT INDEXED`，让外层按 `INTEGER PRIMARY KEY (rowid=?)` 反查；`internal/store/repo/repo_sqlite_browse_index_test.go` 盯着「目录过滤走 `album_dir_norm` 索引」「翻页走 `idx_tracks_order`」「关键词搜索不退化成按索引逐行回表」；`internal/store/repo/repo_sqlite_fts_test.go` 盯着 FTS 随写入维护、>=3 字查询计划走 `tracks_fts` 且按 rowid 反查、v7/v8 旧库升级正确。分页 total 与无损分布按「DataVersion + 仓库写入代数 + 目录/关键词/筛选」缓存在 `sqliteRepo.pageCache`，翻页不重复扫；仓库写入必须递增 `writeRev`。
  - 列表页骨架由 `store.SkeletonLibraryBuilder` 直接构建（`scan.buildSkeletonLibrary`），不先拼十万首完整 `TrackView` 再裁剪；装配层注入类型化的 `scan.TrackListReadOnly`，扫描视图装配层用 `model.Track.Obj(true)` / `ObjExact(true)` 浅层复用 raw 嵌套值（只允许只读视图与落库编码使用）。`compact=1` 时不生成 `track_ids`/`merged_ids` 以及艺人下的 `albums`/`album_ids`，`records` 编码走 `encodeTrackRow` 时不要再对整条记录做无用的 `json.Marshal`。
- 前端为 React + Vite 单页 SPA（`webapp/`），构建产物 `cmd/musiclibdoc/web/dist` 需要入库供 `go:embed` 使用；新增依赖前先说明原因。

## 目录说明

| 路径 | 作用 |
| --- | --- |
| `cmd/musiclibdoc/` | 程序入口与依赖装配（`package main`） |
| `cmd/musiclibdoc/main.go` | 启动参数、安装向导动作 |
| `cmd/musiclibdoc/serve.go` | TCP / 网关 Socket 启动 |
| `cmd/musiclibdoc/bootstrap.go` | 跨包回调装配 |
| `cmd/musiclibdoc/embed.go` | 前端与图标 `go:embed` |
| `cmd/musiclibdoc/web/` | 前端构建产物，`go:embed` 进二进制 |
| `cmd/musiclibdoc/ui/` | 桌面图标 |
| `internal/core/` | 纯算法：LRC 解析、繁简转换、匹配打分 |
| `internal/model/` | 类型化实体（Track/Album/Library）与 Obj 边界转换 |
| `internal/naming/` | 专辑名、数字、艺人名归一规则 |
| `internal/atomicfs/` | 原子改名等文件系统原语 |
| `internal/storage/` | 目录健康探测、离线/权限分类、跨盘搬移 |
| `internal/store/` | 配置、会话、审计、锁与路径/仓储门面 |
| `internal/store/path/` | 音乐根分类、真实路径边界、RootPolicy 与软链白名单 |
| `internal/store/repo/` | 曲库持久化：JSON/SQLite 仓储、迁移、分页检索、断点修复 |
| `internal/library/` | 曲目读取、批量落盘、歌词路径校验、试听路径自愈 |
| `internal/media/` | 音频标签读写、内嵌封面、M4A 标签与 box 重排 |
| `internal/tagio/` | 音频格式能力表与标签字段约定 |
| `internal/avio/` | ffmpeg / ffprobe 适配 |
| `internal/playback/` | 试听规格探测、转码判定、FLAC/M4A 预处理 |
| `internal/lyrics/` | 歌词读取/编码识别、LRC 摘要与双语合并 |
| `internal/provider/` | LRCLIB、网易云、QQ 音乐、酷我、酷狗接口 |
| `internal/match/` | 候选打分、专辑槽位、在线别名 |
| `internal/scan/` | 扫描、命名、艺人分组、曲库视图 |
| `internal/albummeta/` | 平台专辑搜索/详情、槽位解析、标签刮削 |
| `internal/auditmeta/` | 操作审计动作码与文案 |
| `internal/fix/` | 本地歌词/标签/改名修复动作 |
| `internal/lossless/` | 真假无损判据与频谱分析 |
| `internal/cue/` | CUE 分轨解析与切轨 |
| `internal/organize/` | 待整理曲目规划与落位 |
| `internal/intake/` | 入库账本 |
| `internal/intent/` | 跨介质写入意图日志（只记账、启动只读核对） |
| `internal/notify/` | 邮件与企业微信通知 |
| `internal/seed/` | 内置歌手/别名清单 |
| `internal/envkeys/` | 环境变量名常量 |
| `internal/sysids/` | Unix 属主诊断信息 |
| `internal/trimapi/` | 飞牛网关 ACL 客户端 |
| `internal/jobs/` | 任务队列、监听、自动刮削、预览核对 |
| `internal/app/` | 曲库读模型、单曲/批量标记写入 |
| `internal/httpapi/` | HTTP 路由、鉴权、网关、静态资源、试听响应 |
| `testdata/parity/` | 等值对照测试数据 |
| `fpk/` | fnOS 安装包覆盖层 |
| `tools/build_fpk.py` | FPK 打包 |

## CUE 恢复清单

CUE 覆盖/续切在数据目录 `cue-recovery/` 写恢复清单（状态 `pending` / `publishing` / `published` / `rollback`，提交前记录待发布文件大小与修改时间）。启动和切分前会按状态自动恢复：`publishing` 且 `.mldpart-*` 临时文件已消失时，核对正式文件大小与修改时间是否与清单一致，一致才按已发布收敛并清理旧备份，不一致视为提交窗口里出现的冲突文件，保留旧备份待人工确认；正式目标缺失时把 `.mldbak-*` 备份改名回正式名并清理残留 `.mldpart-*`；损坏 JSON、非法路径配对或未知状态隔离为 `*.bad-*` 并告警。回滚冲突等需要人工确认的情况会保留清单、正式文件和旧备份，启动日志打印三者的绝对路径：确认保留正式文件时手动删除 `.mldbak-*` 旧备份和对应 `cue-recovery/*.json`；确认恢复旧备份时先移走正式文件再重启应用。

## 回归验证清单

- `go test ./cmd/... ./internal/...`
- `go vet ./cmd/... ./internal/...`
- 本地启动，登录，扫描一个小目录
- 匹配一首歌并确认歌词/标签写入与失败回滚正常
- 预览 / 编辑 / 保存歌词
- 浅色 / 深色 / 窄屏各看一遍
- 打包 FPK，检查 manifest、图标和二进制都在包内
