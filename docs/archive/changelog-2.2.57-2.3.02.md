# CHANGELOG 历史摘要（2.2.57 – 2.3.02）

> 以下为 v2.2.56 之后、2.3.03 之前各本地迭代版本的逐版摘要。这些版本未在 GitHub 发版，已归并进主 CHANGELOG 的 2.3.03 汇总条目，原文保留于此备查。

## 2.3.02

- 备份体系整体下线，改为写入事务。
- 源码审核修复 5 处缺陷：还原失败时保留留底（不再删掉唯一一份原内容）；留底副本继承原文件权限与属主，还原后不再把 0644 变 0600；新建文件写入失败时删掉半成品；`fix` 六个直接写 `.lrc` 的动作统一走 `WriteTextLocked` 路径锁；纯音乐占位歌词的新建也改走 `WriteTextVerified`。
- 扫描时清理崩溃残留的 `.mltx` 留底（仅删除超过 1 小时的，避开正在写入的）。
- 加载配置时丢弃旧的 `auto_backup` / `backup_mode`，避免旧开关随保存写回。


- 备份体系整体下线：删除 `internal/store/backup_layer.go`、manifest、`ListBackups` / `BackupItems` / `RestoreBackupItem`、`backupRoot`，以及 `auto_backup` 配置项与 `GET /api/backups`、`GET /api/backup`、`POST /api/backup/restore`。
- 改为写入事务：新增 `internal/store/txwrite.go`，`TxWrite(path, write, verify)` 在同目录留底（`.<name>.mltx-<hex>`）→ 写入 → 读回校验 → 不一致用留底原子还原 → 通过即删留底。
- `fix.WriteTextWithBackup` 改为 `fix.WriteTextVerified`；所有 `Act*` 去掉 `backupDir` 参数，改名（`.lrc` / 音频）不再留底，因为改名不破坏内容。
- 音频标签写入原本就是「同目录临时文件 → `verifyStagedTags` → rename」，失败时原文件不受影响，冗余备份一并去掉。
- 前端：设置「备份与记录」改为「操作记录」，移除备份中心页、单文件/整批还原与「单曲改写前自动备份」勾选项；`/api/backup*` 从鉴权白名单、POST-only 与审计明细清单中移除。
- 文档：`docs/CONFIGURATION.md` 备份章节整段改写为「不再生成备份 + 写入事务」，README 同步；历史 `var/backups/` 保留但不读不写，可手工清理。

## 2.3.1

- 批量处理不再备份：新增 `store.BackupDirForCount(count, cfg)`，同一任务改写 ≥2 首时返回空目录（不生成备份），单曲操作仍然备份。
- 接入点：批量修复（`StartFix`）、批量下载歌词 job、批量写标签接口（不再 `NewBackupDir`）、全自动管线（整库/整范围跑，一律不备份）。
- 设置页勾选项从「改写前自动备份」改为「单曲改写前自动备份」，说明里写明批量不备份的原因；`docs/CONFIGURATION.md` 同步。

## 2.3.0

- 备份改为统一整份复制，取消 `backup_mode`（auto / copy / hardlink）与 reflink / 硬链接分层。每份备份都是独立文件：改原文件不会影响备份，也不依赖文件系统类型。
- 删除 `GET /api/backup/capability` 与设置页「备份方式」下拉、实测提示行；`internal/store/backup_layer.go` 只保留流式复制 + `O_EXCL` + fsync。
- 删除 `store.BackupFileInPlace` 与 `fix.mustBackupInPlace`：既然不再生成硬链接，"原地覆盖"不再需要专门入口，调用方统一走 `store.BackupFile`。
- 历史备份（2.2.95–2.2.98 产生的 reflink / 硬链接）仍在备份中心可见、可还原，条目标签保留类型提示。
- 新增 `backup_copy_test.go`：覆盖「备份内容与源一致」「改源文件后备份不变」「重复备份保留首份」「空备份目录跳过」。

## 2.2.99

- 审核修复：按预览改名提交从「ids × actions 笛卡尔积」改为按动作分组逐个 job 提交，避免只勾了歌词改名却连音频一起改。
- 审核修复：「改用同名歌词」条目预览不再显示成 `a.lrc → a.lrc`，改为「a.lrc → 改用同名那份」。
- 审核修复：跨盘提示删除「把备份目录挪到音乐盘」这条设置里做不到的建议，改为说明布局固定、只能整份复制。
- 审核修复：备份能力探测先 `MkdirAll` 备份根再读盘型，新装机器不会显示「未识别文件系统」；音乐目录不可访问时文案如实标注。
- 审核修复：`backupLayer` 判断「已备份」改用 `errors.Is(err, fs.ErrExist)` 兜底裸 `syscall.EEXIST`；还原改用 `atomicCopyFile` 流式复制，大文件不再整份读入内存。

本项目从 Python 版迁移到 Go 单文件后端。完整逐版本说明保存在 [`fpk/manifest`](fpk/manifest) 的 `changelog` 字段；这里只保留适合 GitHub Releases 的摘要。

## 2.2.98

- 复制层改为 `io.Copy` 流式复制，不再把整个音频读进内存（DSF / 高码率 FLAC 单文件数百 MB，多文件并发备份会打满内存）。
- 跨盘（音乐目录与备份目录不在同一文件系统）时直接走复制，不再先试两次必然失败的系统调用。
- 备份清单每条补记 `size` 与落盘时间 `at`；备份中心文件列表标注 `reflink` / `硬链接`，硬链接备份会提示「源文件被外部改写时内容会同步改变」。
- 新增可注入的克隆 / 硬链接钩子与降级链单测：克隆不支持 → 硬链接、硬链接 EXDEV → 复制、全部失败必须报错。

## 2.2.97

- 备份能力改成实测并显示：新增 `GET /api/backup/capability`，在音乐目录与备份目录里各建临时文件，实测 FICLONE 与硬链接是否可用，同时报出文件系统类型（btrfs / xfs / ext4 / zfs / exfat 等）与两目录是否同盘。
- 设置页「备份方式」下方直接显示实测结论，例如「当前实测：btrfs · 支持 reflink 零拷贝」或「跨盘，只能整份复制」，不用自己去查 NAS 盘型。
- `docs/CONFIGURATION.md` 增加 Btrfs / XFS(reflink=1) / Ext4 / FAT 的能力差异表，并说明 reflink 与硬链接都要求备份目录与音乐目录同盘。

## 2.2.96

- 备份分层加入「动作感知」：写标签、写内嵌歌词、改写 `.lrc` 这类备份后原路径还会被原地覆盖的动作，不再生成硬链接备份（否则备份与原文件共享 inode，会被后续写入一起改掉），只走 reflink → 复制。
- 改名、移动类动作仍可按 `backup_mode=hardlink` 走 reflink → 硬链接 → 复制，最省空间。
- 新增 `store.BackupFileInPlace` 与 `fix.mustBackupInPlace`，覆盖标签刮削、平台标签写回、内嵌歌词写入、歌词文本写回四处调用。

## 2.2.95

- 备份改为分层：优先 reflink 零拷贝（btrfs / XFS / APFS 等支持 FICLONE 的文件系统），不支持时自动退回复制，备份不再因为大文件占用双份磁盘。
- 新增配置 `backup_mode`（`auto` / `copy` / `hardlink`，默认 `auto`），设置抽屉「下载与修复默认」新增「备份方式」下拉。
- 备份清单 manifest 每条记录新增 `mode` 字段，写明这份备份是 reflink、硬链接还是整份复制；旧清单没有该字段时按复制理解。

## 2.2.94

- 新增「重命名预览」：曲目行与批量菜单里的「预览改名」先只读列出「现文件名 → 新文件名」、撞名和无法执行的原因，勾选确认后才真正改名。
- 预览与执行共用同一套目标名计算，不会再出现预览一个名字、实际写成另一个。
- 新增只读接口 `POST /api/preview/rename`，支持曲目 / 专辑 / 歌手范围，超过 500 条会提示截断。

## 2.2.93

- 新增「歌词缺抬头」低优先级提示：音频有歌手/专辑标签但 LRC 缺 `[ar:]` / `[al:]` 时列出，可一键补抬头。
- 扫描并发数改为设置项 `scan_workers`：默认 4，机械盘可设 2，SSD/缓存盘可 4–8，上限 8。

## 2.2.92

- 修复 WAV/APE 读取轨号标签，音频重命名不再丢失元数据轨号。
- 歌词主文件名比较改为忽略大小写，`Song.lrc` 与 `song.flac` 不再误报「歌词文件名与音频不一致」。
- 歌词改名、改用同名歌词、孤立歌词配对增加音乐目录校验，路径越界直接拒绝。
- 数据目录被清理后保存配置自动补建父目录，避免配置写入失败。

## 2.2.91

- 文件名检查收窄为只比较歌词主文件名与音频主文件名，不同时才提示「歌词文件名与音频不一致」；不再提示音频文件名与标题标签不符。
- 音频重命名改为曲目详情里的手动动作，按音频元数据的「音轨号 - 歌名 - 歌手」命名；支持 FLAC `TRACKNUMBER`、ID3 `TRCK/TRK`、M4A `trkn`，未开启设置时后端拒绝执行。
- 目标歌词已存在时只改用同名歌词，不移动/覆盖旧歌词；当前歌词路径会正确跟随音频改名。

## 2.2.90

- 歌词文件名提示改为只比较 `.lrc` 主文件名与音频主文件名，不同才提示「歌词文件名与音频不一致」；标签名不再参与判定。
- 音频重命名目标改为「音轨号 - 歌名 - 歌手」，文件名没有音轨号时退化为「歌名 - 歌手」；设置项说明同步。
- 补 LRC 抬头改为按音频原始标签逐字段比对：缺的补、错的改、一致的保持不动；标签为空时保留原抬头，不再用文件名/目录兜底值覆盖。
- LRC 抬头不一致检测加入专辑名（`al`），`ti/ar/al` 全部一致时不重写文件。

## 2.2.89

- 专辑卡片不再显示「名不符」汇总标签，避免把歌词/音频文件名提醒误当成专辑名问题；具体文件名提示仍保留在曲目详情里。

## 2.2.88

新增备份中心、独立待确认队列、失败项重试与操作审计。

- **备份中心**：设置「备份与记录」可查看 `backups/` 批次、单文件还原或整批回滚；备份目录写入 `manifest.jsonl` 记录原路径，超长哈希文件名也能恢复；回滚前会先把当前文件备份到新批次。
- **待确认队列**：专辑类目拆出独立「待确认」，`none` 只统计真正未匹配，`review` 单独计数与筛选，低置信度或版本差异大的专辑可以集中复核。
- **失败项重试**：修复、下载与专辑匹配任务保存原始请求，结束后可按 `failed` / `failed_detail` 只重跑失败项，不重复处理成功曲目。
- **操作审计**：所有 POST 写操作追加 `data/audit.jsonl`，备份还原与失败重试记录目标明细；设置内可查看最近 200 条，审计文件超过 4MB 自动轮换一份旧文件。

## 2.2.87

修复上一轮代码审计发现的安装、任务、备份与只读访客问题。

- **安装回调**：`install_callback` 改为 `run-as: root` 逻辑，不再沿用 package 身份写 `port` 文件，重装/升级不再出现“执行脚本出错”。
- **任务槽位**：`waitJob` 超时只标记 `cancelling` 并中断在途请求，槽位保留到原任务 goroutine 真正退出，避免旧扫描/自动任务仍运行时新任务并发写同一批文件。
- **备份**：只按非空目录保留最近 10 份备份，空目录不再挤掉真实备份；超长路径备份名用哈希收口到 255 字节内；备份文件写入后增加 `fsync`。
- **只读访客**：`/api/library` 的专辑、艺人嵌套专辑与 orphan 路径，`/api/config` 的音乐目录，以及 `/api/lrc/edit` 的歌词路径不再下发给普通访客；`/api/album/meta/edit` 限制为仅 POST。
- **死代码**：移除 `rel`、`disc_path` 死字段，删除重复 `toAnySlice` helper 与 `idsInAlbums` 中的未使用 `db`。

## 2.2.86

自动匹配专辑改为静默刷新列表。

- **运行中也更新**：匹配任务每命中一张专辑，就把专辑名、平台来源、年份与曲目数写入任务快照的 `live_items`；前端轮询任务时直接更新对应专辑卡片，不再等整个任务结束才刷新。
- **不打扰**：匹配过程中不再弹「已匹配 X 张」完成提示；滚动位置、勾选状态和正在编辑的输入保持不变。
- **失败保留提示**：只有任务失败时仍显示错误，避免静默吞掉异常。

## 2.2.85

生产 NAS 曲库权限兜底：改为私有 root 运行版。

- **运行身份**：`config/privilege` 改为 `run-as: root`；`cmd/main` 去掉 `setpriv/runuser` 降权，应用直接以 root 读写曲库。
- **解决问题**：qBittorrent 等下载器产出的 `root:root 700` 文件，在 `musiclibdoc` 账号下备份/写标签会 `permission denied`；root 运行后不再需要 `setfacl` 或 `chgrp`，文件所有者保持不变。
- **监听收紧**：默认只监听 `127.0.0.1`，飞牛网关仍走 Unix Socket；需要局域网直连 8899 时，在数据目录写 `bind` 文件为 `0.0.0.0` 后重启。
- **风险提示**：root 运行会让 Web 服务拥有整机文件权限，仅建议内网自用，不要做公网端口映射。

## 2.2.84

逐曲「编辑标签」加入封面修改：

- **当前封面**：打开单首编辑器时显示这首歌当前的封面；优先取这首自己的内嵌封面，没有时回落所属专辑封面。
- **换封面**：选择本地图片后，前端压成最长边 1200px 的 JPEG（控制请求体在 4 MiB 内）；写入时只嵌入这一首，同专辑其他曲目不动。
- **写前备份**：仍备份到 `backups/时间戳/`；只选封面、不改文字也能单独写入。
- **接口**：新增 `GET /api/track/cover`；`/api/album/meta/edit` 的曲目项支持可选的 `cover_data`。
- **验证**：相关 Go 包测试通过，前端 `app.js` 通过 `node --check`。真机安装与 UI 验收待做。

## 2.2.83

标签编辑改为曲目级，并接入刮削结果预览：

- **去掉专辑级批量编辑**：不再在专辑详情放“编辑元数据”。批量改会把整张专辑或整个文件夹一起动，误改成本高。
- **每首歌卡片新增「编辑标签」**：只改这一首的标题、演唱者、专辑名、专辑艺人、轨号；写前备份到 `backups/时间戳/`，不影响同专辑其他曲目。
- **刮削先预览**：单张专辑点“刮削标签与封面”时，先读取平台结果并逐首列出，用户可改标题/演唱者/专辑/专辑艺人/轨号，再点“写入标签”；取消不改文件。批量刮削仍走原任务。
- **专辑归属**：继续优先 `album_artist` 标签；“群星”进群星节点；标签为空时按单曲 `artist` 投票。
- **验证**：相关 Go 包测试通过，前端 `app.js` 通过 `node --check`。真机安装与 UI 验收待做。

## 2.2.82

曲库左树改为“标签优先、目录兜底”：

- **专辑名**：优先读 `album` 标签；标签为空才回退目录，并显示为「未分类专辑（目录名）」。不再把 `/音乐/2` 这类裸目录显示成一张叫「2」的专辑。
- **专辑归属**：继续优先 `album_artist` 标签；“群星 / Various Artists”进入群星节点；标签为空时按单曲 `artist` 投票，全空归「其他」。每首歌的演唱者原值保留，只影响曲目显示。
- **验证**：`scan` 新增专辑名优先级单测；全量 `go test ./...` 通过；前端 `app.js` 通过 `node --check`。真机安装与 UI 验收待做。

## 2.2.81

修复全新 fnOS 安装直接失败并回滚：

- **根因**：`install_init` 在平台创建 `TRIM_PKGVAR` 之前执行 `mkdir -p /vol1/@appdata/MusicLibDoc`；安装脚本按 `package` 身份运行，而 `/vol1/@appdata` 是 `root:root 755`，必然 `Permission denied`。同版本在生产 NAS 因旧数据目录已存在，未暴露。
- **修复**：`install_init` 不再创建目录；`install_callback` 只在数据目录已存在时做 chown/端口初始化，并对缺失变量做空值保护；`cmd/main` 启动时以 root 兜底创建 `@appdata/MusicLibDoc` 与 `backups`，chown 给应用账号并 chmod 700。
- **验证**：已构建 2.2.81 x86/ARM64 包；真机全新安装验证尚未执行（按用户要求暂停测试）。

## 2.2.80

修复 fnOS 更新失败（“无法更新 MusicLibDoc / 执行脚本出错且原因未知”）：

- **根因**：`fpk/cmd/upgrade_init`、`upgrade_callback`、`uninstall_init` 调用 `${TRIM_APPDEST}/../cmd/main`，实际解析到 `/vol1/@appcenter/cmd/main`。升级日志已明确报 `upgrade_callback: line 5: .../cmd/main: No such file or directory`；旧进程没被停掉，回调又无法启动新进程，于是飞牛报“执行脚本出错”。
- **修复**：三个脚本改为按脚本自身目录（`dirname "$0"`）定位同级的 `cmd/main`；`upgrade_callback` 先校验 `main` 可执行并给出明确错误。
- **验证**：`bash -n` 语法检查、全量 Go 测试、交叉构建与双架构 FPK 包结构校验；包内 `cmd/main` 与回调脚本同在 `cmd/` 目录。

## 2.2.79

继续收尾大 M4A 的内存峰值，补上试听 faststart 缓存的整文件读：

- **试听 faststart 流式重排**：`m4aFaststartCache` 不再 `os.ReadFile` 整首音频；只读取 `moov`（上限 64 MiB），前缀、`mdat` 正文与 `moov` 后的数据用 `Seek + io.CopyN` 分段写入临时缓存。
- **顶层 box 扫描复用**：新增 `media.M4ATopLevelBoxes`，只读 box 头，不读内容；`streamM4AFaststart` 用它定位 `moov/mdat`，并复用 `PatchM4AChunkOffsetsInRange` 修正被移动区间内的 `stco/co64` 偏移。
- **回归测试**：新增 `internal/httpapi/playcache_m4a_test.go`，覆盖尾置 `moov` 重排、chunk 偏移修正和本来就是 faststart 时不生成缓存。

## 2.2.78

继续收尾 2.2.74 审计的流式写回与 ID3v2.2 标签升级：

- **M4A 写回流式化**：`UpdateM4ATags` 不再 `os.ReadFile` 整首音频；只扫描顶层 box 头定位 `moov`，只读取 `moov`（上限 64 MiB），按“前缀 + 新 moov + 后缀”分段写入临时文件，`moov` 位于大 `mdat` 之后也能写回。
- **后置 chunk 偏移修复**：`moov` 前面已有 `mdat`、后面还有 `mdat` 时，原绝对偏移大于等于 `moovEnd` 的 `stco/co64` 记录同步加上新 `moov` 的长度差，不再漏掉后置媒体块。
- **M4A 规范化判断流式化**：`needsM4ANormalize` 只打开 staging 文件扫描顶层 box 头并读取 `moov`，不再把整个文件读进内存。
- **ID3v2.2 写回升级**：`RewriteMP3` 遇到 ID3v2.2 标签时，把 `TT2/TP1/TP2/TAL/PIC/ULT/TXX` 等标准帧映射为 ID3v2.3 帧后统一写回，`PIC` 封面转换为 `APIC`；未知或无对应 ID 的 v2.2 帧直接拒绝写回，不静默丢字段。
- **回归测试**：新增 v2.2→v2.3 写回回读、未知 v2.2 帧拒绝且源文件不变；M4A 后置 `moov` 写回测试。

## 2.2.77

继续处理 2.2.74 审计剩余项与内存峰值：

- **配置损坏显式状态**：`config.json` 解析失败后不再静默回退默认配置；记录损坏状态与 `.corrupt-<ts>` 备份路径，`/api/health` 返回 `config_corrupt`，恢复前拒绝首次设置，避免管理员凭据被默认配置覆盖。
- **配置恢复入口**：进程首次成功读取配置时写 `config.json.lastgood` 有效快照；新增 `/api/config/restore-corrupt`，仅飞牛网关管理员或 NAS 本机回环可调用，只接受 `lastgood` / `.corrupt` 两个固定来源，恢复前校验 JSON。
- **前端告警**：登录页在配置损坏时锁定首设，展示恢复源与“从备份恢复配置”按钮；主界面顶栏下方增加常驻损坏告警。
- **扫描内存预算**：按文件大小申请 256 MiB 全局预算，单文件估算为大小的 2 倍并夹在 8 MiB～256 MiB；大 M4A/WAV/APE 会自然串行，不再出现 4 worker × 大文件的内存峰值。
- **M4A 流式读取**：`ReadM4A` 改为只扫描顶层 box 头，仅把 `moov` 盒读入内存（上限 64 MiB），`moov` 位于 `mdat` 之后也直接定位，不再 `os.ReadFile` 整首。

## 2.2.76

补齐 ID3 全版本兼容性：

- **标签级 unsynchronisation**：ID3v2.2/v2.3/v2.4 标签头 0x80 位置位时，解析前反转义 `FF 00`，避免歌词/封面/文本帧整体错位。
- **v2.3/v2.4 帧头标志**：压缩/加密帧直接跳过，不再把密文当文本读；分组标识、v2.4 数据长度指示按规范跳过；v2.4 帧级 unsync 单独还原。
- **ID3v2.4 footer**：只有 `ver >= 4` 才把 footer 计入标签长度，避免 ID3v2.2 的 0x10 位被误判成 footer。
- **ID3v2.2 SLT**：补同步歌词帧解析。
- **ID3v1/ID3v1.1 兜底**：只有 v2 标签的老 MP3 在字段为空时读取末尾 128 字节，标题/歌手/专辑不再为空。
- **MP3 读取流式化**：`ReadMP3` 不再 `os.ReadFile` 整首读入，只读 ID3 标签体（上限 32 MiB）、末尾 128 字节和开头 8 KiB 估时长；大 MP3 扫描内存峰值不再随文件大小线性增长。
- **回归测试**：新增 deunsync、v2.3 压缩帧跳过、v2.4 数据长度+帧级 unsync、ID3v1 兜底用例。

## 2.2.75

修复 2.2.74 代码审计的 4 项中优先级问题与 9 项低优先级问题，均为源码内可验证问题：

- **ID3v2.2 标签**：`ParseID3` 增加 v2.2 分支，按 3 字节 ID + 3 字节长度 + 6 字节帧头解析 `TT2/TP1/TP2/TAL/PIC/ULT/TXX`；新增 `DecodePIC` 处理 v2.2 无 MIME 字符串的封面帧。存量老 MP3/DSF 的标题、歌手、专辑、封面、歌词不再读空。
- **DSF 标签读取**：不再相信文件头 `fileSize`，统一按实际文件大小读取 metadata pointer 处标签；指针缺失/越界/非 ID3 时从文件尾反查以 EOF 结束的 ID3 标签。
- **任务 watchdog**：超时任务只标 `cancelling` 并触发取消，不提前 `finish`/释放槽位；等原 goroutine 真正返回后由 `Exec` defer 释放，避免旧任务写盘时新任务并发写同一批文件。
- **健康检查收口**：`/api/health` 的 `initial_password_file` 只返回给飞牛网关管理员或本机回环；匿名调用方只得到 `setup_required` 等状态。
- **接口方法收紧**：`/api/auto-scrape` 改为 GET 快照 / POST 触发 / 其余 405；`/api/update` 纳入 POST-only，force 检查最低间隔 60 秒，前端两处调用同步改为 POST。
- **访客最小可见**：`/api/tracks`、`/api/track` 对只读访客剥离 `path`、`lrc_path`、`album_dir`、`cover_embedded_path`；`/api/diag/cover` 对访客返回 403。
- **登录/会话加固**：登录失败计数改内存脏标记 + 5 秒定时合并落盘；会话表增加 512 条上限，登录时清理过期项并按 `LastSeen` 淘汰最旧会话。
- **写入可靠性**：`NormalizeCoverForEmbedding` 在 MIME 分支前检查 `CoverEmbedMax`；配置与歌词/标签写临时文件在 rename 前 `Sync()`，rename 后 best-effort 同步父目录。
- **网关 Socket**：`chmod 0600` 失败不再只打 WARN，改为关闭监听并退出，避免以默认权限暴露 Unix Socket。
- **版本一致性**：新增 `tools/check_version.py`，CI/Release 校验 tag、`fpk/manifest`、`internal/core/helpers.go` 三处版本一致。

## 2.2.74

- **DSF 完整标签写入**：`.dsf` 进入 staging 管线，库用 DSF 尾部 ID3 写标题/艺人/专辑/专辑艺人/年份/流派/语言/风格/音轨/碟号/歌词/封面；`fix.ActWriteInline` 也允许 DSF 写内嵌歌词。
- **DFF 标题/歌手写入**：`.dff` 放行 `DIIN/DITI` 与 `DIIN/DIAR`，`ReadDFF` 补回读；专辑、歌词、封面、自定义字段会明确拒绝，不静默丢字段。DFF 外挂 `.lrc` 仍走独立 sidecar。
- **回归测试**：新增最小 DSF/DFF 写入回读测试；`TestInlineCapable` 同步允许 WAV/APE/DSF。
- **ARM64 FPK**：`tools/build_fpk.py` 支持 `--arch amd64|arm64|all`，按架构选择二进制、覆盖 manifest 的 `platform`（x86 / arm），并校验包内 ELF 架构，防止把 x86 二进制误打进 arm64 包；Release 工作流同时产出 `MusicLibDoc-<版本>.fpk` 与 `MusicLibDoc-<版本>-arm64.fpk`。
- **验证**：`go test ./...`、`go test -race ./internal/media ./internal/fix ./internal/store`、`go vet ./...`、`staticcheck ./...`、Linux 交叉构建均通过；gosec `Files 66 / Lines 24,357 / Nosec 59 / Issues 0`。

## 2.2.73

- **新增 WAV 标签读写**：`ReadAudio` 新增 `.wav` 分支，技术参数从 `hanxi/tag` 的 `Metadata.Raw` 取 `sample_rate / channels / bits_per_sample`；写入走 RIFF INFO + 同级 ID3 chunk，标题、艺人、专辑、年份、歌词、封面都进入 staging 管线。
- **新增 APE 标签读写**：`.ape` 读取 APEv2 与 Monkey's Audio 头（采样率、声道、位深、时长），写入走 APEv2；专辑艺人、歌词、封面同样覆盖。
- **扫描放行 WAV/APE**：`scan_inspect.go` 的 `tag_writable` 已包含 `wav/ape`，前端不再把这些文件判为只读；`fix.ActWriteInline` 也允许 WAV/APE 写内嵌歌词。
- **回归测试**：新增最小 WAV/APE 写入后回读测试；`TestWriteAudioTagsRejectsUnknownFormat` 改用 `.wma`，避免把已支持的 WAV 当成未知格式。
- **验证**：`go test ./...`、`go test -race ./internal/media ./internal/store`、`go vet ./...`、`staticcheck ./...`、Linux 交叉构建均通过；gosec `Files 66 / Lines 24,285 / Nosec 59 / Issues 0`。

## 2.2.72

- **修复任务进度条**：`/api/candidates/save`（写入歌词）任务原先没有设置 `total`，前端按 `progress / total` 计算时永远得到 0%，任务已完成仍显示空进度条。现在单曲写入任务显式设置 `total=1` 并在完成时推进到 1。
- **前端完成态兜底**：`jobPct()` 对 `done` 状态一律返回 100%，扫描、下载、核对、刮削等没有明确总数的任务完成后也会显示满格，不再停在 0%。
- **无总数任务运行态**：候选检索、专辑版本查询等暂时没有 `total` 的任务改为流动进度条，并显示「处理中」，不再显示 0%。
- **全自动整理**：`total` 固定为 100，标签刮削阶段不再用曲目序号覆盖百分比，完成时统一推进到 100。
- **普通飞牛用户改为只读访客**：飞牛应用权限设为“设备内所有用户可访问”后，普通用户不再被应用直接 403。现在可打开首页、浏览曲库、搜索、试听、查看歌词和任务状态；扫描、修复、写歌词、清缓存、改设置等写操作仍只允许管理员或 `gateway_admins` 白名单。只读访客拿到的 `/api/config` 也会剥离管理员名单、通知、Cookie 和代理设置。
- **安全审计源码归零**：gosec 从 98 条降至 `Issues: 0`。其中 54 个节点是带规则 ID 和具体理由的 `#nosec` 受控抑制，其余由代码改动消除：任务 ID 改用 `crypto/rand`，会话 Cookie 统一签发，备份/导出权限收紧到 `0600`，封面/试听缓存键改用 SHA-256，整数装箱收口到 `media/safeconv.go`，并逐点复核受控路径和命令调用。详见 `security-audit-2.2.71.md`。
- **版本**：2.2.72；本包已包含进度条修复、安全审计和只读访客改动，可直接覆盖升级。

## 2.2.70

- **安装校验结论**：绝对路径 `gatewaySocket = /var/apps/MusicLibDoc/var/app.sock` 会被飞牛拒绝，日志为 `path must stay inside application target`；`ui/config` 只能写相对 `app.sock`。真实 socket 仍在 `TRIM_PKGVAR`，安装目录 `app.sock` 软链指向它，符合“运行数据不写安装目录”的边界。
- **真机安装验证**：在 fnOS 上用 `appcenter-cli install-fpk` 安装 2.2.69 成功；平台自动创建 `musiclibdoc` 账号，`id` 为 `uid=899(musiclibdoc) gid=901(AppUsers)`，进程以该账号运行，网关 `/app/MusicLibDoc/` 返回 200。
- **去掉多余 `/var/apps` 软链**：对照测试中删除 `/var/apps/MusicLibDoc/app.sock` 后网关仍返回 200，确认飞牛实际使用的是安装目录 `app.sock` 软链；因此不再向 `/var/apps` 写额外软链，避免超出开发文档边界。

## 2.2.69

- **修正常驻目录边界**：飞牛统一网关的真实 Unix Socket 在运行时数据目录 `TRIM_PKGVAR/app.sock`；`ui/config` 仍写相对 `app.sock`（飞牛安装校验只接受这种写法），安装回调和 `cmd/main` 在安装目录建软链 `app.sock -> TRIM_PKGVAR/app.sock`，不把可变 socket 直接写进只读 target。
- **修正运行身份**：`cmd/main` 仍由飞牛以 root 调用，但启动应用时优先用 `setpriv` 切到 `musiclibdoc`（直接 exec，PID 就是应用本身）；只有没有 `setpriv` 时才回退 `runuser` 并解析真实子进程 PID，避免 status/stop 误杀包装进程。
- **保留合法资源声明**：`data-share` 继续声明 `MusicLibDoc-backup`，权限名对齐 `musiclibdoc`，避免空 `config/resource` 被飞牛安装校验判为不合格；应用备份仍写 `TRIM_PKGVAR/backups`，共享目录暂不作为默认备份位置。
- **收紧内部文件权限**：备份、封面、试听缓存目录改为 `0750`，日志、版本标记、端口文件改为 `0600`；音乐库内用户可见的 `.lrc` 仍保持 `0644`。
- **修复 FLAC 去封面写入**：每个 FLAC 块写入都检查错误，限制 24 位块长；磁盘满或写入失败时不再把截断文件当成功产物重命名。
- **gosec 降噪**：125 条降至 98 条，`G301` 目录权限告警清零；剩余 `G304` 为音乐库受控路径，`G115` 为格式字节装箱，逐类保留并在 `security-audit-2.2.71.md` 说明验证方式。

## 2.2.68

- **安全：网关多用户边界**：`allUsers=true` 只决定桌面图标是否可见，不再代表所有飞牛用户都是管理员。现在仅 `X-Trim-Isadmin` 管理员或 `gateway_admins` 白名单可进入应用；普通网关用户访问 API 返回 403，也不会在首次设置时抢注管理员。
- **安全：管理员口令策略统一**：首次设置、设置页改密、`--set-password`、`--reset-auth` 全部要求至少 8 个字符；首设分支不再接受 4 位密码。
- **安全：初始密码不再对本机回环明文返回**：`/api/health` 只向飞牛网关管理员返回 `initial_password`，本机回环只返回密码文件路径，降低同机普通进程读取管理员口令的风险。
- **权限：不再以 root 运行**：`fpk/config/privilege` 改为 `run-as: package`，安装脚本把应用数据目录 chown 给飞牛应用专用账号。音乐目录需要在「系统设置 → 应用 → 乐库医生 → 授权目录」里授权，普通用户无法通过应用读到自己没权限的目录。
- **修复静态检查**：删除 3 个未使用符号，修正企业微信错误信息格式，`staticcheck ./...` 归零。
- **修复整数溢出**：DSF/DFF 块长度、ID3 帧长度、M4A `co64` 偏移加法增加边界检查，避免恶意文件触发越界或负偏移。

## 2.2.67

- **安装/升级向导增加段间留白**：第二条提示前补一个空行，「注：端口只影响浏览器直连…」与「旧版本升级后启动失败？」之间和上面标题与正文的间距一致。

## 2.2.66

- **安装/升级向导提示收敛**：`启动失败` 只保留端口检查三步，并注明端口只影响浏览器直连，桌面图标走飞牛网关不受影响。
- **旧版本升级后启动失败**：提示删除应用数据目录 `@appdata/MusicLibDoc/config.json` 后重新打开，会生成内置 admin 和新初始密码；仅端口冲突时先改端口，不需要删配置。

## 2.2.65

- **应用介绍恢复原格式**：保留「曲库体检 / 歌词修复 / 标签封面 / 批量处理 / 试听增强 / 轻量部署 / 温馨提示」的标签加冒号写法，冒号前统一为 4 个字。
- 介绍中补入 2.2.45 之后的新能力：实时监控、页面自动刷新、M4A 标签与封面写回、DSF/DFF 扫描与试听、首次登录强制改密。

## 2.2.64

- **新增 DSF / DFF（DSD）支持**：扫描会收录 `.dsf` / `.dff`，读取 DSF 头部与 DFF 的 `PROP/FS/CHNL` 规格、ID3 标签与封面，时长按采样数和采样率计算。
- **DSD 试听**：浏览器不能直接播放 1-bit DSD，统一经服务器 ffmpeg 转成 48k/16bit mp3 并缓存到 `data/playcache`；缺少 ffmpeg 时弹窗明确提示，不会把原始 DSD 丢给浏览器。
- **写标签范围**：DSF / DFF 暂不写内嵌标签，仍可配对、导出同名 `.lrc`。

## 2.2.63

- **安装/升级向导只保留两条故障处理提示**：启动失败时手动改端口的步骤；旧版本升级后启动失败时改名/删除 `config.json` 再卸载重装。其他说明性提示已删除。
- **应用简介精简**为五条核心能力，保留曲库体检、歌词修复、标签封面、批量自动化、轻量部署。

## 2.2.62

- **卸载不再提供「删除应用数据」选项**：移除卸载向导，卸载脚本只卸载程序本体，始终保留配置、管理员账号、试听缓存、`backups/` 备份和音乐库。重装后可直接继续使用。

## 2.2.61

- **首次使用改为内置 `admin` + 一次性随机初始密码**。启动时自动创建默认管理员并生成 12 位随机初始密码，写入应用数据目录 `initial-password.txt`（0600），首次登录页直接显示；飞牛网关/本机入口可见密码，局域网直连显示文件路径，避免同网段抢改。
- **初始密码必须修改一次**。未改密前除 `/api/password`、`/api/logout` 外的接口一律 403，首页和主界面启动都会回登录页；改密至少 8 位，成功后 `must_change_password` 清除、`initial-password.txt` 删除，旧密码立即失效。
- **直连会话有效期改为 7 天无操作 / 30 天绝对过期**；飞牛网关 SSO 不签发 Cookie，不受影响。

## 2.2.60

- **修复首次使用直接进主界面并自动弹设置抽屉**。飞牛网关会注入 `X-Trim-Userid`，旧逻辑只判断“已登录”，于是首次打开绕过登录页直接进主界面。
- 现在只要还没设置管理员凭据（`TokenEnabled()==false`），根路径和所有 HTML 页面一律先跳 `login.html`；登录页继续负责设置管理员账号、密码、音乐目录和局域网直连端口，设置完成后才进主界面。
- `app.js` 启动时额外检查 `/api/health` 的 `first_setup`，旧缓存页面也会被送回登录页。

## 2.2.59

- **修复卸载选择“删除应用数据”仍残留数据**。2.2.56 的卸载脚本直接 `rm -rf "$TRIM_PKGVAR"`；当 `TRIM_PKGVAR` 是 `/var/apps/<app>/var` 符号链接时，这样只会删链接本身，真实 `/vol*/@appdata/<app>` 目录仍在。
- 现在先用 `readlink -f` 解析真实路径，再按 fnOS 标准目录兜底清理 `@appdata`、`@apphome`、`@appconf`、`@appmeta`、`@apptemp` 下的本应用目录，并清理 `@appshare/<app>-backup` 备份共享。
- 只删除 `MusicLibDoc` 专属目录，不读取 `config.json` 里的音乐目录，**音乐、歌词和音乐库中的其他文件不会被删除**。

## 2.2.58

- **恢复飞牛「应用设置 → 运行设置」里的端口输入框**。2.2.57 为避免设置页用静态 8899 覆盖应用内端口，把 `listen_port` 字段整个删掉，导致运行设置页空白、无法改端口。
- 端口框默认留空：留空点确认不会写 `port` 文件，保持当前端口不变；只有手动填 1–65535 才写入，重启应用后生效。桌面图标走飞牛统一网关，不受该端口影响。

## 2.2.57

- **鉴权 / 首设**：修复反向代理或飞牛网关下所有写请求被同源校验误判 403。Origin/Referer 与 Host 先统一大小写、默认 80/443 端口和 IPv6 写法再比较，可信代理额外接受 `X-Forwarded-Host`；网关请求直接放行，因为网关已完成用户鉴权。
- 首次设置改为「飞牛网关或本机回环免设置码」，局域网直连仍需读取应用数据目录的 `setup-code.txt`；`/api/health` 新增 `setup_code_required`，登录页按它决定是否显示设置码输入。
- 管理员口令升级为标准 PBKDF2-HMAC-SHA256（600000 次迭代，32 字节输出），旧 `iter-sha256` / `pbkdf2-sha256` / 明文口令仍可登录，并在登录成功后自动升级、删除旧 token。登录失败锁定写入 `login-lock.json`，重启或升级不再清零。
- **歌词保真**：写回保留原换行（CRLF/CR/LF）、行尾空格、空行，以及未知/扩展元数据标签和它们的出现顺序；时间戳保留原始小数位（0–3 位）。`[offset]` 只折算一次后写回生效时间并去掉 offset，避免二次应用；写 `.lrc` 时再按源文件换行风格输出。
- **任务 / 监听**：任务新增 30 分钟无进度看门狗，panic 或卡死只收尾一次、只释放一次槽位，不会把后一个任务的槽位误清掉。自动检查超时会真正 abort 并记录 `scan_error`/`auto_error`。文件监听订阅失败不再静默，每 30 秒重试；目录 `Rename` 进库也会触发；watcher 报错会触发配置目录防抖重扫。
- 「立即检查新增/变更」不再要求先打开自动刮削开关，远程挂载/网盘等无事件目录可随时手动补漏。
- **文件写入**：MP3/FLAC 标签写回改为流式读取 + 流式复制音频正文，不再把整个音频读进内存；Windows 下在 rename 前关闭源文件，修复 `Access is denied`。原子写 chmod 失败不再中断（兼容 exFAT/SMB/NFS），Unix 下尽量保留原文件属主。
- **FPK**：打包时自动把 `app.tgz` 的 MD5 写入 `manifest` 的 `checksum`，不再保留全 0 占位值；配置回调校验端口 1–65535，非法直接失败；安装前脚本不再在 app.tgz 解包前检查尚不存在的二进制，安装后统一校验可执行位并修正非法端口文件。
