# 架构说明

> 文档分工：本文只描述运行时分层、依赖方向和主要数据流；模块规范、门禁口径与当前模块清单以 [MODULES.md](MODULES.md) 为准；重构状态、验证基线与例外以 [REFACTORING.md](REFACTORING.md) 为准；历史决策见 [adr/](adr/)，`docs/archive/` 仅作历史追溯，不作为现状依据。
>
> 结构规范化（阶段 1–6）已收口：单一持久化聚合 `codec.TrackRecord`、核心 `model.Track`（按组匿名字段嵌入 `model/state`）、纯读模型 `readmodel`、HTTP 按用例调用 `app` 8 个服务、全局状态显式注入。字段所有权与编码契约以 [TRACK_OWNERSHIP.md](TRACK_OWNERSHIP.md)、[TRACK_CODEC_CONTRACT.md](TRACK_CODEC_CONTRACT.md) 为准，实施与验证状态见 `REFACTORING.md`；后续停止继续拆包和新增抽象层，按这些边界维护。

## 总览

```text
浏览器 / 飞牛桌面 iframe
        │
        ▼
飞牛统一网关 /app/MusicLibDoc/
        │  $TRIM_APPDEST/app.sock -> $TRIM_PKGVAR/app.sock
        ▼
MusicLibDoc（Go 单文件）
├── HTTP API / 静态页面
├── 应用服务层（8 个用例服务：读模型构建/缓存（纯投影与脱敏在 readmodel）、标签/歌词/整理/入库/媒体/配置/诊断）
├── 扫描与检测
├── 歌词源适配（LRCLIB / 网易云 / QQ 音乐 / 酷我 / 酷狗）
├── 候选打分与选择
├── 本地修复与内嵌歌词
├── 后台任务队列
└── 数据目录
    ├── config.json
    ├── tracks.sqlite（默认曲库索引；JSON 回退时为 tracks.json）
    ├── backups/（仅升级时保留上一版二进制）
    ├── audit.jsonl
    └── MusicLibDoc.log
        │
        ▼
NAS 音乐库（只读写配置范围内的音频 / .lrc）
```

## 为什么是 Go 单文件

- NAS 上不需要 Python 运行时和第三方库。
- 部署只有一个二进制，升级和回滚简单。
- 前端通过 `go:embed` 打进二进制，静态资源和版本绑定。
- 默认不监听公网；FPK 下通过 Unix Socket 接入飞牛网关。

## 源码分层

运行时仍是单个二进制，但源码按依赖方向分层，编译期由包边界强制执行：

| 层 | 位置 | 职责 | 允许依赖 |
|---|---|---|---|
| 0 纯算法/常量 | `internal/core` | 歌词解析、繁简转换、拼音相似度、匹配打分、通用取值 | 仅标准库 |
| 0 纯算法/常量 | `internal/artistkey` | 艺人分组归一化（繁转简、乐队后缀、英文冠词与分组键），供扫描与平台适配共享 | `core` |
| 0 纯算法/常量 | `internal/naming` | 专辑名清理、数字转换、专辑/分盘目录判断、音频名判重与专辑展示名、艺人名归一 | 标准库、`core`、`artistkey` |
| 0 纯算法/常量 | `internal/atomicfs` | no-replace 改名、目录标识与遍历去重等文件系统原语 | 仅标准库/平台包 |
| 0 纯算法/常量 | `internal/fswalk` | 目录遍历、目录软链跟进/白名单回调、目录身份去重与跳过策略 | `atomicfs` |
| 0 纯算法/常量 | `internal/pathguard` | 路径真实路径解析原语（唯一允许直接调用 `filepath.EvalSymlinks` 的叶子层入口） | 标准库 |
| 0 纯算法/常量 | `internal/filetx` | 同目录 staged 写入、写入前留底与失败还原、发布/不可覆盖/覆盖交换策略 | `atomicfs`、`core` |
| 0 纯算法/常量 | `internal/jobruntime` | 后台任务命名独占槽位、fencing lease、TTL/排队租约、心跳集合、状态迁移表与看门狗策略 | 仅标准库 |
| 0 纯算法/常量 | `internal/auditmeta` | 操作审计动作码与中文展示文案 | 仅标准库 |
| 0 纯算法/常量 | `internal/envkeys` | 运行环境变量名常量 | 仅标准库 |
| 0 纯算法/常量 | `internal/sysids` | 试听诊断用 Unix 属主信息 | 平台包 |
| 0 纯算法/常量 | `internal/tagio` | 音频格式能力表与标签字段约定 | 纯数据/规则 |
| 0 纯算法/常量 | `internal/trimapi` | 飞牛开放 API 最小后端客户端 | 标准库、飞牛 Unix Socket |
| 1 文件/清单/原语 | `internal/storage` | 目录可读/可写探测、离线/只读/权限分类、跨盘 no-replace 搬移 | 标准库、`atomicfs` |
| 1 文件/清单/原语 | `internal/seed` | 歌手地区、别名清单 | `naming` |
| 1 文件/清单/原语 | `internal/avio` | ffmpeg/ffprobe 路径发现、命令构造与带超时执行 | `envkeys` |
| 1 文件/清单/原语 | `internal/lyrics` | 歌词读取/编码识别、LRC 摘要、保存目标/偏移、双语合并 | `core`、`model` |
| 1 文件/清单/原语 | `internal/model` | Track/Issue/Album/Library 等领域类型与值对象；核心字段与按组匿名嵌入的 `model/state` 状态组，不持有持久化编解码实现，旧记录转换见 [TRACK_CODEC_CONTRACT.md](TRACK_CODEC_CONTRACT.md) | `core`、`model/presence`、`model/state` |
| 1 文件/清单/原语 | `internal/model/presence` | 历史记录出现位掩码叶子包（model 与 codec 共享常量，不落库、不输出 JSON） | 标准库 |
| 1 文件/清单/原语 | `internal/model/state` | 曲目状态值类型与匿名嵌入分组（Issue/Verify/Compare/Lossless/Manual/NoteParams 及各状态组）；不持有 Track 身份/路径，不反向依赖 model | `core`、`model/presence` |
| 1 文件/清单/原语 | `internal/dirprobe` | 目录可读/可写探测引擎：fswalk 遍历、storage 探测与失败归类；无全局状态，日志/取消/进度/软链白名单经 Options 显式注入 | `atomicfs`、`fswalk`、`storage`、`pathguard` |
| 1 文件/清单/原语 | `internal/providerkeys` | 在线平台配置键静态目录（顺序、Cookie 键、缺键即关标记），供 store 与 provider 共用，无运行期全局注入 | 标准库 |
| 1 文件/清单/原语 | `internal/albumslot` | 专辑槽位映射算法（本地曲目对齐平台曲目表、按时长精修），供 albummeta 与 match 共享 | `core`、`model`、`naming` |
| 2 状态/媒体/仓储 | `internal/store` | 配置、会话码、操作审计、缓存与锁（视图构建器经缓存实例显式安装）；路径策略与曲库仓储门面及类型别名；目录体检状态机委托 `internal/dirprobe` | 低层 0/1 + 同层 `internal/store/repo`、`internal/store/path` |
| 2 状态/媒体/仓储 | `internal/trackissue` | 曲目问题列表读写、问题码标签映射、状态重算与重命名开关缓存 | `model`、`store` |
| 2 状态/媒体/仓储 | `internal/tracksig` | 曲目与旧版签名规则：扫描签名、存储签名匹配、旧秒级签名迁移纯函数 | `core`、`model` |
| 2 状态/媒体/仓储 | `internal/trackstate` | 人工标记/联网核对/歌词比对结论重新挂回曲目与占位歌词写入 | `model`、`naming`、`core`、`store`、`trackissue`、`tracksig` |
| 2 状态/媒体/仓储 | `internal/model/codec` | 曲目持久化/旧记录 codec 边界：承接 `TrackRecord`、`Track`/Album/Library/Issue 的 `Obj/FromObj`、`MarshalJSON`、出现位桥接与三方合并；模型字段分组见 [TRACK_CODEC_CONTRACT.md](TRACK_CODEC_CONTRACT.md) | `core`、`model`、`model/presence`；不依赖流程/编排包 |
| 2 状态/媒体/仓储 | `internal/store/path` | 音乐根分类、真实路径边界、RootPolicy 与软链白名单；白名单快照与版本由子包持有 | 低层 0：`atomicfs`、`pathguard` |
| 2 状态/媒体/仓储 | `internal/store/repo` | 曲库持久化：JSON/SQLite 仓储、迁移、分页检索、扫描断点与坏行修复；宿主依赖经 `Hooks` 注入 | 低层 0/1：`core`、`model`、`model/codec`、`atomicfs`、`envkeys` |
| 2 状态/媒体/仓储 | `internal/media` | 标签读写（`audioCodecs` 统一格式入口与写前/回退钩子）、内嵌封面缩略图、M4A box 重排 | `atomicfs`、`core`、`envkeys`、`filetx`、`pathguard`、`store`、`tagio` |
| 2 状态/媒体/仓储 | `internal/library` | 曲目读取、批量落盘、歌词路径校验、试听路径自愈 | `core`、`fswalk`、`media`、`model`、`model/codec`、`store`、`tagio` |
| 3 扫描/匹配/处理 | `internal/intake` | 入库账本事件记录 | 低层 |
| 3 扫描/匹配/处理 | `internal/intent` | 跨介质多步写入的意图记账与启动只读核对 | `core`、`filetx`、`store` |
| 1 文件/清单/原语 | `internal/albumview` | 专辑展示纯规则：曲目按碟号/曲号/文件名排序、单曲专辑判定 | `model`、`naming` |
| 3 扫描/匹配/处理 | `internal/artistmeta` | 歌手解析、别名归一、专辑艺人投票、专辑分组与回退专辑名归并 | `core`、`artistkey`、`model`、`seed`、`store` |
| 3 扫描/匹配/处理 | `internal/coverlib` | 封面目录查找缓存、内容寻址哈希与容量配置、封面 URL、旧库封面引用批写、内嵌封面路径选择/按需读取与专辑封面索引、封面引用统计与 GC | `albumview`、`core`、`model`、`media`、`store` |
| 0 基础/叶子 | `internal/scanstats` | 扫描运行累计计数与最近一次摘要（原子计数快照，供扫描流程与 /debug/metrics 共用） | 标准库 |
| 3 扫描/匹配/处理 | `internal/scan` | 目录遍历、歌词配对、并发池、单曲分析、结果收口 | `albumview`、`artistkey`、`artistmeta`、`atomicfs`、`core`、`coverlib`、`envkeys`、`fswalk`、`library`、`media`、`model`、`model/state`、`naming`、`scanstats`、`storage`、`store`、`trackissue`、`tracksig`、`trackstate` |
| 3 扫描/匹配/处理 | `internal/provider` | LRCLIB / 网易云 / QQ 音乐 / 酷我 / 酷狗的检索、歌词、封面与 Cookie 能力 | `core`、`artistkey`、`model`、`naming`、`store`、`providerkeys` |
| 3 扫描/匹配/处理 | `internal/playback` | 音频规格探测、转码判定、选源、FLAC 去封面、M4A faststart、试听缓存 | `atomicfs`、`avio`、`envkeys`、`media` |
| 3 扫描/匹配/处理 | `internal/notify` | 邮件与企业微信通知、通知开关判定 | `core`、`provider`、`store` |
| 3 扫描/匹配/处理 | `internal/lossless` | PCM 判据、频谱分析与真假无损判定 | `core`、`avio` |
| 3 扫描/匹配/处理 | `internal/cue` | CUE 分轨表解析、标签与 ffmpeg 切轨 | `atomicfs`、`avio`、`core`、`filetx`、`media`、`model`、`storage`、`store`、`tagio` |
| 4 匹配 | `internal/match` | 候选打分、专辑曲目槽位、在线歌手别名 | `core`、`store`、`provider`、`artistmeta`、`albumdetail`、`albumslot`、`library` |
| 4 匹配 | `internal/albumdetail` | 跨平台专辑详情解析与缓存（按 source+id 成功 12 小时/失败 10 分钟，空曲目按失败处理），供 match 与 albummeta 共用 | `core`、`provider` |
| 5 业务编排 | `internal/albummeta` | 平台专辑搜索、匹配结果组装、槽位解析、标签刮削 | 低层 |
| 5 业务编排 | `internal/fix` | 歌词/标签/改名等本地修复动作 | 低层 |
| 5 业务编排 | `internal/organize` | 待整理曲目规划、校验与落位执行 | 低层 |
| 5 纯读模型 | `internal/readmodel` | 曲库/专辑/曲目视图 DTO、JSON 视图转换、访客路径与备注脱敏、配置/任务快照投影（纯函数，不访问存储） | `core`、`model`、`model/codec`、`intake`、`provider`（不得依赖 `app`/`httpapi`/`jobs`/`store`/`scan`） |
| 6 任务/应用 | `internal/jobs` | 任务状态机、扫描槽位 lease/fencing、任务队列、监听、自动刮削 | 低层 + `library` |
| 6 任务/应用 | `internal/app` | 应用组合根 + 按用例服务：`CatalogService`（曲库/统计/读模型缓存）、`TracksService`（标记/标签/专辑元数据写入）、`LyricsService`（歌词预览/编辑/保存/偏移/候选）、`OrganizeService`（CUE/整理预览缓存/整理落位/整理后索引同步）、`IntakeService`（最近入库/撤销/忽略/确认/移动/账本维护）、`MediaService`（封面 GC/播放缓存/无损/频谱）、`ConfigService`（配置保存恢复/端口/地区规则/通知测试）、`DiagService`（诊断/目录探测/日志/Cookie、网络与平台探测） | 低层 + `library` + `readmodel` |
| 7 传输 | `internal/httpkit` | HTTP 协议工具：JSON 响应编码、统一错误响应体（含标签编辑失败详情映射）、ETag 与可缓存 JSON 响应（小容量 LRU + 条件 304）、返回值式 handler 适配 | `app`、`core`、`model` |
| 7 传输 | `internal/httpapi` | 路由、鉴权、网关、静态资源、试听响应；依赖从 `Server` 字段注入 | 低层 |
| 入口 | `cmd/musiclibdoc`（`package main`） | 参数解析、一次性管理动作、依赖装配 | 以上各层 |

依赖方向严格单向：`cmd → httpapi → app/jobs`；`app/jobs → library`；`jobs → fix/albummeta → scan/match → media/provider → store → storage → atomicfs`，且 `library → media/store/core`。`readmodel` 是层 5 纯读模型包，只允许依赖 `core`/`model`/`model/codec`/`intake`/`provider` 与标准库，不允许回引 `app`/`httpapi`/`jobs`/`store`/`scan`；视图缓存与构建编排留在 `app`。`storage` 不读配置、不碰曲库，只接收路径；诊断日志尾读与整库问题 CSV 导出由 `app.DiagService` 负责，`httpapi` 只做权限检查与下载响应头。跨层只通过 `bootstrap.go` 中的回调和少量注入点连接，`internal` 包不反向引用 `main`。

依赖边界由门禁脚本 `tools/check_module_deps.py` 校验：`LAYERS` 声明每个包的层级，只允许依赖同层或更低层，新包不声明层也会失败，CI 每次都会执行。`internal/model/codec` 声明显式层级并按 [TRACK_CODEC_CONTRACT.md](TRACK_CODEC_CONTRACT.md) 只依赖领域/状态类型，不反向依赖流程包；`model` 不依赖 `codec`；`model` 根包不再保留旧 codec 入口，持久化与旧记录转换统一走 `model/codec`。`provider` 的纯字符串规则放在 `naming`，`scan` 的内置清单放在 `seed`，`app` 的曲目读写走 `library`，`jobs` 直调 `library.Tracks`。`model/state` 为状态值叶子包，`tracksig` 为签名规则纯函数包，`trackstate` 为人工标记/核对结论应用包，`dirprobe` 为目录探测引擎，`pathguard` 为路径解析原语（均已在分层表登记）。`app.Service` 仅作组合根持有八个用例服务，各服务通过共享 `serviceCore` 访问曲目仓储，不再把 93 个公开用例方法堆在单一对象上；包级导出只剩 `New`、`NewWithTracks`、`InstallLibraryViewBuilders` 三个入口，HTTP 生产代码不再调用 `app.<命令函数>`。`provider.Runtime` 由 `store` 类型化配置快照构造（`provider.NewRuntime(store.LoadConfigSnapshot())`），任务取消上下文、检索预算与每轮诊断通过运行时浅拷贝派生，不再向配置 map 注入 `__mld_request_ctx`/`_diag` 魔法键，也不再维护全局上下文注册表；扫描配置由 `scan.ConfigFromSnapshot(store.LoadConfigSnapshot())` 投影，扫描与任务层不再传递原始配置 map。

`internal/httpapi` 不持有包级服务实例：`type Server struct { App *app.Service; jobs *jobs.Manager }`（`App` 为零值时按默认 `app.New()` 回退，handler 调 `s.appSvc()` 再进入对应用例服务；`Server.repo()` 直接委托 `s.appSvc().TrackRepository()`，不在 `Server` 上另存仓储，替换 `App` 后请求内读写不会分叉）；生产请求路径不通过 `app.New()`/`app.NewWithTracks()` 构造服务，包内复用的 helper 为 `*Server` 方法。生产入口用 `httpapi.HandlerWithManager(webFS, jobsManager)` 注入同一个 `Manager`，`NewServer()`/`Handler(assets)` 只是使用默认依赖的测试/兜底构造器。`httpapi` 剩余内部依赖按协议、存储、任务、领域分类记录在 [APP_API.md](APP_API.md)：允许保留 `store` 的会话、配置、路径、审计与分页协议 DTO 等基础设施引用，不直接调用曲库业务读写方法。

`cmd/musiclibdoc` 的启动装配集中在 `bootstrap.go`：注入回调和跨层实现；`serve.go` 创建 `jobs.NewManager()` 并同时交给 HTTP 与后台监听/自动入库。

大文件按职责进一步拆分：`jobs_*.go`（队列/查询/任务）、`scan_*.go`（遍历/配对/并发池/单曲分析/收口）、`albummeta_*.go`（网络/规则/接口）、`app/*.go`（8 个用例服务按域分文件：catalog、tracks、lyrics、organize、intake、media、config、diag）、`server_*.go`（鉴权/工具/网关/各业务域）；`main.go` 负责参数解析与调度，一次性管理动作在 `bootstrap.go`，服务装配在 `serve.go`。

## 加一个平台

1. 新建 `internal/provider/provider_<name>.go`，实现 `Source` 的 `Search` / `Lyric` / `AlbumSearch`（按平台实际情况，缺能力就留空）。
2. 在 `internal/provider/source.go` 的 `sources` 切片里登记一行：`Label`、`Aliases`、`CookieKey`、`CookieHint`、`Priority`、`NeedsContact`。
3. 在 `internal/providerkeys/providerkeys.go` 的 `platforms` 表登记配置键（顺序即检索顺序；`internal/store/provider_keys.go` 只是读取门面，不要另写平台清单），`provider` 测试会校验两处一致。
4. 前端不用改：平台开关、Cookie 行、专辑平台下拉都从 `/api/sources` 的注册表快照渲染。
5. 跑 `go test ./internal/provider`、`python tools/check_module_deps.py`、`python tools/check_docs.py`；确认新包已在 `check_module_deps.py` 的 `LAYERS` 中声明层级。

## 加一个接口域

1. 逻辑进 `internal/app` 的新文件（例如 `app/album.go`），读模型带缓存、写操作写完后调 `InvalidateLibrary()`。
2. HTTP 侧新开 `server_<域>.go`，handler 写成 `func (s *Server) handleX(...)`，只做参数解析、错误码映射、响应写出。
3. 路由在同一个文件里的 `func (s *Server) registerXRoutes(mux *net/http.ServeMux)` 注册，再到 `server.go` 的 `Routes` 里加一行。
4. 跑 `go build ./cmd/... ./internal/...`、对应包测试、`python tools\check_structure.py`、`python tools\check_i18n.py`（AST 门禁：新增错误文本要用 `code + params`，并在 `messages/en/api.ts` 补 `api.<code>`）。

## 启动路径

### FPK

`fpk/cmd/main` 负责启动 / 停止 / 状态检查：

- 读取 `$TRIM_PKGVAR/port`，非法值回退 `8899`。
- 真实 socket 监听 `$TRIM_PKGVAR/app.sock`；安装目录 `$TRIM_APPDEST/app.sock` 是指向它的软链。`ui/config` 的相对 `gatewaySocket = app.sock` 只能写相对路径（绝对 `/var/apps/.../var/app.sock` 会被飞牛以 `path must stay inside application target` 拒绝）。真机对照确认：删掉 `/var/apps/<appname>/app.sock` 后网关仍返回 200，飞牛实际用的是安装目录软链，不需要再往 `/var/apps` 写额外软链。
- 数据目录为 `$TRIM_PKGVAR`。
- 进程 PID 写入 `$TRIM_PKGVAR/app.pid`，启动脚本输出写入 `$TRIM_PKGVAR/server.log`，应用日志写入 `$TRIM_PKGVAR/MusicLibDoc.log`。

### 直接运行

`main.go` 支持 `--port`、`--data-dir`、`--socket`、`--serve` 等参数，默认数据目录为可执行文件旁的 `data/`。

## 网关与鉴权

- 桌面入口通过飞牛统一网关 `/app/MusicLibDoc/` 打开。
- 网关请求会带 `X-Trim-Userid`；应用只在确认请求来自 Unix Socket 时信任该头。
- 网关内直接使用飞牛登录身份，不要求重复登录乐库医生。
- 局域网直连 `http://NAS:8899` 仍使用应用自己的管理员账号 / 密码会话。
- 会话 Cookie `ld_sess`：7 天无操作失效，最长 30 天（绝对上限）；网关 SSO 不签发该 Cookie，不受这两个时限影响。

## 数据模型

`config.json` 保存配置；`tracks.sqlite` 是默认曲库索引。只有设置 `MUSICLIB_STORE=json` 时才退回 `tracks.json`；旧数据首次启动会从 `tracks.json` 迁移到 SQLite。`tracks.json` 仍是旧 Python 版迁移来源，配置结构保持兼容，便于迁移。旧版 SQLite 首次打开会自动升级到 v9 并补齐/回填 `search_norm` 与 FTS5 检索索引，不需要重新扫描；回填会分批短事务写入，升级期间查询可能等待写锁。

曲目记录主要字段：

- `id`、`path`、`rel`、`name`
- `title`、`artist`、`album`、`duration`
- `lrc_path`、`lrc_name`、`lrc_encoding`、`lrc_lines`
- `album_id`、`artist_id`、`artist_aliases`
- `issues`、`status`、`fixed_actions`
- `manual` / `perfect` / `verify` 等人工标记

## 任务队列

`jobs_*.go` 提供：

- 扫描
- 下载 / 匹配歌词
- 一键修复 / 批量修复
- 全自动整理
- 核对歌词内容
- 试听缓存相关任务

任务有状态、进度、日志、汇总和取消。写入类任务使用临时文件/写入事务并校验，失败时记录原因并继续处理其他曲目。

## 匹配流程

1. 扫描阶段读取音频标签、时长和同名 `.lrc`。
2. 候选阶段向已启用的歌词源发起搜索。
3. `choose.go` 按标题、歌手、专辑、时长、语言版本等维度打分。
4. 低于 `min_match_score` 的候选不自动写入。
5. 平台专辑能定位到单曲槽位时优先使用槽位歌词；否则回退搜索择优。
6. 写入通过临时文件/写入事务完成，覆盖整理保留必要的旧内容保护；写入后复检并保留人工标记。

## 路径安全

- `music_dirs` 必须是存在的绝对路径，不能是根目录或卷根；解析软链后也不能落到根。普通挂载点（外接盘、单独挂载的音乐目录）允许显式配置；fnOS 整池挂载根（`/volN`）不会从自动授权路径采纳，管理员手工保存时返回告警，需要自行确认是否整池托管。
- 音频、歌词、封面、试听缓存路径都必须在音乐库目录内。根状态由 `store.ClassifyRoot` 统一分类，路径访问由 `store.RootPolicy` 统一判定并返回结构化原因码；`SafeInside`/`SafeInsideLoose` 只保留为兼容适配层，新调用点使用 `RootPolicyForConfig`/`NewRootPolicy`，`tools/check_legacy_path_calls.py` 禁止在 `internal/store` 之外新增旧接口调用。策略对根的危险性在每次判定时复核，根在快照创建后被替换成指向根/卷根的软链仍会拒绝。运行时读取当前配置的路径策略统一走 `store.LoadRootPolicy()`：它随配置快照缓存不可变 `RootPolicy`，在保存、恢复、外部改文件与白名单变更后重建；`store.ConfigSnapshotVersion()` 提供单调递增的配置版本供派生缓存失效。
- 符号链接会解析后校验，指向音乐库外则拒绝（库内目录软链可经 `allowed_symlink_dirs` 白名单放行，白名单本身也拒绝根/卷根）。
- 配置恢复只接受非空 JSON 对象，并拒绝含非法根路径的 `music_dirs` / `allowed_symlink_dirs`。
- 改名失败会回滚音频，避免留下指向旧路径的记录。
- 覆盖整理在 Linux/fnOS 上通过 `RENAME_EXCHANGE` 交换发布，目标被并发替换时换回并报冲突；macOS/BSD 等非 Linux 平台没有该原语，仍沿用 POSIX 覆盖语义的已知限制。

## 前端

`webapp/src` 的 React + Vite 工程产出 `cmd/musiclibdoc/web/dist`（单入口 SPA：只有 `index.html` 一份壳与 `assets/` 带哈希资产，`/login.html` 也由服务端返回同一份 `index.html`，前端 `main.tsx` 按路径渲染登录页或主界面），连同位于 `webapp/src/i18n/`、已由 Vite 打包进 `assets/` 的语言词典一起通过 `go:embed` 打进二进制。静态服务只认 dist，dist 缺失时入口直接 404。界面支持：

- 飞牛 iframe 内嵌窗口
- 浅色 / 深色两套皮肤、跟随系统、主题色与透明度毛玻璃
- 桌面与窄屏断点
- 设置面板、任务详情、候选弹窗、歌词预览 / 编辑

## 已知边界

- 飞牛音乐、网易云、QQ 音乐的接口和风控会变化，匹配失败时需要看日志和接口体检。
- 歌词匹配是启发式打分，不保证 100% 正确；批量写入前建议先小范围试跑。
- 纯音乐、DJ 串烧、现场版、剪辑版等特殊曲目可能需要人工核对或标记。
- 应用不提供公网鉴权层；公网暴露需要额外的反向代理和安全策略。
