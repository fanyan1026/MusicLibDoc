# 更新日志

乐库医生（MusicLibDoc）。各版本均提供 amd64 / arm64 两个架构的安装包。

## 2.3.21

界面换成 React 单页，加了皮肤、无损检测/频谱、试听核对；同时修了扫描、访客权限和封面下载的一批问题。

### 扫描节流

- 设置 → 扫描与标签 → 扫描节流，三档：全速（不限速，约半分钟）、均衡（80 首/秒，1 分钟级）、温和（20 首/秒，6000 首约 5 分钟）。只影响扫多快，扫描结果完全不变。
- 用 golang.org/x/time/rate 令牌桶定节拍；扫描期间把进程 nice 调到 10（温和档 15），空闲照样满核，别的服务一忙先让路，结扫自动恢复。
- 降权窗口覆盖整次任务：收尾判重和一口气写完整个曲库也跑在低优先级上（这两段以前漏在外面）。Linux 的 nice 是每线程属性，逐个线程设并每秒巡检补新线程，否则 goroutine 一换线程降权就失效。温和档 6085 首因此从峰值 59.9% 降到 52.6%，耗时不变（310.9 秒）。
- 6085 首全量实测：全速 23.0 秒 / 平均 37.6% / 峰值 57.6% / 进程 CPU 34.8 秒 / 峰值内存 366 MB；三档扫完的曲库指纹一致（c21aff46efa8b5f9）。
- 同专辑内嵌封面按「目录 + 长度 + 首尾样本」复用哈希，省约一成 CPU；结扫后的内存回收延后 5 秒，不把那次 GC 算进峰值。
- 收尾（判重、逐曲复核、整库写库）不单独限速：试过再加一个快令牌桶，温和档要多花 91 秒才把峰值从 59.9% 压到 52.9%，剩下的尖峰来自一次性写库事务，节流管不到，不值。
### 界面

- 登录和主界面合成一个页面；侧栏九项、专辑网格加详情、目录曲目表、设置页九段，窄屏改底部导航。
- 皮肤：浅色/深色/跟随系统，5 个主题色加取色器，透明度可调，半透明时是毛玻璃。
- 曲目按钮摊到行内，不常用的收进「更多」；弹窗居中，长曲名不再撑宽页面。
- 目录树可折叠；顶栏显示扫描进度，扫描分「增量」和「强制重扫」。
- 顶栏「扫描音乐库」的下拉菜单改挂到 body 上定位：原来挂在顶栏盒子里，顶栏的毛玻璃会把它裁掉，正文里定位的统计卡片也会盖在它上面（入库统计页展开时下半个菜单被卡片挡住）。现在按按钮位置右对齐、越界夹进视口、下方放不下就翻到上方。
- 点扫描不再跳到任务列表，留在当前页；进度看顶栏和底部任务条。
- 「更新与恢复」只显示版本和项目地址，更新去飞牛应用中心。
- 手机端任务条固定三行（标题+百分比+取消 / 文件名一行省略 / 进度条）：以前文件名一长就换行，卡片和进度条跟着文件名长短上下跳。
- 设置页动作按钮按文案定宽、一行排不下自动换行；「重新探测目录权限」「下载失败目录清单」以前文案比按钮宽，字被挤出边框。链接式按钮去掉默认下划线。

### 新增

- 专辑：匹配专辑、选版本、刮削预览后写入、整张改元数据、歌词对比。
- 歌词：查找替换、乱码行定位、整体偏移、载入完整正文；候选可选平台并预览。
- 无损：真假无损检测，可强制重测；频谱弹窗加「单帧」。
- 试听核对：列表里直接播放、歌词高亮、逐句打点、记住音量。
- 整理：命名风格和模板联动、批量改标签、入库前改标签、待确认可忽略/确认/撤销。
- 设置：目录写权限自检、扫描诊断下载、平台体检、网络诊断、Cookie 检测/保存/清除、邮件和企业微信测试、清缓存、日志尾读、配置损坏恢复。

### 修复

- 增量扫描升级后第一次把整库当变更：旧库签名是秒级，新代码用纳秒，且歌词 mtime 经 SQLite/JSON 读回后变成 float64，精确比较几乎永远不相等，复用快路径失效并逐首重读歌词。现在旧签名在大小、秒级 mtime、歌词 MD5 一致时自动迁移，歌词 MD5 缓存按浮点精度比较；试听在 ffprobe 不可用时也缓存内置解析结果，Windows 上扫描与 ffmpeg 子进程使用低于正常优先级。
- 扫描取消后按钮是「继续扫描」，接着断点扫；跑完才变「重新扫描」。以前两种情况都只弹「不支持重试」。
- 「继续」改成按原任务重发：强制重扫被中断后仍能接上断点；专辑页发起的「整理所选/刮削标签」被中断后再继续，不会变成整库全自动。
- 修复/下载任务只有真有失败项，才显示「重试失败项」；「匹配专辑」的失败专辑也能重试了。
- 只读访客看备注只留文件名，目录不外露；`320/44100` 这类数字不再被当成路径改坏。
- 首次设置端口文件写不进去时，登录页会明确提示。
- 设置页维护面板对只读访客只读，不再出现点了就报错的按钮。
- 封面下载只认公网地址，挡掉本机、内网和 NAT64/6to4 这类伪装成公网的地址。
- 覆盖入库后旧账本没作废、撤销可能搬错文件：已修。
- 平台体检漏了没配 Cookie 的平台、网络诊断缺酷狗/酷我域名：已补。
- LRCLIB 默认 App-Id 为空，请求不带标识：已补默认值。
- 同名文件处理前后端口径不一致，保存被丢弃：已统一。
- 只读访客能触发联网探测、反复建任务：已拦。
- 每扫一次就把整库快照留在内存里：任务结束后立刻释放，反复强制重扫内存不再一路涨。
- 扫完把空闲内存立刻还给系统，任务结束内存不再长时间停在峰值。
- 歌词共用的判重不再每一对都重算一遍曲名：2000 首的库全量扫描从 6.2 秒降到 1.8 秒，结果完全一致。
- 扫描时同一份文件的多次 stat 合并成一次，每首少 3 次系统调用（NAS 上更明显）。
- 运行日志超过 8 MB 自动轮转成 `.1`，诊断页只读尾部 128 KB：日志不再无限增长，打开日志页也不再整份读进内存。
- 诊断页导出问题清单改成逐行写盘，大库导出不再先在内存里拼十几 MB。
- 内部：补齐 `docs/MODULES.md` 模块规范，明确数字门禁是项目预算而非设计目标；结构行数/文件数、覆盖率 ratchet 改为默认只提示（`--strict` 才阻塞），依赖方向、测试、安全仍阻塞。日志尾读/CSV 转义收在 `httpapi` 诊断接口内，并修掉日志窗口正好落在行首时误删整行的问题。
- 内部：清掉曲目/试听/seed 的迁移转发层：任务层与 HTTP 直调 `library.Tracks`、`playback`、`seed`；诊断日志 helper 并回 `httpapi`，不再保留单消费者微包。
- 内部：`jobs` 公开面第一轮收敛，导出符号 123→96（含新增歌词命令）；仅包内使用的歌词/扫描/监听 helper 改为小写，`Job`/`Manager`/`Start*` 任务入口保持不变。
- 内部：`scan` 公开面第一轮收敛，导出符号 84→76；Walker/Pairer/Discovery/WriterInput 等扫描阶段类型改为包内小写，`ScanLibrary*`/`ProgressFunc` 保持对外。
- 内部：歌词写入后的“复检 → 合并落库 → 缓存失效”收口到 `jobs.CommitLyrics`，HTTP 保存/偏移和任务候选保存共用；CI 的 Linux 任务补跑 `-race`。
- 内部：模块依赖门禁从逆向依赖黑名单升级为 `LAYERS` 分层检查，新包未声明层或依赖更高层直接失败。
- 内部：覆盖率 ratchet 在 CI 恢复阻断（结构行数/文件数预算仍只提示），避免重构期间悄悄掉测试。
- 内部：标签/封面写入的逐首业务从 `httpapi` 移到 `app`（`ApplyTagEdits`/`TagEditOne`），HTTP 只保留请求解析、目标选择和响应；补 app 直接测试，覆盖率回到基线上。
- 内部：专辑元信息编辑移到 `app`（逐曲覆盖、meta 构建/迁移、封面解码），`server_album_meta.go` 从 427 行降到 137 行；HTTP 只保留解析、ACL、album_id 重算和响应。
- 内部：入库账本的撤销/忽略/确认/改路径移到 `app`（`RevertIntake`/`ForgetIntake`/`MarkIntake`/`MoveIntake`），HTTP 只解析、触发补扫和响应；`server_intake.go` 从 563 行降到 253 行。
- 内部：整理批量标签写入、配置合并、路径判断收口到 `app`；`server_organize.go` 从 565 行降到 358 行。
- 内部：新增 `internal/model` 类型化实体（Track/Issue/Candidate/ScanResult/JobSnapshot），带 JSON golden 测试和 core.Obj 无损互转；先作为主链类型化的契约基线。
- 内部：Runtime 第一小步，`app.Service` 改为持有可注入的 `library.TrackRepository`（`NewWithTracks`），应用层读写不再固定抓包级全局。
- 内部：`library` 增加 `TypedTrackRepository`（model.Track 视图），`app.Tracks` 优先走 typed 读取，`jobs.CommitLyrics` 走 typed 落库；Track 保留原始 Obj 快照，JSON 输出不变。
- 内部：Runtime 第二小步，`httpapi.Server` 持有可注入的 TrackRepository，歌词与媒体路由改用 `s.repo()`，不再全部抓 `library.Tracks` 全局。
- 内部：扫描生产者 typed 化，`scanAnalyzer`/`scanJob` 用 `model.Track` 传递单曲结果，writer 转回 Obj 保持 `ScanResult` 兼容。
- 内部：新增 `ScanResult.TypedTracks()` 只读 typed 视图，给下一步换结果字段提供入口，jobs 的可变 Obj 语义暂不变。
- 内部：`ScanResult.Tracks` 切换为 `[]model.Track`，`ObjTracks()` 保留 jobs/writer 的可变 Obj 兼容；扫描结果字段完成类型化。
- 内部：Runtime 第三小步，`httpapi.Server` 持有可注入的 jobs.Manager，HTTP 生产代码不再直接抓 `jobs.Default`。
- 内部：元数据任务族增加 `(*Manager).Start*` 方法，HTTP 通过注入的 Manager 启动；包级 `Start*` 保留 Default 兼容。
- 内部：扫描/修复/下载/自动/无损/CUE/整理/地区入口也增加 `(*Manager).Start*` 方法，HTTP 生产代码不再直接调用包级 `Start*`。
- 内部：任务重试/继续改为 `(*Manager).RetryFailedJob/ResumeJob`，HTTP 通过注入的 Manager 调用；包级函数保留 Default 兼容。
- 内部：自动刮削链路改为 `(*Manager).RunAutoScrapeCycle`，扫描阶段、自动任务启动和超时 markZombie 共用同一 Manager。
- 内部：`NewJob` 拆为 `(*Manager).NewJob`，任务创建与归属统一到 Manager；自定义 Manager 的任务不再泄漏到 `Default`。
- 内部：watcher 链（StartMusicWatcher/监听会话/补扫循环/watch 扫描）改为注入 Manager；`RequestCancel` 按任务 owner 出队。生产路径不再直接依赖 `jobs.Default`，包级入口只作兼容。
- 内部：HTTP 歌词/标签/专辑/诊断/统计/媒体/整理路径改用 `Server.repo()`；生产 handler 不再直接抓 `library.Tracks`，只剩默认值与包级兼容包装。
- 内部：`Manager.Tracks`/`Job.tracks()` 接入 jobs 运行链；下载、修复、自动刮削、核对、无损的曲库读写不再直接抓 `library.Tracks`。
- 内部：app 专辑 meta 保存改走 `Service.Tracks`；`library.Tracks` 在 jobs/app 生产任务链只剩默认回退与纯预览 helper。
- 监控扫描和全量扫描同时跑时，stat 缓存不会被先结束的一方关掉。
- 歌词接口的目录权限校验和其它接口统一。

### 审计清理

- 扫描降权的恢复改成「回到进扫描前的基线」：以前是拿当前值当目标，非 root（应用账号）提不回优先级，跑过均衡/温和后整个进程一直停在 nice 10/15 直到重启，档位只能更低不能往回改。现在记基线、嵌套扫描用引用计数、恢复失败在日志里写明「提权需要 root」，不会静默失效。
- 写 FLAC 歌词不再改调用方的标签 map：以前就地加 `lyrics`，复用同一个 map 批量写多首时会把上一首的歌词带进下一首。已补回归测试。
- 覆盖入库提交失败、旧文件也放不回原位时，错误里带上隐藏备份的完整路径，不再让用户以为文件丢了。
- M4A 解析加嵌套深度上限：8 字节一层就能构造上百万层，64 MB 的坏文件以前能直接爆栈（fatal，recover 不住）。
- 扫描收满结果后继续读完 worker 通道，不再提前 break 留下阻塞的 goroutine。
- 去掉 26 处生产不可达的死代码和多余兼容壳（`media.FindFFmpeg/FindFFprobe`、`albummeta.atoi4`、`VerifyIntegrityForIngest`、`DuplicateLyrics` 等导出包装、`watchRootMap.toLogical`、`store.replaceDBWithMerge`、`StartRegionCheck`/`RegionJobBusy`、`DirProbeAt`、scan 里没人用的专辑名模糊匹配），引用它们的测试改调实际生产函数，覆盖不下降。
- 任务条结果文案（已匹配 N 张 / 未匹配）走 i18n 词典，英文界面不再夹中文。
- 门禁命令从 `./...` 收窄到 `./cmd/... ./internal/...`：`webapp/node_modules` 里第三方自带的 Go 代码不再被当成本仓库的包扫描。
- 只为测试存在的导出从生产文件里清走，集中到各包的测试导出文件（`albummeta`/`httpapi`/`jobs`/`match`/`media`/`organize`/`provider`/`scan`/`store`/`core`，后来这批文件按惯例分成 `export_test.go` 与 `testing.go`）：同步包装 `ScanLibrary`/`ScanLibraryIn`/`InspectTrack`、整库克隆旧写路径 `store.DbWrite`/`UpdateTracks`、`MergeScanWithCurrent*` 系列、`ParseID3`/`TextFrame`/`TXXXFrame`、`ThumbGC`/`ThumbnailJPEG` 等 30 余个符号；生产路径只留 `*Change`/`*Deferred` 真实入口，行为未变。
- 首次设置的设置码保护补上了生产者：`store.EnsureSetupCode` 原来注释写着「由启动流程调用」，实际 main 从没调用过，一旦没有任何管理员凭据（例如 config 保存失败），首设分支的 AUTH-01 校验永远没有码可比对，同一网段可被抢注管理员。现在 main 在 `EnsureInitialAuth` 之后显式调用它，`randomSetupCode` 收回 `config_auth.go` 变私有。
- `httpapi/server_download.go` 并入 `server_jobs_routes.go`：单文件只剩一个 handler，包文件数回到门禁上限内。
- 导出面按「生产用不用得到」再分一层：`core` 的 `BilingualGap`/`DupTsTol`/`MetaTagRe`/`PlaceholderTiRe` 改为定义处直接导出，删掉别名层；只有本包测试用得到的 18 个符号（`ParseID3`、`EstimateMP3Duration`、`ThumbnailJPEG`、`AudioExt`、`DirProbeResultsCapped`、`SameMusicDirs`、`RepoMode`、`embeddedCoverPath`、`ScanLibraryIn`、`RegionStamp`、`seedLookup`、`AlbumCalcCacheReset`、`MusicBrainzArtistCtx`、`QqLyric`、`SetAutoScrapeState`、`SuspiciousEmptyRoots` 等）移入各包 `export_test.go`，生产构建根本不含这些文件。`match`、`organize` 两个包的 `export.go` 因此消失，生产面可达的测试符号从 53 降到 37。
- 删掉 `store.UpdateTracks`（整库浅拷贝的旧写路径）：14 处测试改用生产入口 `UpdateTracksChange`，删曲目走 `Ch.DelTrack`、改曲目走 `Ch.SetTrack`、清空曲库走 `Ch.DropTable("tracks")`；`db_222_test.go` 的两个用例随之改测真实入口（含损坏保护下拒写不污染内存）。
- 删掉 `store.DbWrite`（整库深克隆后整库落盘的旧写路径）：21 处测试改用 `store.DbChange`，按触碰的表映射到 `Ch.SetAlbum`/`Ch.SetTrack`/`Ch.SetAlbumMeta`/`Ch.SetMeta`，整表替换走 `Ch.DropTable` 加逐条 Set；`db_lock_test.go` 的损坏保护用例改测 `DbChange`（拒绝时回调不执行、内存不污染），专测 `DbWrite` 的三个用例随实现删除。
- 测试导出面按 Go 惯例落两层，文件名即语义：**同包**测试专用入口进各包 `export_test.go`（文件名以 `_test.go` 结尾，生产构建完全不含）；**跨包**测试（`cmd/musiclibdoc` 集成测试）需要的入口进各包 `testing.go`（无生产调用点，链接器构建时丢弃）。原来 8 个包里的 `export.go` 全部改名 `testing.go`，`store/export.go` 里混着的生产访问器归位到 `config.go`（`DataDir`/`LogFile`/`IsAudioExt`）与新文件 `pathlock.go`（`LockPath`/`normalizeLockKey` 及引用计数锁条目）。
- `provider` 的 QQ 入口不再「小写变量 + 导出值拷贝别名」两套并存：`qqMusicu`/`qqSingleSong`/`qqSmartbox` 在定义处直接导出为 `QQMusicu`/`QQSingleSong`/`QQSmartbox`，`providerClientCacheMax` 导出为 `ClientCacheMax`。以前改别名不影响同组另两项、`QqSmartboxItems` 仍读小写变量，跨包注入必须两边一起改，漏一边测试就会打线上接口。
- 测试文件里有生产入口就删壳改调生产入口，测试不再为壳存在：`scan.InspectTrack`→`InspectTrackWithHint(..., nil)`、`media.TextFrame`→`TextFrameVersion(3, ...)`、`media.ThumbGC`→`ThumbGCBefore(time.Now())`、`jobs.VerifySongKey`→`core.VerifySongKey`、`httpapi.CredentialLengthError`→`CredentialLengthErrorC`、`albummeta.ScrapeAudioTagsFor`→`ScrapeAudioTagsRange(..., 0, 100)`；`albummeta/testing.go` 整个消失，专测包装壳的 `TestScrapeAudioTagsForWrapper` 随之删除。跨包测试文件里的转发壳从 53 个降到 27 个，`docs/DEVELOPMENT.md` 补了「同包 `export_test.go`、跨包 `testing.go`、生产在定义处导出」的约定。
- `cmd/musiclibdoc/aliases.go` 拆开按用途归位：测试专用别名（`Candidate`/`LrcInfo`/`Parsed`/`Quality`/`LyricWriteOptions`）和测试读的 `bilingualGap` 变量移进 `aliases_test.go`（以前这个变量在生产构建里也占一个包级槽位，现已确认不在二进制）；`core.EnsureLyric`、`provider.ArtistNormKey` 两处注入搬进 `bootstrap.go` 的 `init()`，和其余装配在一起。
- `internal/httpapi`、`internal/jobs` 各合并一个碎文件，包文件数从顶格 40 回到 39：`server_alias.go` 的歌手别名 handler 并入同域的 `server_regions.go`，`jobs_resume.go` 并入 `jobs_retry.go`。`docs/DEVELOPMENT.md` 目录表里已删的 `compat_*.go` 行改成实际的 `aliases.go`。

- `internal/jobs/testing.go` 不再需要，整文件删除：jobs 域的 5 个跨包测试（`jobs_query_221_test.go`、`jobs_query_224_test.go`、`merge_scan_220_test.go`、`merge_scan_221_test.go`、`watch_test.go`）从 `cmd/musiclibdoc` 搬进 `internal/jobs` 成为同包测试，包内能直接用内部实现，测试里对壳的调用全部改为真实入口（`mergeScanWithCurrentFiles(..., nil, nil)`、`MergeWatchOrphansSkip(..., nil)`、`planTrackEntries` 加应用、`lrcPathExistsFromPaths`）；搬入前先删掉 `cmd` 侧与 `internal/jobs` 同名的 4 个重复用例（`TestIsWatchablePath`/`TestNormalizeWatchRoots`/`TestInAnyRoot`/`TestWatchRemovalRoots`，包内版本覆盖更全），`cmd` 侧补回随文件搬走的 `writeTestLRC` 辅助函数。
- 导出面最终形态：生产 `export.go` 0 个；跨包测试入口 `testing.go` 6 个（`core`/`httpapi`/`media`/`provider`/`scan`/`store`）；同包测试入口 `export_test.go` 7 个（`jobs`/`match`/`media`/`organize`/`provider`/`scan`/`store`）。`deadcode ./cmd/...` 从 53 条降到 21 条，剩余 21 条全部落在 `testing.go` 里，即「只有测试在用、生产构建无调用点」的跨包入口，`go tool nm` 对二进制复核为 0 命中。

- 补上 `tools/check_i18n.py`：`docs/DEVELOPMENT.md` 早就把它列在门禁里，但文件一直不存在（文档漂移）。现在它检查词典重复 key（后面的静默覆盖前面）、英文值残留中文、以及组件里的中文有没有词典兜底，只对前两项阻塞。
- 结构门禁扩到前端：`webapp/src` 下单个 `.ts/.tsx` 超过 800 行即失败，`i18n/legacy.ts`（词典本体）、`components.tsx`、`SettingsView.tsx` 按实际登记；文件级也加了「超登记值 10% 即失败」，和函数白名单同一套口径。
- 网络面板的音源检测徽章分片翻译：以前把「· 歌词可取」拼进 `搜到 {hits} 条{extra}` 的 `extra` 里，模板把 extra 当用户数据原样代入，英文界面会露中文；现在固定后缀各自走词典。补 3 条词典（`未登录或登录已过期`、`搜到 {hits} 条`、`已重试失败项` 等同批）。

- r12 复核对「常驻 goroutine」补齐 panic 兜底：任务看门狗（30 秒 tick）、扫描停止监视（100ms tick）、目录重扫循环、自动入库轮询、入库维护循环这 5 处常驻循环以前一旦 panic 会直接终止进程（NAS 上表现为应用无故掉线），现在都按「单轮/单拍兜底」处理，循环本身继续活着；另有 10 处一次性后台活（任务通知、扫描收尾、音源探测、自动周期任务、无损检测、整理预览、在线别名匹配、专辑版本详情、封面缓存回收、扫描线程降权）补了 `store.RecoverLog`。
- 登录时把弱密码哈希升级成 PBKDF2 的写盘错误不再吞掉：以前 `_ = store.UpdateConfig(...)`，磁盘满或配置锁冲突时弱哈希永远升不上去且无任何日志；现在记 WARN 并说明下次登录会重试，登录本身不受影响。
- 一位小数舍入实现收口：删掉 `jobs.round1` 与 `lossless.round1` 两份完全相同的私有副本，`core` 新增 `Round1NonNeg`（负数折叠成「未检出」哨兵 -1，保持原有协议值不变）；同时删掉与 `core.Round1` 实现完全相同的 `core.MathRound1`。
- 结构门禁不再被白名单「永久豁免」：`check_structure.py` 现在校验白名单登记行数，实际行数超过登记值 10% 直接失败（确实要长的用 `--freeze` 显式重新登记并打印变更）；本轮据此发现 12 条登记值已失真（最大 `handleOrganizePreview` 79→97 行、`ResolveAlbumsEx` 116→132 行），已按实际重新登记为新的预算基线。
- 前端补 4 条英文文案：`已重试失败项`、`文件已落位，但{warn}`、`这首已跳过，文件未移动`、`入库结果不明，请人工确认`。后三条原来是 toast 里拼好的中文整句，词典永远匹配不到，英文界面直接露中文。

- 日志级别不再大小写敏感：`store.Logf` 先用 `ToUpper` 归一，再判断是否「WARN/ERROR 立即刷盘」。以前 5 处调用写的是小写（`"error"`/`"warn"`/`"info"`），这些行既不即时落盘、日志页也按级别分不出来，进程被强杀时直接丢。调用点同时统一成大写，新增 `TestLogLevelIsCaseInsensitive` 覆盖 `"warn"` 与 `"  Error  "`。
- `jobs.StartScan`/`StartScanWithHook` 去掉从未使用的 `prevDB` 形参，两处调用点不再递 `store.LoadDBShared()` 这个活共享 map，`LoadDBShared` 随之删除：参数一直在 `_ = prevDB`，但传进来的是可写的整库引用，属于「看着像在用、实际没人用」的隐患。
- 音轨号前缀剥离收口到 `core.StripTrackPrefix`：以前 `scan` 用包级预编译的两条正则、`organize` 在函数体里每次调用重编译一条更窄的正则，规则已经分叉（同一个文件名在两处剥出来的歌名可能不同，整理就会拿错歌名去匹配专辑）。现在只留一份实现，`scan` 的 `trackNoRe`/`trackNoHeadRe` 与 `organize` 的本地函数一并删除，用例搬进 `core/trackname_test.go`。**行为差异**：`organize` 侧现在也认 `Track 01`/`#1`/`第01`/`01、`/`01／02` 这些写法（以前只有 `scan` 认）；名字剥完没有实质内容（`"01"`、`"01 -"`）时返回原串，不再产出空标题或只剩标点的标题（旧 `organize` 版会返回空串，拼出 `/.flac` 这种路径）。
- `organize` 里 4 条年份正则（`stripAlbumYear`/`normalizeYear`/`yearFromAlbum`）从函数体提到包级：整理是逐首跑的，每首重编译正则纯属浪费。和 `style.go` 里那组命名形状正则不是同一条规则，单独起名，未合并。
- 删掉 5 个纯转发壳，调用方直接用真实实现：`store.CfgStr`/`store.CfgInt`（转发到 `core`，12 处调用）、`scan.ClearScanCheckpoint`（转发到 `store`，3 处 jobs 调用）、`provider.LooksLikeImage`（转发到 `core`）、`jobs.CopyObj`（转发到 `core`，21 处调用）。`store` 包内 `config_auth.go` 对这两个取配置函数的直接调用一并改到 `core`。
- `albummeta.contains` 与 `jobs.contains` 两份逐字相同的实现合并为 `core.Contains`；`uniquePartPath` 同名不同义的两份改名区分意图——`cue.uniquePartTempFile`（返回已建好的临时文件，留给 ffmpeg 写）与 `organize.reservePartPath`（只借 CreateTemp 占名字、文件随即删除，交给独占创建）；`syncDirBestEffort` 同理改名 `media.syncDirLogged`（失败记 WARN）与 `store.syncDirQuiet`（配置写频繁，失败静默）。
- 孤儿歌词登记失败不再静默丢：`addOrphanLrc` 的写库错误往上抛（登记就是这个动作的全部意义，丢了旧歌词在下次扫描前彻底不可见），`removeOrphanLrc` 的失败记 WARN（文件已经搬完，不该让整个动作报失败，但也不能像以前那样 `_ =` 了事）。
- 专辑元数据写入失败待遇统一：`httpapi` 里 `saveExtraAlbumMetas`、`cleanupOldAlbumMeta`、`DeleteAlbumMeta` 三处原来要么 `_ =`、要么只在小写 `"warn"` 分支里记，现在全部记 WARN 并在日志里带上专辑 id，排查「改名后映射没跟上」时有据可查。
- 6 处长跑后台 goroutine 补 panic 兜底（统一走 `store.RecoverLog`）：任务通知、目录监听（每轮会话单独兜底，崩一次不会让实时监听永久消失）、自动刮削、扫描 worker、扫描喂料（崩了也会关掉 `jobsCh`，worker 不会一直等）、目录体检（崩了也复位 running/busy，否则之后再点体检永远 TryLock 失败）。以前只有 `jobs.Manager.Exec` 自带 recover，其余 33 处 `go` 语句里任意一个 panic 都会终止进程。
- 删 4 组 `cmd/musiclibdoc` 侧与包内重复的测试（`TestDropFailedEmbeddedCovers`、`TestEmptyScanBlocked`、`TestSameStringList`、`TestAnalyzeDirectLyric*` 两条），包内版本覆盖更全；`albummeta` 与 `provider` 同名的 `TestParseQQMusicuAlbumDetail` 属跨层正当覆盖，`albummeta` 侧改名为 `TestAlbumMetaParsesQQMusicuDetail` 以示区别。
- `sqliteRepo.SaveChange` 的整库快照形参改为 `_`，接口参数改名 `base` 并注明：SQLite 按变更集逐行写，用不到快照；JSON 回退模式要靠它整份重写。
- 曲目仓储从 `jobs` 下沉到 `internal/library`：`List`/`Get`/`Each`/`SaveBatch`/歌词路径校验只有一份实现，`app` 不再反向依赖任务层；`jobs` 保留一行转发，等任务调用点迁完即删。依赖门禁把 `app → jobs` 从告警升级为硬失败。
- 目录探测和跨盘搬移下沉到 `internal/storage`：扫描/整理启动预检共用一套根目录健康判断，NAS 掉线（host down / connection reset / stale handle）会明确提示“网络存储离线”，不再只显示裸 errno；撤销入库时若库和待整理目录在不同盘，随行歌词改用“复制 + SHA-256 校验 + no-replace 发布 + 删源”，不再因 EXDEV 永久留在库里。
- 扫描主循环拆出 Walker/Pairer：发现清单、坏根和歌词配对不再与并发解析/收尾挤在 `scanLibraryIn`；新增缺失根、取消、同名/去版本名/单曲兜底和“同一歌词不复用”单测。
- 扫描并发池拆成 `scanPool`：worker、喂料、结果关流和 panic 记账只依赖 `scanAnalyzer` 接口；`scanCtx.runPool` 只留断点恢复与结果记账。新增“64 个路径每个恰好处理一次”和取消后无结果泄漏的回归测试。
- 单曲分析拆成 `trackAnalyzer`：`cfg/full/旧库记录/歌词配对/封面 session/内存预算` 收成一个只读输入集，标脏通过回调交给扫描上下文；`scanCtx` 不再直接持有这些字段。
- 扫描结果收口拆成 `scanWriter`：`finalizeScanTracks`、孤儿歌词、统计、坏根/停止和封面 flush 只在一个 `Write` 里组装；`scanLibraryIn` 不再手工拼 `ScanResult`，并保留“收口完成后才读停止信号”的顺序。
- 任务状态改为显式状态机：`queued/running/cancelling/done/error/cancelled` 的 `SetStatus`、认领、排队取消和僵尸标记统一走迁移表，终态拒绝迟到的 `done`；`stateEpoch` 记录合法迁移次数，供异步收尾识别旧状态。
- 共享扫描槽位加 job lease token：只有当前 token 的持有者能释放 `ScanJobBusy`，取消/超时后的迟到收尾不会清掉新任务刚抢到的槽位；新增老任务迟到释放的 fencing 测试。
- 试听处理下沉到 `internal/playback`：ffprobe/内置解析共用缓存、`NeedsTranscode`、`Prepare` 选源决策、FLAC 坏封面检测/去 PICTURE、M4A faststart、试听 MIME，以及缓存键/构建锁/fresh 防护/fsync 发布/LRU GC 全部收进 `playback.Cache`；HTTP 层只保留全局实例、错误映射与 Range 响应。
- 歌词读取/编码识别、LRC 摘要、坏行统计、保存目标/空文本校验、整体偏移、原文预览和同时间戳双语合并下沉到 `internal/lyrics`；`/api/lyrics`、`/api/lrc/edit`、`/api/lrc/save`、`/api/lrc/offset`、`/api/preview` 只保留权限、锁、落库和错误映射。
- 「使用这份歌词」任务步骤从 `httpapi` 移到 `jobs.ApplyLyricSave`/`ApplyNoTimelineLyric`；HTTP 只保留候选选择、起任务和错误映射。`jobs.go` 并回 `jobs_core.go`，控制包文件数不越过结构门禁。
- 歌词候选选择从 `httpapi` 移到 `jobs.PickLyricCandidate`：候选正文直传、source+id/source+title 回查规则与 provider 依赖归任务层，HTTP 只保留参数和任务启动。
- 专辑匹配结果的 `BuildAlbumNameMeta` 移到 `albummeta`，整张专辑曲目选择移到 `jobs.TrackIDsInAlbum`；`handleAlbumName` 只保留保存、起下载任务和响应。
- 试听路径自愈索引下沉到 `library.Relocator`：文件名索引、5 分钟 TTL、目录变化重建和同名消歧不再由 `httpapi` 持有；HTTP 只做 ACL 复查和播放。
- 内部：收口兼容 HTTP 面，删除无前端调用的 `/api/track`、`/api/cover/gc/status`、`/api/diag/audio` 及关联 handler、死代码与测试；`/api/diag/cover`、`/api/track/spectrum`、`/api/track/fullspectrum` 保留。

### 升级

- 版本号固定 2.3.21，以后不再加号，重装同一版本即可覆盖。
- 可直接覆盖升级；升级前备份 `data/`，升级后建议跑一次无损强制重算。

### 前端代码结构（仅内部整理，界面与行为不变）

- `components.tsx`（1030 行）按职责拆成 `components/` 六个文件：基础展示件、浮层与菜单、全局反馈、频谱图、试听核对、取数钩子；`components/index.tsx` 只做统一出口，调用方一行都不用改。
- 设置页拆成「模型 + 每段一个组件」：`views/settings/model.ts` 收口草稿类型、配置转草稿、按段合并与保存补丁（`buildPatch` 从 `save()` 里抽成纯函数）；十段表单各一个 `Section*.tsx`，`SettingsView.tsx` 只剩取数、草稿状态、按段保存和页面骨架（955 → 168 行）。
- 改密、退出登录、通知测试从设置页主组件挪进「账号与通知」段内部，状态跟着各自作用域走；「套用到命名模板」改走显式 `applyTemplate`，不再从子组件直接摸父组件的 `setDraft`。
- 结构门禁白名单相应删掉 `components.tsx`、`SettingsView.tsx` 两条豁免，前端单文件 800 行上限内全部达标。
- 设置页段 id 收成 `SectionId` 联合类型（从 `SECTIONS` 推导），每段自己绑一次 `setd`：原来 52 处 `onChange` 各自重写 `"sec-xxx"` 字符串，写错不会报错、只会让脏标记落到不存在的段；现在字符串只出现一次，写错编译不过。
- 勾选项抽出 `Check`（收布尔的 `onChange`），20 处三行样板合成一行；带联动副作用的「清除已保存的代理」和带 `key` 的平台列表保持原样。
- 前端配置类型补齐到真实协议：`Config` / `OrganizeConfig` / `NotifyConfig` 去掉 `[k: string]: unknown` 兜底，新增 `NetConfig`、`AutoScrapeConfig`、`WatchConfig`、`LrclibConfig`；邮箱那 9 个字段（`email_enabled` / `email_host` / `email_port` / `email_tls` / `email_user` / `email_pass` / `email_from` / `email_to` / `email_pass_set`）、四个通知时机、`wecom_*`、`trusted_proxies` / `gateway_admins` 以前全靠索引签名过关，现在写错键名编译不过。
- 设置页加编译期守卫：草稿每个字段必须登记在某一段的 `SECTION_FIELDS` 里，漏登记就编译失败（检查时立刻发现 `login_username` 漏了，已补到「账号与通知」段）；`SECTION_FIELDS` 用 `satisfies` 保留字面量，段 id 与字段名同时受 `SectionId` / `keyof Draft` 约束。
- 清掉 17 处「导出了但没有任何模块引用」的符号（`trackActions` 的 8 个单曲动作、`API_BASE` / `ApiError`、`humanBytes`、若干只在本文件内用的类型），`api/types.ts` 删掉从未被引用的 `StatusPayload`；tsc 的 `noUnusedLocals` 只管文件内部，管不到这种导出，新增 `tools/check_dead_exports.py` 兜住。
- 新增的三个 Python 门禁（结构 / i18n / 死导出）和 `release_notes --check` 真正接进 CI：以前文档写着「都在 CI 里跑」，`ci.yml` 里只有一半。
- `eslint.config.mjs` 原先匹配 `playwright.config.mjs` 与 `tests/e2e/**`，这两个路径都不存在（仓库里没有浏览器 E2E），配置空转；已按现实收成只自查配置本身，注释写明前端由 tsc + 两个自定义门禁把关。

- 设置页的四个纯函数（配置转草稿、按段生成补丁、脏段合并、段清单）补上 22 条单元测试，用 vitest 跑（`webapp` 下 `npm test`），CI 的 frontend 任务也跑；这批用例当场抓出「歌手别名前端发多行字符串、服务端按行拆数组」这条约定，测试里显式模拟了服务端的拆分规则。

### 并发与文案一致性（r18 / r19 审核轮）

- 竞态取证：`go test -race ./cmd/... ./internal/...` 23 个包全绿，`DATA RACE` 0 条。包级可变全局 60+ 项逐一核对，全部由 `sync.Mutex/RWMutex/Once/Map` 或 `atomic.*` 守护；33 处 `go` 语句里没有一处把 `*http.Request`（URL/Body/Header/Context）带进 goroutine；无缓冲 `make(chan T)` 0 处；11 处 `context.With*` 的 cancel 都有归属（`scan.startScanPool` 把 cancel 当返回值交给调用方 `defer stopPace()`）；5 处 `time.After` 全在单次 `select` 分支，不在循环里反复分配。
- 前端轮询统一成「上一轮结束再排下一轮」：目录体检面板（2 秒）原来是 `setInterval` 直接打 `?consume_warnings=1`，NAS 慢时请求会叠起来、告警被重复消费；任务列表页（5 秒）加飞行中跳过，任务结束后不再继续排请求。状态层与任务弹窗本来就是递归 `setTimeout` + 取消标记，现在四处轮询同一套写法。
- 后端错误码补 4 条英文词条：`cue_dir_access_denied`、`organize_dir_access_denied`、`tracks_query_failed`（同时把 err 明细放进 `params.detail`，英文界面能看到具体原因）、`job_resume_failed`；删掉 `@api/flag_batch_skipped`（批量标记只有 4 个动作码，这条从没被引用）。
- `check_i18n.py` 加第 5 项阻塞检查：`WriteErrC` / `WriteErrE` 的字面量 code 与 `@api/<code>` 双向一一对应（缺词条英文界面露中文，多词条是死配置）。按实参切分而不是用正则切逗号，`WriteErrC(w, 500, "x", "中文：a,b", nil)` 这种消息里带逗号的调用也能取对位置；接入当天就抓到 `job_resume_failed` 漏词条。
### 曲库列表索引（r21 审核轮）

- 曲库列表加了 `album_dir_norm` 生成列和两条索引（`idx_tracks_dir_norm` / `idx_tracks_order`），SQLite 结构版本 v4 → v5；旧库打开时自动补（5 万首一次性 153 ms），不用重建库、不用重新扫描。
- 5 万首实测（同一台机、同一份合成库）：首页 21 → 2.6 ms，第 250 页 218 → 5.1 ms，第 499 页 320 → 7.6 ms，点单个目录 57 → 3.1 ms，首页带无损计数 26 → 8.7 ms。
- 关键词搜索仍是全表扫（没有分词/FTS），53 ms 不变；加索引后它一度被 SQLite 带着走排序索引逐行回表，涨到 158 ms，已改成这种情况下明确扫表。
- 代价：整库写 5 万首 2.3 → 4.3 秒（要维护两条索引），库文件 22.9 → 23.6 MB。写库每次扫描收尾只发生一次。
- 新增 `internal/store/repo_sqlite_browse_index_test.go`：目录过滤必须走 `album_dir_norm`、翻页必须走 `idx_tracks_order`、关键词搜索不许按排序索引逐行回表；改排序口径或生成式而忘了索引会直接失败。

### 断点续扫、非 ASCII 搜索与发布原子性（r22 审核轮修复）

- **断点续扫以前等于不存在**：断点指纹把整份配置序列化进去，而任务启动时 `provider.WithCtx` 会往配置里塞一个每次任务唯一的 `__mld_request_ctx`，于是每次任务指纹都不同，`BeginScanCheckpoint` 判定配置变了就清表重扫。现在指纹只算稳定键（`__` 开头的运行时键剔除），`json.Marshal` 失败也不再吞掉（失败即禁用断点并记 WARN）。补 `scan_checkpoint_fingerprint_test.go`：两个带不同注入键的配置指纹必须一致，改真配置/模式/根目录必须变。
- **非 ASCII 关键词搜不到**：SQLite 的 `lower()` 只折叠 ASCII，库里存 `ДДТ`/`ÄBC`/`ΓΕΙΑ`，用小写关键词搜命中 0；JSON 回退走 Go 的 `strings.ToLower` 却能搜到，两条路径结论不一致。现在把归一化结果落成 `search_norm` 列（写入时按 Go 的 Unicode 语义算，与内存回退逐字同口径），查询只对它做 LIKE；SQLite 结构版本 v5 → v6，旧库打开时自动补列并分批回填（幂等，中途中断下次继续）。实测 `ддт`/`über`/`ärzte`/`γεια` 全部命中，中文不受影响；把查询改回 `LOWER()` 时守卫用例直接红。
- **不支持硬链接的文件系统上会留半截正式文件**：`publishNoReplace` 的复制回退以前先用 `O_EXCL` 占住正式名再复制，进程在复制途中被杀就在正式文件名下留一个截断文件，后续整理还会把它当"已存在的目标"跳过。现在先写到同目录 `.mldpublish-*` 临时名并 fsync，再硬链接/改名发布，正式名只会"不存在"或"完整"。
- **整理覆盖的崩溃窗口**：非 Windows 上改为用硬链接建旧文件备份（旧文件留在原位，`rename` 原子顶替），不再出现"先把旧文件挪成 `.mldbak`、再改名新文件"之间崩溃导致目标为空、只剩隐藏备份。Windows 上改名不能顶替已存在目标，维持原顺序。
- **删除两个装了却没接线的配置项**：`existing_compare`（界面有三个选项、提示写得像真的，后端零读取点，改 always 也不生效）和 `organize.enabled`（注释自认不影响行为）。前者连同界面下拉、草稿字段、词条一起删，歌词覆盖仍由任务勾选（只补缺失 / 按选中覆盖）决定，行为不变。
- **试听缓存不再整表清空**：`FlacBadPicture` 满 2048 条时清一半，正在反复试听的曲目不会被连带丢掉。
- 修正 `/api/track/spectrum` 的过时注释（原写"界面不走这条接口、可以整条删掉"，实际前端「无损体检 → 单帧」在用）。
- 新增目录归一化守卫 `repo_sqlite_norm_guard_test.go`：SQL 生成列表达式与 Go `normDir` 在 15 个刁钻输入（反斜杠、尾斜杠、双斜杠、盘符、制表符、中文）上必须逐字一致。
- **全角/半角搜不到**：`search_norm` 只做了小写与简体化，库里存 `ＴＯＫＹＯ`、用户输入 `tokyo` 命中 0。现在归一化前先做全角→半角折叠（`core.FoldWidth`，与 `PSim` 相似度同一口径），SQLite 结构版本 v6 → v7，旧库打开时按 `tkey` 游标分批重算全表（幂等，跑完才写 user_version）。实测 v4 库 6085 首 211 ms；`tokyo dream` 与 `ＴＯＫＹＯ` 各命中 1 首，中文、假名不受影响。
- **设置页保存竞态**：保存期间用户继续改的字段会被回读草稿一起清掉，改动悄悄丢失。现在只清「内容与发出去的值完全一致」的段（`dirtyAfterSave`），并用 `savingRef` 防重复提交；回读失败时保留未保存字段。
- **请求没有超时**：前端 `get/post` 只靠浏览器默认（可能无限等）。现在统一 45 秒超时（`combineSignal` 组合调用方 signal，不依赖 `AbortSignal.any`），超时报「请求超时（N 秒）：路径」。
- **有副作用的 GET**：`/api/album/versions`、`/api/sources?probe=1`、`/api/netprobe` 会出网/占任务槽位却能被 GET 触发（聊天软件里的链接即可让已登录管理员执行）。三个接口改 POST 并进 `postOnlyAPIs`，GET 一律 405 + `Allow: POST`；`/api/sources` 的 probe 分支拆到 `/api/sources/probe`；审计补三条动作码。
- **封面越权**：封面接口按音频路径/专辑目录做 ACL，实际下发的是库里的 `cover_embedded_path`。历史数据或手改把这条路径指到库外时，只凭目录 ACL 放行等于把任意文件当图片发出去。现在下发前再校验一次「缓存目录或本专辑目录内」，库外路径一律 404（`cover_path_acl_test.go` 反向验证：去掉守卫立刻 200 泄露）。
- **CUE 续切按旧标签跳过**：完成标记只记源文件指纹与时间轴，改了 cue 的 TITLE/PERFORMER/ALBUM/DATE/GENRE 再续切仍按旧文件跳过。标记现在带标签指纹（老标记会失配一次、保守重切）；临时标记名改用 `CreateTemp`，同一输出目录并发切分不再互相截断。
- **入库账本只改第一条**：同一条 `dst` 有多条存活记录时，改名只同步第一条，其余继续指向旧路径。现在整组改完再落盘。
- **kuwo 时长 NaN**：`ParseFloat("NaN")` 不报错，`int(NaN)` 会把 LRC 时间轴写成 `[NaN:NaN.NaN]`。第三方时长/时间统一过 `saneSeconds`（NaN/±Inf/负数/超 24 小时都折成 0）。
- **POST 跟随重定向**：GET 不跟 3xx（能识别入口 302 到登录页），POST 却跟成 200 HTML，Cookie 降级与「鉴权失效」判定一起失效。POST 改同一套不跟随客户端。
- **扫描池 panic 会删曲目**：worker 崩掉只记日志，那一首不会投结果，合并时被当成「扫描时已不存在」删掉。现在 worker/喂料 panic 记 `poolPanics`，`runPool` 按「未完成」返回，任务层不提交整库。
- **授权矩阵补两类守卫**：`/api/cookie/check` 归到「只 POST」（处理器本来就拒非 POST，却挂在只读清单里）；新增 `TestEveryAPIRouteIsAuthWrapped` 要求除登录/退出/健康检查/损坏配置恢复外每条 `/api/` 路由都包 `RequireAuth`（漏包即红，反证：去掉一条立刻失败）。
- **首次分页不再在读锁下建表**：`TrackPage` 遇到尚未建表的 SQLite 库时，先放掉 `dbMu` 读锁、拿写锁完成建表/迁移，再回来查询；`ready` 改成 `atomic.Bool`。
- 前端：目录/无损列表请求失败不再显示成「没有曲目」，留错误提示与「重试查询」；入队页目录过滤加路径边界（`/music/AB` 不再命中 `/music/ABC`）；封面预览按上传文件真实 MIME 拼 data URL（PNG/WEBP 不再破图）。
- 结构整理：`repo_sqlite_schema.go` 拆出 `repo_sqlite_codec.go`（行编解码），schema 文件只留建表/迁移。
- `DEVELOPMENT.md`：SQLite 结构版本更新到 v7，补半角折叠口径。

### 全量审核修复（r23 审核轮）

- 覆盖率门禁在 Windows 上必红：`cmd/musiclibdoc` 实测 64.3%，低于基线 64.91 − 0.5 容差。补 `cpuprofile_test.go` 三条用例（未设 `MLD_CPUPROF` 不介入 / 建文件失败静默返回 / 1 秒采集确实落盘），覆盖率回到基线上，23 个包门禁通过。不是下调基线。
- 单曲候选检索把 20 秒预算按「源 × 变体」各建一次：勾三个平台、四个变体就是最长 240 秒。现在整轮共用一个预算。
- QQ 专辑列表对空歌手直接放行（`TrimSpace(c.Artist) != "" && ...`），smartbox 回一条没带歌手的条目就能把别人的专辑写进该艺人缓存 15 分钟。空歌手改为拒绝。
- kuwo 数字型时长绕过 `saneSeconds`：`NumOr` 分支直接返回，`NaN` 照样能写进 LRC 时间轴。两条分支现在都过一遍。
- 增量扫描（watch）没降权：后台触发的扫描反而不让路给下载/转码。现在与手动扫描同档 nice，且覆盖收尾判重与写库。
- 断点指纹里带着进程内 `store.DataVersion()`：重启归零、跨重启不成立，重启后旧断点永远失配。指纹去掉这一项（逐条 `resumeRecordValid` 仍按 mtime/签名/规则版本复核），版本号 1 → 2 让旧断点一次性失效。
- 内存回退检索的关键词没折全角：SQLite 路径与 haystack 都折了，`needle` 只小写，输入 `ＡＢ` 在 JSON 回退里永远搜不到。三处统一成同一口径。
- 封面路径只做词法边界：`pathInside` 只比 `filepath.Rel`，专辑目录里一个软链就能把库外文件当封面发出去。改走 `store.SafeInside`（解析软链）并要求绝对路径；`scan.FindCover` 的结果也补过 `coverPathAllowed`。
- 访客脱敏只删顶层键：`issues[].detail` 里几乎每条诊断都带绝对路径，专辑里内嵌的 `tracks` 也带着整份记录。现在 detail/extra 里的路径换成「…/文件名」，内嵌曲目逐条走 `TrackForViewer`。
- `/api/report` 没拦只读访客：整库诊断 CSV（含 issue 详情、歌词文件名）谁都能导。补 403。
- 入队闸门是 check-then-act：`ActiveCount` 与 `Submit` 两步之间能挤进任意多个请求，整张专辑预览甚至没有上限。闸门移进 `Manager.submit(j, cap, fn)` 与入队同锁，三类元数据任务上限 8，处理器按返回 nil 回 429。
- CUE 完成标记写失败被静默吞掉：用户看到「切过了却没标记」，下次续切按新曲再切一遍。改为记 WARN。
- 发布兜底仍会覆盖：文件系统连硬链接都不支持时走「先 Stat 再 `os.Rename`」，两步之间冒出的同名歌词会被 POSIX 改名直接盖掉。改用平台 no-replace 改名（Linux `renameat2(RENAME_NOREPLACE)`、Windows `MoveFile`），原语不可用则失败关闭；发布成功后 fsync 父目录。
- 扫描喂料会永久阻塞：worker 全崩后喂料仍阻塞在 `jobsCh <-` 上，连带整个 audio 切片泄漏。现在 worker 全退会关 `workersGone` 打断喂料，按残缺收场。
- 前端「放弃改动」直接 `setDraft/setDirty`，绕过 ref：下一次输入或保存会拿过期草稿把刚放弃的改动写回去。改走 `applyDraft/applyDirty`。
- 45 秒超时只包住响应头：`fetch` 一返回就清定时器，正文卡住时 `api`/`getText` 没有任何超时保护。定时器移到正文读完才清，正文读取阶段的超时/取消单独归类（不再误报成「非 JSON 响应」）。
- 设置回读失败会把页面卡在「正在读取配置…」：草稿被清空而 `cfg` 引用没变，初始化 effect 不会重跑。现在保留草稿并提示「已保存但没核对上服务器值」。
- `TestRunTimeoutKillsProcess` 用 15 秒墙钟判定，`-race` 全量并行时 Windows 冷启动就能超过阈值。改成子进程写心跳文件、返回后看心跳还长不长，与机器负载无关。
- 授权矩阵靠 `strings.Contains(body, "r.Method")`：注释或文案里出现这几个字就能通过。改为 AST 判定（`<req>.Method` 必须真的参与比较或 switch）。
- 新增守卫用例：`renameNoReplace` 目标已存在必须 `ErrExist` 且不动原文件、入队闸门满额返回 nil、访客 issue/tracks 脱敏、cpuprofile 三条分支。
- 前端仍不接 ESLint（`webapp/**` 在根配置里忽略），由 `tsc` 的 `noUnusedLocals` + `check_i18n.py` + `check_dead_exports.py` 替代；本期确认按「明确不承诺」保留，不引入新工具链。

### 增量扫描与界面修复（r24 体验轮）

- 增量扫描和强制全量一样慢：扫描节流的令牌桶按「每首」放行，签名未变、只克隆旧记录的复用曲目也占一个令牌，整库增量被按曲目总数卡成固定节拍（均衡档 80 首/秒，1 万首也要两分钟；温和档 20 首/秒要八分钟）；强制全量本来就慢，两者体感就一样了。现在 worker 先走免解析复用快路径，能复用旧记录的曲目不吃令牌，只有真正要读标签/封面的曲目才节流。
- 监听增量扫描落库会把内部标记 `reused` 写进曲库，而且每次把扫到的整根曲目（包括没变化的复用曲目）全部 upsert 一遍。现在落库前摘掉 `reused`（与全库扫描同一口径），和锁内当前值完全一致的曲目直接跳过不写。
- 歌词候选 / 下载歌词弹窗点「看歌词」展开后列表下半截被裁掉、弹窗没有滚动条：`.modal-body` 是列向 flex，`.rows`（`overflow: hidden`）作为可收缩子项被压到弹窗高度后把内容裁掉。补 `.modal-body > * { flex-shrink: 0 }`，超出部分交给弹窗正文滚动。
- 设置页「保存全部」没检测到脏改动时一直是禁用状态（例如刚在「皮肤与外观」里调了主题色/透明度——那一段即时生效、不进配置），点上去只显示禁止标志。改为只在保存过程中禁用，随时都能点保存全部。

### 类型化边界第一批

- 新增 `tools/check_typed_boundaries.py` 导出边界门禁：扫描 `internal` 业务包的导出函数/方法/字段，禁止新增 `core.Obj` 公开边界；当前 177 项历史面登记在 `tools/typed_boundaries_allowlist.json`（只减不增，`--strict` 要求删除失效条目），CI 执行。
- 增加配置出厂形状与曲库视图（管理员/访客 × 完整/骨架）JSON golden 快照，后续类型化投影不得改变前端协议。
- `jobs.LyricCommit` 的 `Track`/`Base` 与 `CommitLyrics` 返回值切换为 `model.Track`，歌词写入链路不再在命令边界传 `core.Obj`；基线从 177 降到 174。

### 类型化边界第二批

- 曲库读视图类型化：新增 `app.LibraryView` / `AlbumView` / `ArtistView` / `TrackView` / `IssueView` / `OrphanView`；`Service.LibrarySnapshot`、`Album`、`Tracks`、`TracksPage` 返回只读类型化视图，HTTP JSON 仍由 raw 快照输出，配置与曲库视图 golden 不变，未知字段收进 `Extra`。
- 视图投影统一收口到 `app`：`scan.Skeleton`、`scan.AlbumByID` 及测试搬回 `app`（`skeletonObj` / `albumByIDObj`），`scan` 只负责构建原始曲库；删除 `internal/scan/library_skeleton.go`。
- 类型边界基线 174 降到 166：`app` 6 项、`scan` 2 项不再暴露 `core.Obj` 公开面。

### 类型化边界第三批

- 存储读边界类型化：`store.TrackPageResult.Tracks` 改为 `[]model.Track`（SQLite 与内存回退统一走 typed，IDsOnly 仍保留原空字段键），`store.ScanCheckpointTrack.Rec` 改为 `model.Track`，`store.ListAudit` 改为返回 `[]AuditEntry`（已知字段类型化、未知字段/旧字段经 `raw` 原样输出）。
- 分页/审计/断点的 JSON 输出与旧协议保持一致，新增审计记录类型化字段与原始 JSON 透传测试；类型边界基线 166 降到 163。

### 类型化边界第四批

- HTTP 读边界类型化：`LibraryStats` 替代统计 map，`ComputeStats`/`StatsSnapshot` 返回结构体；`TrackHasInfo`、`TrackACLAllows` 接收 `model.Track`；`/api/tracks/page` 使用 `tracksPageResponse` DTO；`ServeAudio` 去掉未使用的曲目参数。
- 任务辅助边界类型化：扫描诊断列表 `RecentScanDiags` 返回 `[]ScanDiagBrief`，歌词核对 `ReadVerifyBody` 接收 `model.Track`。
- 类型边界基线 163 降到 156。

### 类型化边界第五批

- 地区配置边界收口：新增 `organize.RegionConfig` 与 `RegionsFromConfig`，把 `organize.regions`、`organize.categories` 一次性解析为类型化快照（开关、跳过列表、目录映射、国家码映射、兜底、手工归类、细分配置、分类规则）。
- 删除 8 个重复拆 map 的导出函数（`RegionsSkip`、`RegionLayerEnabled`、`CategoryDirsFromConfig`、`RegionMapFromConfig`、`ManualRegionsFromConfig`、`ImplicitOtherFallback`、`RegionSplitFromConfig`、`CategoryRulesFromConfig`），`EnrichRuleRegions` 改为接收 `RegionConfig`；`httpapi` 地区页/曲库统计与 `jobs` 地区识别任务改为复用同一份解析结果。
- 新增 `RegionsFromConfig` 汇总解析测试；类型边界基线 156 降到 148。

### 类型化边界第六批

- 任务启动命令类型化：新增 `ResolveRequest`、`AlbumVersionsRequest`、`AlbumPreviewRequest`、`VerifyRequest`、`QuickFixRequest`，`StartResolve`/`StartAlbumVersions`/`StartAlbumPreview`/`StartVerify`/`StartQuickFix` 不再接收原始 `core.Obj`。
- `VerifyRequest.HasIDs` 保留「显式空 ids」与「未给 ids」的区别，避免空选择回退整库；`QuickFixRequest` 用指针保留 `dry_run`/`fill_meta` 的显式 false/缺省语义，`ResolveRequest` 仍写入可供失败项重试的原始参数。
- 新增 HTTP 请求体到任务命令 DTO 的解析测试与显式空 ids 拒绝回退测试；类型边界基线 148 降到 143。

### 类型化边界第七批

- 通知域边界类型化：新增 `notify.Config`、`NotifySettings`、`EmailSettings`、`WecomSettings`、`NetworkSettings`、`JobSummary`、`JobNotice`、`TestResult`，由 `ConfigFrom` 一次性解析 `notify`/`net` 配置及默认值。
- `SendJobNotification`、`SendEmail`、`SendWecom`、`WecomHTTPClient`、`SendNotifyTest`、`NotifyGate`、`JobBody` 不再接收或返回原始 `core.Obj`；`/api/notify/test` 响应字段保持不变。
- 任务层新增 `jobNoticeFromSnapshot` 桥接，保留对两种历史失败明细形态（`[]core.Obj`、`[]interface{}`）的兼容；类型边界基线 143 降到 137。

### 类型化边界第八批

- 修复/下载任务启动命令类型化：新增 `FixRequest`、`DownloadRequest`，`StartFix`/`StartDownload` 不再接收原始 `core.Obj`；`StartQuickFix`、失败项重试与 HTTP/专辑补歌词入口统一改传类型化 DTO。
- `FixRequest.HasIDs`/`DownloadRequest.HasIDs` 保留「显式空 ids」与「未给 ids」的区别；`FixRequest.DryRun`/`FillMeta` 用指针保留显式 false 与缺省语义；下载模式由 `DownloadRequest.normalizedMode` 统一收口（含旧版 `overwrite=true` 等价 `all`），任务原始参数仍以规范化形式保存供失败项重试。
- 歌词选项解析抽成 `core.LyricOptionsFromFields`，供类型化请求与历史 map 请求共用；新增 HTTP 解析、DTO 回读、旧请求兼容与歌词字段等价测试；类型边界基线 137 降到 135。

### 类型化边界第九批

- 试听规格边界类型化：新增 `playback.ProbeInfo`（采样率/位深/声道/编码），`Prober.Probe`、`NeedsTranscode` 及 `PrepareDeps.Probe`/`NeedsTranscode` 不再接收或返回 `core.Obj`；ffprobe JSON 与内置解析统一落到结构体，缓存与转码判定共用同一字段模型。
- `/api/lyrics` 的 `play.sample_rate`/`bits`/`channels` 继续按旧 JSON 字段输出，未探到的字段仍为 `null`；同步更新播放、媒体与 HTTP 测试；类型边界基线 135 降到 131。

### 类型化边界第十批

- 歌词与候选检索边界类型化：`lyrics.Summary.Meta` 改为 `map[string]string`，`lyrics.TargetPath` 改收 `model.Track`；候选检索新增 `jobs.CandidatesRequest` 与 `albummeta.CandidateQuery`，`StartCandidates`、`CandidatesPayload` 与内部探测/来源过滤统一使用显式条件结构体。
- HTTP `/api/candidates` 仍按原查询参数（`track_id/title/artist/album/sources`）解析；候选来源过滤补充空值/all/逗号拆分测试；类型边界基线 131 降到 128。

### 类型化边界第十一批

- 整理预览与命名风格投影类型化：新增 `OrganizePreviewItem`、`OrganizePreviewSummaryView`、`OrganizeStyleView`，`OrganizePreviewItems`/`OrganizePreviewSummary`/`OrganizeStyle` 不再返回 `core.Obj`；补充 JSON 字段名与 `detected` 缺省协议测试。
- 入库/整理执行回执类型化：新增 `OutcomeReply`/`OutcomeNotePart`，`OutcomeResponse` 与 `IntakeMoveResult.Outcome` 使用结构体承接，`note_params` 以 `json.RawMessage` 保持旧 JSON 形态；HTTP 入库改路径与手动整理响应改用结构体输出，保留空 `note_code`、`note_params` 缺省与条件字段语义；删除未使用的 `IntakeError.Params`。
- 整理标签边界类型化：`OrganizeTagBatchFrom` 改收 `OrganizeTagBatchInput`，失败明细改为 `OrganizeTagBatchErrorItem`，`OrganizeTagCommand` 直接接收 `Inbox` 而不再传整份配置 map；类型边界基线 128 降到 119。

### 类型化边界第十二批

- 全自动任务入口类型化：新增 `AutoRequest`，`StartAuto` 改收 DTO；`Download/LocalFix/TagFix/AlbumMatch/Instrumental/FillMeta` 用指针保留「缺省沿用默认」与「显式 false」，标题参数用 `json.RawMessage` 承接；内部 `rawRequest`/`autoRequestFromRaw` 保持取消后重试的请求语义，自动刮削、实时监控、失败重试与 HTTP `/api/auto` 全部改走类型化请求；补充 raw 往返与请求体解析测试。
- 整理任务入口类型化：`StartOrganize` 的表单覆盖改为 `json.RawMessage`，`/api/organize/run` 在传输层完成配置清洗并序列化，任务内部解码后再合并，保留「预览与执行配置同源且不污染全局配置」的语义。
- 歌词预览边界类型化：`PreviewLocalLyric` 改收 `model.Track` 并在入口转回记录做路径校验；类型边界基线 119 降到 116。

### 类型化边界第十三批

- 入库完整性边界类型化：新增 `intake.IntegrityConfig`、`IntegrityParams`、`IntegrityPayload`，`jobs.CheckIntegrityForIngestDetail` 改收配置结构体，`IngestIntegrityIssue`/`IngestIntegrityWarning` 的参数与 `Payload()` 改用结构体；自动入库复用同一配置解析，保持默认开启与显式关闭语义。
- 手动入库命令类型化：`OrganizeOneCommand` 直接接收 `OrganizeOneConfig`（目标库/待整理/音乐目录）与 `CheckIntegrity func(src string)`，结果告警参数改结构体，失败附加参数用 `json.RawMessage` 显式承接；HTTP 层负责从整库配置提取命令配置，`WriteErrC` 改为接收 `any` 并保留旧 `core.Obj` 参数与空参省略行为；补充错误响应 `params.path`、空参省略与告警参数 JSON 形态测试；类型边界基线 116 降到 103。

### 类型化边界第十四批

- 曲目标记边界类型化：`fix.SetFlag` 返回新增 `fix.FlagParams`，`app.FlagTrack` 改返回 `model.Track` 与 typed 参数，`FlagBatch.Params` 改用 `FlagBatchParams`；HTTP 层继续输出完整 `track` JSON，并保留无参错误省略 `params` 的旧协议；补充标记参数 JSON 契约测试。
- 自动刮削边界类型化：`AutoNeedsAction` 统一改收 `model.Track` 并移除旧 map 入口，`AutoScrapeSnapshot` 改返回结构体，保持 `last_summary_parts` 深拷贝与空字段省略；补充状态快照 JSON 协议测试；类型边界基线 103 降到 99。

### 类型化边界第十五批

- 歌词保存/提交边界类型化：新增 `jobs.LyricConfig`（`bi`、`write_instrumental_lrc` 两项复检配置），`LyricCommit.Config`、`ApplyLyricSave`、`ApplyNoTimelineLyric` 不再接收整份 `core.Obj` 配置与曲目 map，统一改收 `model.Track` 与类型化配置；HTTP 层负责从完整配置提取 `LyricConfig`，歌词复检兼容边界集中到 `LyricConfig.toObj()`。
- 保持候选保存、来源标记刷新、无时间轴纯音乐占位、歌词编辑器/偏移保存与库记录落盘语义不变；补充歌词配置映射测试；类型边界基线 99 降到 96。

### 类型化边界第十六批

- 标签编辑边界类型化：新增 `app.TagEditFailParams`、`app.TagEditFailureItem`，`TagEditFail.Params`、`TagEditResult.Recs/Bases/FailedItems`、`AlbumMetaEditResult.FailedItems` 以及 `ApplyTagEdits`/`CollectOne`/`Fail`/`AppendTagFail`/`TagWriteTarget`/`TagEditOne`/`TagEditUpdates`/`TagEditWriteCover`/`ApplyTagEditFields`/`TagDetail` 全部改用 `model.Track` 与类型化结构；HTTP 层负责曲目 map 与 typed 结果转换，并保持 `error_items`、`params` 的旧 JSON 字段协议。
- 错误响应补齐兼容：`WriteErrC` 支持 `TagEditFailParams`，空参数仍省略 `params`，有 `detail` 无 `detail_code` 时沿用 `internal_error` 兜底；补充标签参数 JSON、空参数省略与详情码测试；类型边界基线 96 降到 81。

### 类型化边界第十七批

- 专辑元数据编辑边界类型化：新增 `app.AlbumTrackOverride`、`app.AlbumMetaSaveOptions`，`AlbumMetaEditRequest`、`AlbumMetaEditResult`、`AlbumMetaOneOut` 及 `AlbumMetaOne`/`AlbumMetaUpdates`/`CollectOne`/`AlbumMetaTargetID`/`FirstFieldForAlbum`/`SaveAlbumMeta`/`SaveExtraAlbumMetas` 改用 `model.Track` 与类型化结构；`ApplyAlbumTagLock` 改收 `*bool`，HTTP 层负责从请求体解析锁选项与兼容转换。
- 修复类型化后 `album_id` 重算结果未同步回 `AlbumMetaEditResult.Recs` 导致新专辑元数据未落到新 ID 的问题；保留 `ApplyOverrideMetaFallback`/`BuildAlbumMeta`/`ApplyAlbumTagLock` 的专辑元数据 map 兼容边界；补充锁选项解析测试；类型边界基线 81 降到 69。

### 类型化边界第十八批

- 歌词复检与复核标记边界类型化：新增 `model.LyricConfig`（`jobs.LyricConfig` 保留为类型别名），`jobs.RecheckTrack` 改收 `model.Track` 与 `LyricConfig` 并返回 `model.Track`；`jobs.ApplyLyricReview` 改为接收并返回 `model.Track`，低覆盖提示参数改用结构化 `lyricReviewParams`，JSON 键仍为 `coverage`/`tail_gap`。
- `albummeta.RecheckTrack` 回调、标签刮削复检队列、全自动修复/下载/歌词提交与 HTTP 整理同步路径全部改用类型化复检入口；歌词配置到旧扫描配置的转换集中在包内 `lyricConfigToObj`，任务内部整份配置提取集中在 `lyricConfigFromLegacy`；补充并调整复检签名、字段保留与低覆盖提示清除测试；类型边界基线 69 降到 67。

### 类型化边界第十九批

- 任务日志与实时条目类型化：新增 `model.JobLog`（时间、级别、文案、`log_code` 与 `log_params`）和 `model.LiveItem`（专辑实时进度条目），`Job.Logs`/`Job.LiveItems`、`Logf`/`LogP`/快照输出与 `AddLiveItem`/`resolveLiveItem` 全部改用类型化结构；JSON 字段名、空日志参数省略与实时条目截断口径保持不变。
- 备注与整理配置边界收敛：新增 `model.NoteParams`（`map[string]any` 定义类型）承接 `organize.NotePart.Params` 与 `intake.NotePart.Params`；`app.OrganizeCfg` 不再作为应用层公开边界，配置合并逻辑下沉为 `httpapi` 包内私有 `organizeCfg`；同步调整 jobs/app/httpapi 测试并补充任务日志、实时条目字段断言；类型边界基线 67 降到 61。

### 类型化边界第二十批

- 任务事件流类型化：新增 `model.JobEvent`（`kind`/`code`/`message`/`track_id`/`name`/`action`/`params`/`seq`/`t`），`Job.Events` 改为 `[]model.JobEvent`，`EmitEvent`/`EmitItem`/内部 `emit` 统一写结构体；保留 `seq` 单调递增、200 条环形缓冲、`?after` 增量过滤与可选字段省略规则，补充事件 JSON 契约测试。
- 任务参数边界收敛：`Job.TitleParams`、`Job.MessageParams`、`Job.Summary` 与 `JobLog.LogParams` 改用 `model.NoteParams`，`LogP`/`SetStageC`/`TickC`/`SetSummary` 及 `newJobC` 同步收口；`albummeta.ScrapeJob.LogP` 接口改为同一参数类型；JSON 字段名与快照形状保持不变；类型边界基线 61 降到 50。

### 类型化边界第二十一批

- 专辑元数据编辑边界收敛：新增 `model.AlbumMetaFields`（`map[string]any` 定义类型）承接 `app.BuildAlbumMeta`、`app.ApplyOverrideMetaFallback`、`app.ApplyAlbumTagLock` 及旧专辑平台映射清理；保留动态字段原样往返与原有字段语义，不改变元数据 JSON 形态。
- 任务请求参数类型化：新增 `jobs.RequestParams` 承接 `Job.Request` 与各任务族 `rawRequest()` 的规范化原始参数，继续供“继续任务/重试失败项”复用，不进入对外任务快照。
- 曲目变更集接口统一：`store.Change.SetTrack` 改为直接接收 `model.Track`，删除旧 `core.Obj` 转换入口与 `SetTrackModel` 双入口；显式保留调用方给出的存储键，兼容旧库键与记录 ID 不一致的脏数据；扫描封面回写、曲库批量保存、自动刮削与 watch 扫描及全部测试同步迁移。类型边界基线 50 降到 45。

### 类型化边界第二十二批

- 任务快照类型化：新增 `model.JobSnapshot`，`Job.Snapshot`/`Job.SnapshotAfter`、`Manager.List` 与 `Manager.LastDoneSnapshot` 统一返回结构体/指针；继续输出旧 JSON 字段名与省略语义（`queue_pos` 仅排队任务、`full` 仅 scan/auto 且保留 false），摘要与参数仍深拷贝隔离并发读写。
- 任务内部读取同步收口：自动刮削摘要/消息段、通知转换、访客脱敏视图与 HTTP 任务接口不再按 map 索引；补充快照 JSON 协议与摘要深拷贝测试，全部任务测试迁移到字段断言。类型边界基线 45 降到 42。

### 类型化边界第二十三批

- 歌词候选选择收回 HTTP 私有边界：`jobs.PickLyricCandidate` 的唯一调用方是 `/api/album/lyric-trans`，改为 `httpapi` 包内私有 `pickLyricCandidate`，逻辑不变（请求带歌词正文时直接采用，否则按 source+id/source+title 回查）；新增带正文不联网的回归测试。
- HTTP 请求体容器类型化：新增 `httpapi.RequestBody`（`map[string]any` 定义类型）承接 `ReadBody`/`ReadBodyWithLimit`/`ReadBodyOrReject`/`ReadBodyOrRejectLimit`，明确其仅属于传输入口，业务层仍使用类型化命令 DTO；请求体解析、空体、非法 JSON 与大小限制行为保持不变。类型边界基线 42 降到 37。

### 类型化边界第二十四批

- 专辑匹配元数据边界类型化：新增 `albummeta.AlbumNameInput` 承接 `/api/album/name` 的匹配参数，`BuildAlbumNameMeta` 改收结构体并返回 `model.AlbumMetaFields`，`SaveAlbumMeta` 同步改收 `model.AlbumMetaFields`；HTTP 层负责解析 `album_meta_id`/`id` 优先级、曲目数组与显式 `score`（保留 0），缺省 `score` 仍为 100；补充默认值、显式 0 分与请求体解析测试。
- 曲库缓存视图类型化：新增 `store.LibraryPayload`（`map[string]any` 定义类型）承接 `LibraryBuilder` 注入与 `LibraryCacheT.Get()` 返回的曲库 JSON 视图，明确其只用于 `/api/library` 缓存与只读投影，不改变视图字段与缓存失效语义。类型边界基线 37 降到 35。

### 类型化边界第二十五批

- 整理配置边界统一：新增 `organize.Config`（整理目录、模板、覆盖策略、复用专辑目录开关与 `RegionConfig`）及唯一原始配置入口 `ConfigFrom(core.Obj)`；`Collect` 改收 `Config`，不再自己拆整份配置 map，`RegionsFromConfig` 收回包内私有 `regionsFromConfig`。
- 生产调用方（HTTP 整理预览且同时用于错误/ACL 路径、全自动入库、手动整理任务与地区页/曲库统计/地区识别任务）统一改走 `organize.ConfigFrom(...).Regions` 或传入 `Config`；补充空配置默认值、字段裁剪与 `reuse_album_dir` 覆盖解析测试。类型边界基线 35 降到 34。

### 类型化边界第二十六批

- 曲目仓储只读遍历与歌词路径校验类型化：`library.TrackRepository` 的 `Each` 改为 `func(model.Track)` 回调，直接遍历 `walkTracks` 结果；`LrcPathOK` 改收 `model.Track` 并读取 `Path`/`LrcPath`。专辑元数据、标签、库统计、专辑清理、歌词候选/保存/试听/复核与本地试听预览调用方同步迁移，筛选逻辑直接按字段读写。
- 更新仓储测试与 stub 测试桩；类型边界基线 34 降到 30。

### 类型化边界第二十七批

- 配置脱敏函数收回 `httpapi` 包内私有：`configForClient`/`configForViewer` 只服务于 `/api/config` 与登录引导接口的响应裁剪，不再作为可复用公开 API 暴露；同步迁移包内调用与测试，并把原来的 Cookie 明文扫描、邮箱非敏感字段保留断言并入 `client_config_cover_test.go`。类型边界基线 30 降到 28。

### 类型化边界第二十八批

- 曲目三方合并入口类型化：`library.MergeTrackSave` 改为接收 `*model.Track`（`nil` 表示无读取基线或库中已不存在）并返回 `model.Track`，逐字段比较与删除判定收在包内 `mergeTrackSaveObj`；`internal/jobs` 的监听重扫合并与复检测试同步迁移。类型边界基线 28 降到 27。

### 类型化边界第二十九批

- 曲目仓储全量列表类型化：`TrackRepository.List` 改为 `ListTracks() []model.Track`，删除旧的 map 版 `List` 与只服务它的 `walk`；应用层曲库视图、专辑重算/标签编辑、整理后索引同步、全自动/下载/修复/核对任务与计数类测试统一改走类型化列表，确实还需要原始 map 的既有内部算法在调用处集中转换。类型边界基线 27 降到 25。

### 类型化边界第三十批

- 曲目仓储读写边界统一为 `model.Track` 类型化方法：`TrackRepository` 只保留 `ListTracks`/`GetTrack`/`SaveTracks`/`Each`/`LrcPathOK`/`CurrentLrcPaths`，删除旧 map 版 `Get`/`SaveBatch` 与多余的 `TypedTrackRepository` 包装；应用层、HTTP、任务、专辑元数据回调与测试统一迁移，确实需要原始 map 的包内算法在边界集中转换。旧 `SaveBatch` 调用方传入的 map 不应再依赖“落盘后原 map 被删 `prev_id`”这种隐式副作用，落盘记录不保留 `prev_id` 的不变量仍由测试守住。
- 清理剩余公开边界对 `core.Obj` 的命名依赖：`model` 的 `LibraryFromObj`/`AlbumFromObj`/`TrackFromObj`/`IssueFromObj`/`TracksFromObj`/`TracksToObj`、`Obj`/`ObjExact` 方法、`Library.Stats`/`Extra` 与 `Album.Extra`、`notify.ConfigFrom`/`organize.ConfigFrom` 以及 `albummeta`/`fix`/`match`/`provider`/`scan`/`store` 的 `Obj` 别名统一显式写成 `map[string]any`。由于 `core.Obj` 本身就是 `map[string]interface{}` 的别名，类型完全同型、JSON/旧数据与调用方源码兼容，只是公开面不再暴露 `core.Obj` 这一历史名字。
- 类型边界基线从 25 项降到 0 项，`tools/typed_boundaries_allowlist.json` 清空；同步更新模块说明、过时注释与测试辅助函数。

### 类型化边界第三十一批

- 彻底删除 `core.Obj` 类型别名：`internal/core/types.go` 不再定义 `Obj`，生产与测试代码中全部 `core.Obj` 及 `core` 包内未限定的 `Obj` 类型引用统一替换为标准 `map[string]any`，并清理因此失效的 `core` 导入。
- 由于原 `core.Obj` 本身就是 `map[string]any` 的类型别名，本次替换不改变任何 JSON、SQLite、HTTP 或前端协议；字段断言、深拷贝、设置保存与旧数据读写行为保持不变。
- 更新类型边界文档与开发说明：后续 `check_typed_boundaries.py --strict` 继续防止导出面重新引入 `core.Obj`，白名单保持为空；业务主链的类型化 struct 继续按领域推进，动态 JSON/codec 边界显式使用 `map[string]any`。

### 类型化边界第三十二批

- `internal/jobs/preview.go` 专辑下载预览从整份 `map[string]any` 收口为领域结构体：顶层 `albumPreview`、平台信息 `previewPlatform`、计数 `albumPreviewCounts`、逐曲 `trackPreviewItem`、本地歌词 `previewLocal`、候选 `previewCandidate`、差异 `previewDiff`；预览缓存、并发逐曲计算与单曲决策状态全部按字段读写，只有配置/平台元数据等外部输入仍保留原始 map。
- JSON 字段名、可选字段省略规则与旧协议保持一致；`StartAlbumPreview` 通过 `previewSummary` 把类型化结果转成任务快照使用的 `model.NoteParams`，并同步更新预览缓存与单曲早退分支测试，新增 JSON 契约测试锁定顶层与逐曲字段。

### 类型化边界第三十三批

- 全自动整理管线的数据源收口为 `[]model.Track`：`autoRun.source`、`recordMap`、`refreshSource`、选片读取、扫描落库、补歌词队列、本地修复/统一格式以及专辑匹配去重均改用类型化曲目；只在 `fix`/`match`/`albummeta` 等仍接收原始 map 的算法入口处按需调用 `model.Track.Obj()` 转换。
- `inScope` 保留 map 版供跨包回调使用，包内新增 `inScopeTrack`/`inScopeIDs` 避免重复解析；`uniqueAlbumIDs` 改为接收 `[]model.Track`，测试夹具同步迁移，JSON、任务摘要与文件处理行为不变。

### 类型化边界第四十九批

- 曲库原始对象与旧 JSON 动态边界收口到命名类型：`app.viewObj`、`model.rawObj`、`core.rawObj` 替代业务文件中的裸 `map[string]any`；`library` 与 `cmd/musiclibdoc` 统一改用 `store.Obj`；`store` 包内旧配置/持久化动态对象统一使用 `store.Obj`（`LibraryPayload` 保留命名类型）。本批覆盖 `app` 的曲库视图投影、`model` 的曲库/曲目/专辑转换、`core` 的通用旧数据辅助与错误参数、`library` 批量合并与 `store` 的 JSON/SQLite/审计边界；业务含义不变，测试全部通过。生产 Go 代码 `map[string]any` 出现次数从 423 降至 189。

### 类型化边界第五十批

- 任务层与 HTTP 边界命名类型化：`jobs.rawObj` 承接任务配置快照、旧曲库记录、平台原始结果、请求兼容字段与任务摘要历史行；`httpapi.rawObj` 承接 HTTP JSON 请求体兼容字段、配置补丁、动态响应对象与脱敏投影。所有非测试生产代码中的裸 `map[string]any` 声明、断言与复合字面量统一替换为包内命名别名，JSON 字段与旧协议语义保持不变；测试同步通过。生产 Go 代码 `map[string]any` 出现次数从 189 降至 37。

### 类型化边界第五十一批

- 其余动态对象包收口：`fix`、`albummeta`、`provider`、`match`、`scan`、`store` 继续使用各自 `Obj` 命名边界；`notify`、`organize` 新增 `rawObj` 边界；`notify` 通知配置/webhook JSON、`organize` 地区配置解析与分类规则收集、`fix` 曲目标记开关、`albummeta` 候选探测与标签刮削、`provider` 错误诊断均不再直接出现裸 `map[string]any`。
- 边界统一：将各包动态对象别名统一指向 `core.RawObj`，全仓生产 Go 代码只在 `internal/core/raw_types.go` 保留唯一底层定义；同时扩展 `tools/check_typed_boundaries.py --strict`，禁止 `core/raw_types.go` 之外再新增裸 `map[string]any`。生产 Go 代码 `map[string]any` 出现次数从 37 降至 1（唯一规范定义）。

### 类型化边界第四十八批

- 整理配置结构体扩展：`organize.Config` 新增 `DeleteSource`、`AutoIngest`、`AutoIngestDelay`、`VerifyIntegrity`、`FFmpegPath`、`FFprobePath`，`ConfigFrom` 统一完成默认值与范围收敛；`httpapi` 的 CUE 输出/列表目录、整理预览/标签入库、地区规则根目录、手动入库配置，以及 `jobs` 的整理预检、地区根、无损检测、自动入库延迟全部改读 `organize.Config`，不再各自拆 `organize` 嵌套 map。
- 修复流程类型化：`jobs_fix_run.go` 的 `runItem`/`applyActions`/`chooseActions`/`autoActions`/`runOneAction`/`issueForAction`/`commitItem` 改用 `model.Track` 与 `model.Issue`，基线直接 `Clone()`，待落盘基线保存 typed 副本；仅在 `fix.RunActionWithOptions` 与 `scan` 旧算法入口保留记录 map 边界。
- 扫描合并与歌词复检类型化：`carryLrcPath`、`trackKeepsWhole`、`trackTouchedSince` 改收 `model.Track`（读取 `LrcPath`、`Verify` 与 `Extra` 中的 `edited_at/flags_at/compare`），`carryRenamedTracks`/`mergeTrackState` 直接消费类型化字段；`keepOldCoverOnFlushFailure` 的基线改为 `model.Track`。自动刮削标签队列改为 `[]model.Track`，删除 `getRec` 包装；`getRec` 历史调用点迁移到 `getTrack`。
- 读取与 HTTP 投影类型化：`app.Service.Tracks` 直接遍历 `[]model.Track` 不再构造中间 `[]map[string]any`；诊断报告 `GET /api/report` 改走仓储 `Each(model.Track)` 读取曲目与问题详情；`albumMetaUpdates` 接收 `model.Track`。同步更新 `auto_scrape_report_test.go`、`jobs_auto_ingest_test.go`、`jobs_merge_path_test.go`、`recheck_sig_test.go`、`album_meta_cover_test.go` 等测试。本批生产 Go 代码的 `map[string]any` 统计从 453 降至 423，横跨 `organize`、`jobs`、`httpapi`、`app` 四个包。

### 类型化边界第四十七批

- 歌词核对链路改用领域类型：`internal/jobs/verify.go` 新增 `VerifyResult{ID,Name,Status,Detail,Sim,Source,Instrumental}`，`checkTrackWithRepo`、`verifyLocalPrecheck`、`verifyBase`、`verifyRemote` 改为接收并返回 `model.Track`/`VerifyResult`；`verifyOne`、`verifyReusable`、`applyResult` 直接读写 `model.Track` 字段，不再在每首歌开始前转换成整份 map，仅在 `provider.SearchAll` 与 `scan` 问题重算边界转换。
- 下载与自动补歌词流程类型化：新增 `autoRun.getTrack` 统一从曲库或预检快照读取 `model.Track`；`jobs_download.go` 的 `runItem`/`keepExistingLyric`/`fetchAndWrite`、`jobs_auto_lyric.go` 的纯音乐占位与 `downloadOne`/`saveDownloaded` 改为直接传递 `model.Track`，待落盘基线直接保存 typed 副本，仅在 `fix` 的歌词读写边界集中转换。
- 自动修复与格式统一类型化：`jobs_auto_fix.go` 的 `fixOne`/`formatOne`/`autoActs`/`actionAllowed`、`organize_guard.go` 的 `pathOwned` 与 `jobs_lyric_compare.go` 的 `finalizeLocalLyric` 改为消费 `model.Track`，动作挑选与人工标记直接读取 `model.Track.Issues` 和 `Issue.Extra`；`fix.RunActionWithOptions` 仍保留原始 map 边界并在 `runActs` 内转换。同步更新 `audit8_test.go`、`watch_verify_path_test.go`、`jobs_merge_path_test.go`、`auto_actions_test.go`、`jobs_auto_stages_cover_test.go`、`organize_guard_test.go`、`jobs_lyric_local_cover_test.go`。本批生产 Go 代码的 `map[string]any` 统计从 465 降至 453。

### 类型化边界第四十六批

- 标签编辑与专辑元数据 HTTP 边界继续类型化：`selectTagEditTargets`/`selectTagEditTargetsOrFail`、标签预览直接消费 `model.Track`；专辑元数据覆盖请求改为 `app.AlbumTrackOverride`，本地旧结果类型与转换包装删除，测试同步迁到 `model.Track`/`app` 类型。
- 平台请求统计快照改为 `provider.RunStatsSnapshot`/`RunStatsSourceSnapshot`，任务收尾统计与 Cookie 提示直接读取结构体字段；歌词摘要行与坏行样例改为 `lyrics.PlayLine`/`BadLineSample`，`/api/lyrics` 与 LRC 统计响应同步类型化。
- 统一错误响应改由 `httpapi.errorResponse` 输出，`WriteErrC` 与响应编码失败分支共用；入库账本、标签刮削、CUE 分割、修复、歌手别名建议的错误/日志参数改用 `model.NoteParams`；审计写入、事务附加参数、自动任务快速修复与无损结论 `toObj`/`losslessInfoFromObj` 同步收口。本批生产 Go 代码的 `map[string]any` 统计从 550 降至 465。

### 类型化边界第四十五批

- 最近入库响应改用 `intakeItemView`/`intakeNotePartView` 输出，可空字段用指针保持原 JSON 字段存在性；曲目索引改为 `map[string]model.Track`，备注参数脱敏统一使用 `model.NoteParams`。
- 平台状态快照改用 `sourcesSnapshotView`/`sourceStateView`，探测结果使用具名的 `probeSample`；HTTP 辅助函数统一接收 `RequestBody`，`causeDetail`/`cueParseDetail` 与 CUE 条目错误参数改用 `model.NoteParams`。
- 任务结果行与跳过行改用 `model.NoteParams` 输出，摘要读取新增 `noteRow` 兼容类型化行与历史 JSON map；整理任务日志/说明参数、无损检测摘要同步收口。本批生产 Go 代码的 `map[string]any` 统计从 606 降至 550。

### 类型化边界第四十四批

- HTTP 响应 DTO 继续扩面：专辑名保存/取消匹配、标签编辑/标签预览、曲库专辑/曲目/单曲与批量标记、登录/登出/改密、CUE 分割/补标签、日志尾读、单段/全曲频谱、媒体缓存/封面 GC、扫描诊断清单全部改用结构体输出，旧 JSON 字段、空值与省略规则保持不变。
- 频谱接口内部同步类型化：单段谱面缓存改为 `spectrumResponse`，全曲谱面改为 `fullSpectrumResponse`，缓存命中直接复制结构值；自动刮削摘要段改为 `autoscrapePart`，`hasAutoActionableIssue` 直接读取 `model.Track.Issues`，不再经 `Track.Obj()` 往返。本批生产 Go 代码的 `map[string]any` 统计从 650 降至 606。

### 类型化边界第四十三批

- 任务日志、事件、汇总与说明参数统一收口为 `model.NoteParams`：`internal/jobs` 非测试源码的 200 处原始 map 字面量改为具名类型，请求重试解析函数签名同步接收 `RequestParams`/`model.NoteParams`。
- HTTP 错误与备注参数改用 `model.NoteParams`：`WriteErrC`、`core.NewAppError`、`core.NewDetailError`、任务条目 `ErrorParams` 与缓存/清理响应的 `message_params` 不再直接拼匿名 map；`WriteErrC` 增加 `model.NoteParams` 分支并继续补 `detail_code`，旧 JSON 形态保持不变。
- 整理执行/随行说明参数、入库撤销与改路径说明参数、配置恢复与数据库保存错误参数同步收口；批量标记跳过明细改为 `FlagSkipped` 结构体，`reason_params` 字段保持原协议。本批生产 Go 代码的 `map[string]any` 统计从 946 降至 650。

### 类型化边界第四十二批

- 入库统计聚合改为结构体：`trackStatsAcc` 直接读取 `model.Track` 字段与 `Issues`，分类/问题/歌手/格式统计改用 `countRow`、`issueStatRow` 与 `libraryStatsResponse`，缓存保存类型化结果，JSON 字段与排序保持不变。
- HTTP 响应 DTO 扩面：整理预览/执行/标签/批量标签、地区识别/忘记/手工归类/库根目录、健康检查/配置恢复/配置保存/状态、任务列表与取消、最近入库/撤销/忽略/确认、专辑元数据编辑全部改用结构体输出；访客任务快照改为 `viewerJobSnapshotView`，专辑元数据编辑的曲目列表直接使用 `[]model.Track`。

### 类型化边界第四十一批

- 歌词接口改用结构体响应：`/api/lyrics`、`/api/lrc/edit`、`/api/lrc/save`、`/api/lrc/offset` 与 `/api/preview` 由 `lyricsResponse`、`lrcEditResponse`、`lrcSaveResponse`、`lrcOffsetResponse`、`lyricsPreviewResponse` 输出，`lyricsTrack` 与歌词提交链路直接使用 `model.Track`，播放规格改用 `lyricsPlayInfoView` 保留采样字段空值语义。
- 诊断接口与封面自检同步类型化：目录体检、Cookie 检测、网络探测响应改为结构体，封面诊断直接接收 `[]model.Track` 并按 `Track`/`Extra` 字段统计分组，只在调用旧封面上游时集中转换。
- 频谱与全曲频谱接口复用类型化曲目读取，频谱缓存键与已存无损结论不再经原始 map 索引；JSON 协议保持不变。

### 类型化边界第四十批

- 任务结果行收口为结构体：下载、修复、无损检测分别改用 `downloadDoneItem`、`jobDoneItem`、`jobIssueItem` 记录成功/跳过/失败项，待落盘列表同步类型化，只在写 summary 与事件流时通过 `toParams` 转回旧 JSON 协议。
- 整理任务明细改为 `organizeDetail` 结构体列表，summary 的 `items` 字段 JSON 形态保持 `src/dst/status/note`。

### 类型化边界第三十九批

- 整理后标签同步与专辑元数据迁移改为类型化曲目：`syncLibraryIndexAfterOrganizeTagsWithRepo` 直接遍历 `repo.ListTracks()`，`migrateAlbumMetaAfterReidWithRepo` 接收 `[]model.Track` 并读取字段；专辑标签编辑与元数据编辑保存索引时直接复用 `app` 返回的 typed `Recs/Bases`，仅在整组重算需要旧扫描口径时做局部转换。

### 类型化边界第三十八批

- CUE 列表接口改用结构体响应：新增 `cueListResponse` 与 `cueItemView`，`cueItem`、`cueWalkItems`、`maskCueItems` 全链路返回 `cueItemView`；路径脱敏、解析错误、多 FILE 模式与 `files` 空数组语义保持原协议。

### 类型化边界第三十七批

- 歌手地区接口改用响应结构体：`regionListResponse`、`regionRow`、`regionCatView` 承接 `/api/artist-regions` 的展示行、分类下拉与统计字段，`regionView.rows` 返回 `[]regionRow`，JSON 字段与原协议保持一致。

### 类型化边界第三十六批

- 无损检测结论改为 `losslessInfo` 结构体读写：`verdictInfo`、`losslessInfoFromObj`、`toObj` 与 `hasReason` 统一字段语义和默认值，落库与前端 JSON 协议保持原样；扫描合并复原 issue 与筛选增量跳过均基于类型化结论。
- 专辑一致性检测直接遍历 `TrackList()`，不再构造整库原始 map 快照；`albumLosslessStats`、`albumsHintCandidate` 改用 `model.Track` 和 `losslessInfo`，候选曲目的基线/更新记录按 `Clone` 后写回 `Extra`。

### 类型化边界第三十五批

- 下载、修复与歌词核对任务的待落盘批次统一为 `[]model.Track`：`downloadRun`、`fixRun`、`verifyRun` 的 `pendingFresh`/`pendingBase` 或 `pending`/`pendingBase` 改为类型化曲目并通过 `saveTracks` 保存，`rollbackRenamed` 改为接收 `model.Track` 并直接比较路径字段。
- 真假无损与专辑一致性批次的待落盘队列改为 `[]model.Track`：`losslessItem.base`、`losslessPending`、`albumHintBatch` 全部类型化，`collectLosslessItems` 直接遍历 `TrackList()`；删除已无调用方的 `saveTrackObjs`，任务层批次保存统一走类型化入口。

### 类型化边界第三十四批

- 自动整理管线的待保存批次统一为 `[]model.Track`：`lyricBatch`、`fixBatch`、`fmtBatch` 与纯音乐占位队列的 `pending`/`pendingBase` 全部改为类型化曲目，新增 `saveTracks` 直接调用类型化仓储保存。
- 修复/统一格式阶段仅在 `fix.ApplyManual` 等仍接收 map 的算法入口临时转换，复检结果直接落回 `model.Track`；`renamedScopeIDs` 改为接收 `[]model.Track` 并从 `Extra` 读取 `prev_id`，避免批次边界再次拼接原始 map。

## 2.3.20
- 设置页「扫描并发」「最低匹配分」填 0 现在真的能存下来了：以前 `Number(x) || 默认` 把显式 0 改写成 4 / 60，界面提示写着「0 = 默认」却永远存不进去；同时把前端的兜底默认值逐项对齐服务端出厂值（`tag_write`、`skip_hidden`、`write_instrumental_lrc`、`auto_scrape`、`watch`、三条通知时机），缺键时界面显示的开关状态与后端实际行为一致。
- 「扫描并发 0」的提示文案改成实话：0 不是「按机器自动」，后端固定按 4 跑（`scanWorkerCount` 把 <=0 当 4，上限 8）。
- 路由授权矩阵改成自动守卫：新增 `internal/httpapi/routes_authz_test.go`，解析路由表要求 88 条 `/api/` 路由每条都显式归类（只 POST 的写接口 / GET 读 POST 写的双方法接口 / 纯只读），双方法接口的处理器必须自查 `r.Method`；并用整张 `postOnlyAPIs` 覆盖 GET、HEAD、PUT、DELETE、PATCH 五种方法。清单里漏登记、或删了路由忘了删清单，测试都会失败。
- 22 个写接口补上具体审计动作码（`organize/run`、`intake/move`、`cue/split`、`lossless`、`job/cancel` 等），此前它们统一记成「写操作」，事后再看审计日志分不出是谁整理了库、谁删了源文件。
- 文案门禁新增第 4 项检查：后端审计动作码与词典里的 `@audit/<code>` 双向一一对应（缺词条英文界面会露中文，多词条是死配置）。检查当场抓到 `job_resume` 一直没有英文词条，已补。

频谱弹窗改为「打开即看全曲」，检测改为全曲五段取证；同时修掉几处误判、误报与会在 NAS 上放大成故障的细节。

### 新增

- **全曲时频谱**：打开即是全曲时间轴与 0-22.1k 频轴，逐帧 2048 点 Hann 窗；超 10 分钟只画前 10 分钟，采样率高于 48k 按 48k 分析。
- **全曲平均曲线**：曲线页签改为整首平均谱（512 点），不再只算某一段。
- **固定参考线**：时频谱 16k / 21.5k 两条虚线，曲线页签同样带文字标注，两图下方各有一行图例说明。
- **顶部奈奎斯特刻度**：右上角标「22.1k 奈奎斯特」，画布高度由 300 调到 320。
- **专辑一致性线索**：同专辑已有 ≥1/3 且 ≥2 首判为有损/升频时，其余无损曲目加 `album_mixed_source` 线索，等级不变。
- **容器参数与声道来源**：判定记录 `channels` / `bits`，弹窗顶部显示「声道 L · 容器 2 声道 / 16bit」，多声道另提示已下混两路。
- **平台成绩单**：任务结束时汇总各源检索、空结果、取词失败、空正文与 429/风控次数，写进任务日志与摘要。

### 修复

- **结论不稳定**：改为在「够响的段」里取最差一段，同一文件重复检测不再摇摆。
- **整段被砍漏判**：五段铺满全曲主体、最差段胜出，只有半段带墙的也能判出。
- **单段定罪过脆**：断崖要求两段独立成立，单段改判存疑并留 `hf_cliff_single`。
- **渐变低通被放过**：16-20k 相对 8-12k 缩水 ≥28dB 判存疑，15-28dB 仍只记线索。
- **位深检测卡顿**：低位恒零改为桶计数，38 万样本回到毫秒级，原先单首多等 4-15 秒。
- **静音误判注水**：位深窗口落在数字静音时零样本不参与统计，占比过半不出结论。
- **左右反相误判**：两声道分别分析取更差一条，不再因互相抵消被当成静音。
- **检测中误报**：写库期间暂停自动刷新，任务收尾再统一刷新。
- **频谱报 503**：频谱与检测统一 ffmpeg 解析顺序，设置项不可用时退回 PATH。
- **时频谱内存**：直接引用 16bit 解码缓冲，10 分钟曲目峰值 728MB 降到 322MB。
- **排队不可取消**：关弹窗即退出排队；拿到槽位后那 3-5 秒计算本身不响应取消。
- **0Hz 与奈奎斯特偏亮**：改为线性幅度减半，断崖落差不再被低估。
- **依据显示英文码**：原因码译成中文，未知码原样显示。
- **Cookie 过期整批失败**：带 Cookie 被 3xx/401/403 挡住时换空 Cookie 重试一次，429 不降级。

### 说明

- 抽样 3 段改 5 段 8 秒，单首解码量增约 60%，全库检测更长；判据常量未动。
- 两种图一次解码算出，切页签不重算；结果只活在弹窗里，关掉即丢。
- 判定口径有变化，升级后建议跑一次「强制重算」；重算后断崖值普遍变大，`cliffMinDB=22` 尚未重新标定。
- 版本 2.3.20，可直接覆盖升级；判定结果仍在 `data/tracks.sqlite` 的 `lossless` 字段。

## 2.3.19

这一版给自动入库补上通知，并修掉失败提醒重复推送的问题。

### 新增

- **自动入库通知**：设置 → 通知设置新增「自动入库完成时通知」。每轮入库有结果时发一条摘要（入库多少首、失败多少首、首个失败原因），走现有邮件 / 企业微信渠道，默认关闭。
- **失败只提醒一次**：同一个失败文件版本只通知一次；文件改动或重新入库后会再次提醒，避免每 60 秒重复推送。

### 修复

- **失败原因缺失**：读取文件信息失败时，通知里也会带上具体文件名和错误原因。

### 升级说明

- 版本 2.3.19，可直接覆盖升级；升级前建议备份 `data/`。
- 需要入库通知请到「设置 → 通知设置」勾选「自动入库完成时通知」。

## 2.3.18

这一版加入中英双语界面，并去掉启动阶段的全库磁盘访问；同时收口了错误提示与若干诊断问题。

### 双语界面

- **语言切换**：设置页与登录页都可切换「简体中文 / English」，选择保存在浏览器；默认简体中文。
- **统一文案层**：页面文案、任务标题与明细、成功提示、错误提示、修复说明都走同一份文案表，英文模式不再混入后端中文。
- **结构化错误**：后端错误改为「错误码 + 参数」，前端按当前语言渲染；批量改标签、CUE、整理、入库、封面、歌词、标签的逐项失败原因都能本地化。

### 启动与性能

- **不再全库扫盘**：写入事务残留改为「写到哪个目录就清哪个目录」，扫描时顺带清理超龄留底；启动不再遍历整个音乐库。
- **缓存清理后台化**：缩略图与试听缓存清理改为启动后延迟执行，不阻塞服务监听，也不会一启动就把所有磁盘叫醒。

### 其他改进

- **部署可调**：试听缓存上限、封面 TTL、ffmpeg 路径可用环境变量覆盖，安装环境不同也能统一配置。
- **日志统一**：服务端文件日志统一英文，便于英文界面下排查。

### 修复

- **平台诊断**：候选检索出错时，结构化诊断明细不再恒为空。
- **歌词读回**：写后读回出现 I/O 错误时，提示不再误用「内容不一致」文案。
- **通知测试**：中文界面下的通知测试结果不再被英文兜底替换。
- **文案重复**：清理重复文案 key，避免译文被后一条静默覆盖。
- **写入事务**：失败提示保留「已自动还原 / 已删除新建文件」的真实结果。
- **未知字段**：清空能力表之外的字段时返回带分类的错误。

### 升级说明

- 版本 2.3.18，可直接覆盖升级；升级前建议备份 `data/`。
- 语言默认简体中文，需要英文请在「设置」或登录页切换。

## 2.3.17

这一版收口 2.3.16 之后发现的问题，集中在最近入库、地区分类和别名归并。

- **最近入库**：确认与待确认分开显示；整张专辑可补拉完整曲目；超过 30 天自动归档；分页、撤销和批量更新不再互相覆盖。
- **完整性校验**：ffmpeg 探测统一；手动 / 整张入库缺 ffmpeg 时提示后继续，自动入库仍然严格，识别不了的文件原地不动。
- **地区**：类别表删行、清空国家码保存后真正生效；分配表按展示名判断字形，汉字名不再误显示为「其它」。
- **别名归并**：独立歌手不再被团体别名并走；有歧义的写法不再静默生效；清单去掉重复行和会撞车的写法。

### 升级说明

- **地区类别表保存过之后，新版内置的国家码不会自动补回**：需要时请在该表里手工加回，或清空后重新保存一次。
- **别名归一规则调整**：以「乐队 / 组合 / 乐团」结尾的短名不再压到单字（如「信乐团」不再等同「信」）。以前配过这类写法的手工别名，可能需要按新键重配。
- 其余升级步骤同 2.3.16；升级前建议备份 `data/`。

### 近期补充修复

- **稳定性**：改专辑名不再出现卡片分裂；系统授权目录为空时也不再反复查询。

## 2.3.16

这一版把「待整理」做成了完整工作台：自动入库、完整性校验、按专辑入库、批量改标签、最近入库和撤销都在一页完成；分类、格式和性能也一起补齐。

### 待整理与入库

- **自动入库**：新歌放稳后自动进库，识别不了的留在原地等人处理。
- **入库前校验**：完整解码一遍，下载一半的文件不会被搬进库。
- **按专辑成组**：预览按专辑分组，可整张一次入库；一次最多 500 首，封面原图不超过 12 MB。
- **批量改标签**：同一张专辑的艺术家、专辑艺术家、专辑名、封面可一次改；留空不改，标题和音轨号仍按每首保留。
- **最近入库**：刚入库的曲目留在清单里，可改路径、改标签、确认、撤销或忽略；整张入库后可一次撤回，歌词和封面一起退回。
- **库内改标签**：已入库的曲目可直接改标题、歌手、专辑、音轨号等。

### 地区与分类

- **地区类别表**：类别、文件夹名、国家码一张表改；华语、日韩、欧美、其它四类开箱可用。
- **怎么判**：内置 1500+ 歌手名单，命中不联网，找不到再查 MusicBrainz；新马泰等地汉字名进华语，英文名走兜底，认不出进「其它」。
- **可调**：某位歌手可手工固定到一类；地区分类、性别细分都能单独关。
- **别名合并**：Adele 和「阿黛尔」算同一位。

### 整理、标签与格式

- **整理全流程**：预览、改路径、入库、撤销一条线；自动入库不覆盖旧文件；六套命名模板，也能按现有库反推。
- **CUE**：整轨按 `INDEX` 切成单曲；一轨一文件的只补标签。
- **格式**：OGG / OPUS / WMA 能读标签和封面，WMA 不能播时自动转 MP3。
- **标签更稳**：M4A 不再重复写，ID3v1.1 补齐，坏封面直接拒绝；MP3 时长优先读 Xing/Info，`TLEN` 写错也不影响校验。
- **更省更快**：首屏先发专辑骨架，曲目详情用到再取；核对时可跳过纯音乐；反代挂在子路径下也能正常调接口。

### 重要修复

- **路径安全**：软链、跨库、同文件覆盖都会被拦住。
- **入库与撤销**：账本坏了不搬文件，失败会回滚，撤销退不回会报数。
- **格式与歌词**：多文件 cue 不再误切，支持 GBK / Big5；假名、韩文不再误判，广告行不再误杀。
- **任务与配置**：队列不卡死，扫描、整理、下载不互相踩；旧配置不会顶掉新配置，目录树大小写不会点错。
- **网络与打包**：修长期运行后整站 403，补 SSRF 防护和登录限流；停服先等在途任务，升级失败自动回滚。
- **补充**：经软链进入的库也能收到文件变化；空库不误清，坏目录跳过并提示；旧封面不丢；不能删时给出可照做的授权提示；升级前备份和异常兜底更稳。

### 性能与稳定性

- **曲库更快**：SQLite 存储，单曲保存从 8.4 ms 降到 2.9 ms；统计、目录树、封面按需缓存；多个定时器合并成一个。

### 升级说明

- 升级前建议备份 `data/`。
- 首次启动自动迁移 `tracks.json`，失败会回退。
- 2.3.16 已包含 2.3.15 之后全部改动，不用逐版本升级。
- 装过 2.3.16–2.3.60 内部测试版的，先卸载再装，避免降级被拒。
- 本包已签名；上架仍按飞牛流程。

## 2.3.15

内部代码整理：清理迁移遗留的兼容代码、收紧内部共享状态。功能与界面均无变化，无需升级操作。

## 2.3.14

目录视图的标签编辑和搜索大幅增强，同时修掉一批会影响批量写盘的问题。

- **快速修改标签按勾选写入**：按钮显示勾选数量，未勾选时禁用；弹窗列出将要修改的曲目和可写状态，不再默认整夹全选。
- **可统一换封面**：jpg / png / webp，不超过 12 MB，留空则不动；确认后写入所有勾选曲目，界面立即生效。
- **可改演唱者**：曲目没有专辑艺人标签时，建议同时填「专辑艺人」锁定分组，避免下次扫描重新投票归属。
- **搜索增强**：左栏目录树可按歌名 / 演唱者命中目录；目录模式右侧新增歌曲搜索框。
- **修复**：同一时刻只允许一个修复任务；改专辑名 / 专辑艺人后不再裂卡或按旧名匹配，拆分出的新卡不再重复带原专辑的平台封面与映射；大封面上传 413 已修。
- **新增目录写权限自检**：设置 → 乐库目录可查看各目录可写状态，标出不可写的子目录，并支持手动重新探测。
- **预检如实提示**：明确显示「将写入 N 首（未写入）」，不再把不可写曲目算成会写入。
- **减少空扫描**：实时监控忽略纯权限刷新事件；保存配置时若正在写盘，权限探测自动顺延，不再丢失。

## 2.3.13

- 左栏「歌手 / 专辑」与「目录」改为两个独立模式，切换时各自保留浏览位置、勾选和搜索词。
- 修「不搜索就不显示目录树」，不输关键词也能看到完整目录；目录模式固定为曲目列表，目录树默认全部展开。

## 2.3.12

- 目录树首次进入即递归展开全部层级，不再只展开两级；切换左栏标签时视图复位到专辑网格。
- 静态资源加版本号破缓存，升级后浏览器不会再用旧的界面文件。

## 2.3.11

- 修扫描后目录树不显示、必须搜索才出现的问题，默认展开音乐根目录。
- 老配置兼容：目录写法异常、曲目缺目录信息也能正常建树；空树时显示诊断计数便于排查。

## 2.3.10

- 左栏新增「目录视图」：按真实文件夹路径逐级浏览，不同文件夹里的同名专辑分开显示，不再被专辑匹配合并。
- 目录视图新增「快速修改标签」，可按文件夹批量改专辑名与专辑艺人（此版为整夹写入，2.3.14 起改为按勾选写入）。

## 2.3.09

- **安全**：试听路径失效后重新定位文件时复查当前用户权限，防止越权播放；删除专辑映射的接口改为只接受 POST。
- **修复**：修「点了修复、提示成功、文件没动」，已是目标状态的曲目计为跳过，预检统一标注「未写入」；「修复所选（仅严重）」会同时补下载缺歌词，本地修复与下载并行、互不覆盖。
- **更准**：补歌词抬头不再用文件名 / 目录名猜元数据；统一扫描与复检的曲目签名，修过的曲目不再反复重置重试次数。

## 2.3.08

飞牛 NAS 实测问题的集中修复，涵盖权限判定、扫描健壮性和大量匹配显示细节。

- **权限判定**：管理员在「应用 → 访问权限」授权的目录不再被误判无权限；共享授权目录按应用进程的实际权限放行，个人授权目录仍严格拦截；管理员试听不再报「无权访问」。
- **扫描更稳**：单个子目录读不了只跳过并记录原因，不再让整库扫描失败；只有音乐根目录本身不可访问才拦住整库替换；隐藏目录一律跳过。
- **匹配显示**：修歌手名被截断、歌名显示成歌手名、右括号丢失、单曲误用整张专辑歌词；文件夹名不再污染搜索词，检索前按真实标签纠正。
- **专辑操作**：新增「取消匹配」；CD1 / CD2 分盘匹配同一专辑后合并为一张卡；「待确认」专辑可直接点「确认匹配」。
- **封面与试听**：「歌词疑似错配」误报从 203 首降到 16 首；试听 404 能按文件名重新定位失效路径并给出原因；大尺寸内嵌封面正常显示。
- **移除两类低价值提醒**：长尾奏被误报的「时间轴异常」、「文件夹名与标签不符」纯提醒。

## 2.3.07

- 修纯数字专辑名（如《25》）被误判为「标签不符」，导致补歌词抬头失败。
- 修自动刮削反复提醒和通知刷屏：内容相同的封面不再重复写入，避免触发扫描自激循环。
- 修同一目录里缺标签的曲目被拆成两张专辑卡。

## 2.3.06

按飞牛开放平台官方规范全面对齐；其中有需要用户照做的升级事项。

- **升级须知**：从 2.3.04 及以前的 root 运行版升级时，若安装失败，先执行一次 `chown -R musiclibdoc:musiclibdoc "$TRIM_PKGVAR"` 再重装，配置与曲库不会丢；升级或重装后请到应用中心把应用**停止再启动一次**，否则开放 API 会因令牌更新返回未授权。
- 常驻服务改为以应用账号 `musiclibdoc` 运行，不再以 root 常驻；恢复「运行设置」里的端口输入框（默认不填，需要时可在应用中心改）。
- 音乐目录可通过「设置 → 应用 → 访问权限」授权后自动带入，不必再到应用内手填。
- 安装包名带上架构后缀（`MusicLibDoc-<版本>-amd64.fpk` / `-arm64.fpk`），避免装错。
- 修列表缩略图接口未做权限校验的问题，普通访客无法再看到无权曲目的封面。

## 2.3.05

- 常驻服务从 root 降权到应用账号 `musiclibdoc`，安装 / 升级脚本仍由系统以 root 调用。
- **升级须知**：曲库目录需在「文件管理 → 目录详情 → 权限 → 新增权限 → 应用 → 乐库医生」授予读 / 写 / 执行，并勾选应用于全部子文件夹和文件。

## 2.3.04

只做「少打扰磁盘」一件事，便于 NAS 休眠；功能与界面无变化。

- 配置读取加内存缓存，不再每次请求都读盘；页面状态轮询从每秒一次改为 5 秒一次，且仅在「关于」面板打开时发送。
- 日志改为攒批落盘（WARN / ERROR 仍立即写），减少机械盘唤醒。

## 2.3.03

汇总 v2.2.56 至 2.3.03 的累积变更（期间连续未发布，部分方案经多轮调整，此处按最终形态归并）。

- **音频格式**：新增 WAV / APE / M4A（含 M4B / MP4）的标签与封面写入；新增 DSD（.dsf / .dff）扫描与标签读取，试听时转码为 mp3；MP3 内嵌封面改为支持 APIC 帧；完整支持 ID3v2.2 / v2.3 / v2.4。
- **内存与性能**：标签读写改为流式处理；扫描设置内存预算，大文件串行处理。
- **备份改事务**：下线长期备份（备份中心、清单、还原、回滚及相关配置），改为写前留副本、写后读回校验、不一致自动还原、结束不留历史副本；旧的 `backups` 目录可自行删除。
- **编辑与命名**：标签编辑改为曲目级，取消专辑级批量写入；自动匹配增加结果预览；支持只替换封面；命名统一为「音轨号 - 歌名 - 歌手」；修正占位歌词换行与 `[offset]` 时间偏移重复折算。
- **安全**：口令改用 PBKDF2-HMAC-SHA256（60 万轮），旧格式登录后自动迁移；首次使用需为内置管理员账号改密；会话 7 天无操作 / 30 天绝对上限；非管理员账号降为只读访客。
- **任务**：修正任务槽位释放与超时回收，支持只重试失败项，修进度条恒为 0%。
- **升级须知**：程序以 root 运行且默认只监听本机，局域网使用需在数据目录建 `bind` 文件开启；首次登录须完成改密。

## 2.2.56 ~ 2.2.40

- 修 MP3 内嵌封面不显示；M4A / M4B / MP4 现在也能写回标签与封面；修部分 M4A 有进度条但没声音（moov 位置与 ALAC 编码识别）。
- 标记纯音乐 / 已处理后重新扫描不再重复提示；纯音乐会把错配的歌词替换为占位歌词。
- 「修复标签」改用平台真实标签，不再硬写文件夹名；修容器目录 / 群星合辑下「标签不符」的误报。
- 大尺寸内嵌封面改为生成缩略图后显示；「重命名歌词」遇同名文件直接复用，不再报错。
- 卸载保留数据后重装，无需重填音乐目录、账号和端口。
- 新增页面自动刷新；自动刮削改为纯事件驱动，移除定时轮询；新增基于 inotify 的文件变化监听。
- 修多处飞牛网关下长耗时接口 504：专辑匹配、候选检索、版本查询、歌词预览、歌手别名查询改为后台任务，接口秒回、进度可查、可取消。
- 升级 `golang.org/x/image` 修 webp 解码漏洞，`golang.org/x/text` 修两个安全漏洞。

## 2.2.39 ~ 2.2.18

以数据安全和并发一致性为主的一批修复：

- 任务跟随改为逐任务独立轮询，一个任务卡住不影响其它按钮；失败时保留手动修改重试入口。
- 曲库保存、扫描合并、批量写入改为带读取基线的合并，任务运行期间用户的手工标记不会被覆盖。
- 扫描写入改为原子占位与按键合并，空扫描不再清空曲库；曲库文件损坏时进入写保护并留档。
- 修读锁重入导致的死锁、槽位释放泄漏、取消不生效、保存失败却报成功。
- 登录安全：口令校验消除用户名枚举时间差、敏感配置不回显、首次设置码原子消费、可配置可信代理。
- 修 Obj 类型别名导致的嵌套 JSON 断言失败（曾使设置保存、曲库加载静默失效）。
- 按职责拆分为 core / store / provider 与装配层；打包忽略临时文件。

## 2.2.17 ~ 2.2.0

- 品牌名改为「乐库医生 / MusicLibDoc」，内部标识保持 `MusicLibDoc`，升级无需迁移数据。
- 新增「液态玻璃」明暗皮肤与外观设置（自动 / 跟随系统 / 固定浅色 / 固定深色），仅保存在浏览器本地。
- 新增自动歌词刮削，以及邮件与企业微信群机器人通知（下载完成、刮削完成、任务失败）。
- 专辑列表自动识别文件夹内图片作为封面。
- 下载歌词改为「整张预览 + 按曲目勾选覆盖」：缺歌词直接补，已有歌词默认保留；区分自动匹配与手动选版本。
- 全自动整理统一为完整流程：扫描 → 专辑匹配 → 纯音乐占位 → 下载补轴 → 本地修复 → 格式统一。
- 左树选中艺术家后按范围统计，顶部类目与范围行分开显示；设置抽屉、通知设置、下载对比弹窗等界面细节持续调整。

## 2.1.11 ~ 2.1.0

- 补 README、安装 / 配置 / 开发文档与 CI、Release 流程；manifest 加入开发者与发布者链接。
- 统一换成绿色音符勾选图标，桌面与网页界面一致；修 QQ 音乐 Cookie 登录态检测；设置页「音乐库目录」改称「乐库目录」。

## 2.0.0

- 后端从 Python 改为 Go 静态二进制，单文件约 8 MB，不依赖 NAS 上的 Python 或第三方库。
- 保留原有检测规则与 `config.json` / `tracks.json` 结构，旧曲库和人工标记可继续使用；安装脚本改为直接执行二进制。