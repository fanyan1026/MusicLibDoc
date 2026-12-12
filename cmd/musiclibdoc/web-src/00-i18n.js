/* 前端文案层：中文是源文案，英文按需在 I18N_TEXT.en 里补。
 * 迁移时优先把共享/动态文案写成 tr("中文 {变量}", {变量: ...})，
 * 页面专属长文案可以留在原处，按页面批次逐步迁。
 */
const I18N_LANG_KEY = "ld_lang";
const I18N_LANGS = { "zh-CN": "简体中文", en: "English" };

const I18N_TEXT = {
  "zh-CN": {},
  en: {
    "自动": "Auto",
    "跟随系统": "System",
    "浅色": "Light",
    "深色": "Dark",
    "外观 · {theme}": "Theme · {theme}",
    "·夜": " · Night",
    "·日": " · Day",
    "深色玻璃": "Dark glass",
    "浅色玻璃": "Light glass",
    "当前外观：{theme}（{mode}）": "Theme: {theme} ({mode})",
    "错误详情": "Error details",
    "警告详情": "Warning details",
    "提示详情": "Notice details",
    "错误": "Error",
    "警告": "Warning",
    "提示": "Notice",
    "内容较长，点击查看全文 ›": "Long message — click to view ›",
    "{n} 秒": "{n} s",
    "排队 {n}": "Queued {n}",
    "取消中": "Cancelling",
    "处理中": "Processing",
    "排队中": "Queued",
    "取消": "Cancel",
    "已请求取消": "Cancel requested",
    "扫描中…": "Scanning…",
    "扫描音乐库": "Scan library",
    "任务进行中…": "Task running…",
    "任务完成": "Task completed",
    "任务已取消": "Task cancelled",
    "任务失败": "Task failed",
    "已匹配 {ok} 张，{bad} 张未命中；未命中的保持未匹配，可手动选版本或按单曲补缺":
      "Matched {ok}, {bad} unmatched; unmatched items stay unmatched. Pick a version manually or fill gaps per track.",
    "已取消匹配（已匹配 {ok} 张已保存）：{msg}":
      "Matching cancelled ({ok} matched results saved): {msg}",
    "：{detail}": ": {detail}",
    "任务进度获取失败，任务可能仍在后台运行":
      "Failed to fetch job progress; the job may still be running in the background",
    "取消中…": "Cancelling…",
    "取消任务": "Cancel task",
    "已完成": "Done",
    "失败": "Failed",
    "已取消": "Cancelled",
    "正在取消…": "Cancelling…",
    "进行中": "Running",
    " · 前面还有 {n} 个任务": " · {n} jobs ahead",
    "复用 {n}": "Reused {n}",
    "重检 {n}": "Rechecked {n}",
    "新增 {n}": "Added {n}",
    "移除 {n}": "Removed {n}",
    "纯音乐 {n}": "Instrumental {n}",
    "封面落盘失败 {n}": "Cover write failed {n}",
    "目录读取失败 {n}": "Directory read failed {n}",
    "全量模式": "Full mode",
    "本次比对 {n}": "Compared {n}",
    "相似 {n}": "Similar {n}",
    "偏低 {n}": "Low confidence {n}",
    "疑似错配 {n}": "Possible mismatch {n}",
    "未核对 {n}": "Unchecked {n}",
    "沿用上次 {n}": "Reused previous {n}",
    "共 {n} 条": "{n} total",
    "{n} 线程": "{n} threads",
    "时间轴存疑 {n}": "Timeline doubt {n}",
    "整张对齐 {n}": "Album aligned {n}",
    "仅预检：没有写入任何文件（取消勾选「仅预检不写入」才会真正修改）":
      "Dry run: no files were written (uncheck “Dry run only” to apply changes)",
    "修复": "Fix",
    "存疑": "Doubt",
    "跳过": "Skipped",
    "下载完整清单": "Download full list",
    "读取失败目录（共 {n} 个{suffix}）": "Failed directories ({n}{suffix})",
    "，仅显示前 {n} 个": ", showing first {n}",
    "，点击展开完整清单": ", click to expand the full list",
    "可疑空根（共 {n} 个，旧记录已保留）": "Suspicious empty roots ({n}; old records kept)",
    "动作": "Action",
    "曲目": "Track",
    "结果": "Result",
    "第 {n} 位": "Position {n}",
    "任务": "Task",
    "状态": "Status",
    "阶段": "Stage",
    "进度": "Progress",
    "已用时间": "Elapsed",
    "任务类型": "Job type",
    "排队位置": "Queue position",
    "任务 ID": "Job ID",
    "任务详情": "Job details",
    "当前消息": "Current message",
    "结果汇总": "Result summary",
    " · {n} 项失败": " · {n} failed",
    "只重试失败项": "Retry failed only",
    "暂无结果汇总": "No result summary",
    "任务队列": "Job queue",
    "当前没有其他排队任务": "No other queued jobs",
    "运行日志（{n} 条）": "Logs ({n})",
    "暂无日志": "No logs",
    "原始汇总数据": "Raw summary data",
    "提交中…": "Submitting…",
    "后端没有返回任务 ID": "Backend did not return a job ID",
    "已提交失败项重试": "Failed-item retry submitted",
    "（重试失败项）": " (failed retry)",
    "{title}（重试失败项）": "{title} (failed retry)",
    "{source} · {score} 分": "{source} · {score} pts",
    "重试失败：{msg}": "Retry failed: {msg}",
    "任务完成回调失败": "Job completion callback failed",
    "任务失败回调失败": "Job failure callback failed",
    "曲库已更新，列表已自动刷新": "Library updated; list refreshed",
    "操作记录": "Activity log",
    "最近 200 条写操作与备份回滚": "Last 200 write operations and backup restores",
    "只记录动作、目标、操作者和结果，不保存 Cookie、密码或请求正文。新记录在前。":
      "Only actions, targets, operators and results are recorded; cookies, passwords and request bodies are not stored. Newest first.",
    "时间": "Time",
    "操作者": "Operator",
    "说明": "Details",
    "还没有操作记录。保存设置、扫描、修复、写歌词或还原备份后会出现在这里。":
      "No activity yet. Saving settings, scanning, fixing, writing lyrics or restoring backups will show up here.",
    "关闭": "Close",
    "读取操作记录失败：{error}": "Failed to read activity log: {error}",
    "缓存统计异常": "Cache statistics error",
    "旧版封面 / 专辑缩略图缓存：{files} 个，共 {size}（<code>data/covers/*.jpg</code>，含当前专辑目录封面的派生缩略图，删除后按需重建）":
      "Legacy cover / album thumbnail cache: {files} files, {size} (<code>data/covers/*.jpg</code>; includes derived thumbnails for current album folders, rebuilt on demand)",
    "试听缓存：<b>{files}</b> 个文件，共 <b>{size}</b>（<code>data/playcache</code>）<br>":
      "Playback cache: <b>{files}</b> files, <b>{size}</b> (<code>data/playcache</code>)<br>",
    "封面缓存（新）：<b>{files}</b> 个文件（含缩略图），共 <b>{size}</b>":
      "Cover cache (new): <b>{files}</b> files incl. thumbnails, <b>{size}</b>",
    "（{kind} {limit}，仅回收无引用旧图）": "({kind} {limit}; only unreferenced old images are reclaimed)",
    "软上限": "soft limit",
    "上限": "limit",
    "封面缓存统计失败：{error}（计数可能为 0，可点「清理封面缓存」查看具体错误）":
      "Cover cache statistics failed: {error} (counts may be 0; click Clear cover cache for details)",
    "任务进行中，结束后可清理": "Task running; cleanup available when it finishes",
    "清理封面缓存": "Clear cover cache",
    "扫描/修复/整理等任务正在写盘，此时清理可能误删尚未写入曲库的新封面":
      "Scanning, fixing or organizing is writing to disk; cleanup now may delete new covers not yet written to the library",
    "统计失败，仍可尝试清理；目录不可写时会提示删除失败数":
      "Statistics failed; cleanup can still be attempted. If the directory is not writable, failed deletions will be reported",
    "读取失败：{error}": "Read failed: {error}",
    "清理 <code>data/covers</code> 下所有「曲库无引用」的封面：包括内容寻址缓存（<code>obj/</code>）、旧版 <code>embedded-*.jpg</code> 和专辑目录缩略图（32/64 位十六进制命名，删除后按需重建）。<br>刚写入 2 分钟内的文件会保留（防止误删正在落盘的新封面），正在扫描时会被拒绝；专辑目录里的 <code>cover.jpg</code> 和音乐文件不会被删除。":
      "Remove all covers under <code>data/covers</code> that are not referenced by the library: content-addressed cache (<code>obj/</code>), legacy <code>embedded-*.jpg</code> and album-folder thumbnails (32/64 hex names, rebuilt on demand).<br>Files written in the last 2 minutes are kept to avoid deleting new covers still being written; cleanup is refused while scanning. <code>cover.jpg</code> in album folders and music files are not deleted.",
    "确认清理": "Confirm cleanup",
    "清理中…": "Cleaning…",
    "封面缓存已清理": "Cover cache cleaned",
    "清理失败：{error}": "Cleanup failed: {error}",
    "清理试听缓存": "Clear playback cache",
    "只会删除 <code>data/playcache</code> 里的试听副本，不会碰音乐库和歌词。<br>删除后下次试听会按需重新生成。":
      "Only playback copies in <code>data/playcache</code> are deleted; the library and lyrics are untouched.<br>They will be regenerated on demand next time.",
    "试听缓存已清理": "Playback cache cleaned",
    "尚未运行": "Not run yet",
    "完成": "Done",
    "没有要处理的曲目": "Nothing to process",
    "扫描失败": "Scan failed",
    "扫描占用中": "Scan in progress",
    "已有任务占用": "Another task is running",
    "等待首次运行": "Waiting for first run",
    " · 正在检查": " · Checking",
    "上次：{when}": "Last run: {when}",
    "状态读取失败": "Failed to read status",
    "检查中…": "Checking…",
    "已开始检查新增/变更曲目": "Started checking new/changed tracks",
    "启动失败": "Failed to start",
    "立即检查新增/变更": "Check new/changed now",
    "企业微信通知已启用，请填写 Webhook 地址": "WeCom notifications are enabled; enter a webhook URL",
    "企业微信 Webhook 不是合法 URL": "WeCom webhook is not a valid URL",
    "企业微信 Webhook 必须是 https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…":
      "WeCom webhook must be https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…",
    "邮件通知已启用，请填写 SMTP 服务器地址": "Email notifications are enabled; enter an SMTP server",
    "邮件通知已启用，请填写发件人邮箱": "Email notifications are enabled; enter a sender address",
    "发件人邮箱格式不正确：{email}": "Invalid sender address: {email}",
    "邮件通知已启用，请填写收件人邮箱": "Email notifications are enabled; enter a recipient address",
    "收件人邮箱格式不正确：{email}": "Invalid recipient address: {email}",
    "发送中…": "Sending…",
    "正在用当前表单里的{channel}配置发送…": "Sending with the current form's {channel} settings…",
    "邮件": "email",
    "企业微信": "WeCom",
    "已发送": "Sent",
    "没有返回结果": "No result returned",
    "发送失败": "Send failed",
    "其余 {n} 个失败目录（点击展开）": "{n} more failed directories (click to expand)",
    "共 {total} 个失败目录，页面仅展示前 {shown} 个；": "{total} failed directories total; showing the first {shown}; ",
    "读取体检结果失败：{error}": "Failed to read permission check results: {error}",
    "取消体检": "Cancel check",
    "全库体检": "Check all folders",
    "⏳ 正在全库体检：已检查 {n} 个目录…（本页会自动刷新；点「取消体检」可中止）":
      "⏳ Checking all folders: {n} checked… (this page refreshes automatically; click Cancel check to stop)",
    "未体检。点「全库体检」会遍历所有音乐目录并唤醒磁盘，只在排查权限问题时使用。":
      "Not checked yet. Check all folders walks every music folder and wakes the disk; use it only when troubleshooting permissions.",
    "未配置音乐目录，填好保存后再做体检。": "No music folders configured; save them first, then run the check.",
    "读": "Read",
    "写": "Write",
    "已检查 {n} 个目录（子目录 {sub} 个）": "{n} folders checked ({sub} subfolders)",
    "体检时间 {at}。「可写」= 目录能建/删新文件；已有音频文件本身的写权限另见曲目的「标签可写」状态。":
      "Checked at {at}. Writable means the folder can create/delete new files; the write permission of existing audio files is shown per track as tag-writable.",
    "正在体检中，确定取消这一轮吗？取消后保留上一次的体检结果。":
      "A check is running. Cancel this round? The previous result will be kept.",
    "已请求取消体检": "Cancellation requested",
    "取消失败：{error}": "Cancel failed: {error}",
    "全库体检会遍历所有音乐目录并唤醒磁盘，目录很多时可能持续较久。确定开始？":
      "Checking all folders walks every music folder and wakes the disk; with many folders it can take a while. Start?",
    "已有一轮体检在进行中，无需重复触发": "A check is already running; no need to start another",
    "触发体检失败：{error}": "Failed to start check: {error}",
    "读取设置失败，本次不提供保存：{error}": "Failed to load settings; saving is disabled: {error}",
    "读取设置失败，请关闭后重试": "Failed to load settings; close and try again",
    "已保存授权码，留空保持不变": "Authorization code saved; leave blank to keep it",
    "留空则保持原密码": "Leave blank to keep the current password",
    "已保存 Webhook，留空保持不变；填新值可覆盖": "Webhook saved; leave blank to keep it, or enter a new value to replace it",
    "待整理": "Inbox",
    "待整理目录里的歌曲按标签算出目标路径，预览确认后再入库；参数在设置里。":
      "Tracks in the inbox get a target path from their tags; preview and confirm before ingesting. Settings hold the parameters.",
    "CUE 分割": "CUE split",
    "扫描待整理目录里的整轨 + .cue，切成逐轨 FLAC 后再去自动整理入库。":
      "Scan the inbox for full-album tracks plus .cue, split them into per-track FLAC, then auto-organize and ingest.",
    "最近入库": "Recently added",
    "自动整理刚放进库里、还没确认的曲目：左边选一条，右边改路径或标签，确认无误点标记。":
      "Review tracks just placed in the library but not confirmed: pick one on the left, edit path or tags on the right, then mark it confirmed.",
    "待整理根目录": "Inbox root",
    "正在读取待整理目录…": "Reading inbox folders…",
    "正在扫描 .cue…": "Scanning .cue…",
    "读取失败：检查「整理设置」里的待整理目录与目标库路径。":
      "Read failed: check the inbox and target library paths in organize settings.",
    "扫描失败：检查待整理目录是否可读。": "Scan failed: check that the inbox is readable.",
    "待整理目录里还没有可处理的内容。": "Nothing to process in the inbox yet.",
    "全部": "All",
    "地区类别": "Region category",
    "库里该类的文件夹叫什么": "Folder name in library",
    "哪些国家码算这一类": "Country codes in this category",
    "新类别": "New category",
    "选库里文件夹": "Pick a library folder",
    "如 CN,HK": "e.g. CN,HK",
    "删掉这一类": "Delete this category",
    "删除": "Delete",
    "保存后这张表就是唯一依据：之后版本新增的内置国家码不会自动补回，需要时请手工加一行。":
      "After saving, this table is the only source of truth: built-in country codes added in later versions are not merged back automatically; add a row manually if needed.",
    "正常": "OK",
    "无结果": "No results",
    "被风控降级": "Rate-limited",
    "不可用": "Unavailable",
    "受限": "Restricted",
    "未检测": "Not checked",
    "尚未检测": "Not checked yet",
    "正在请求三个源…": "Probing three sources…",
    "体检完成：网易云 {netease} 条，QQ {qq} 条，QQ 歌词{status}":
      "Check complete: NetEase {netease} results, QQ {qq} results, QQ lyrics {status}",
    "检测失败：{error}": "Check failed: {error}",
    "✓ 已保存（{n} 字符，明文不回显）": "✓ Saved ({n} chars; plaintext not shown)",
    "未保存": "Not saved",
    "留空 = 沿用已保存的 Cookie；粘贴新值可覆盖": "Leave blank to keep the saved cookie; paste a new value to replace it",
    "清除已保存": "Clear saved",
    "再点一次确认清除": "Click again to confirm clearing",
    "网易云": "NetEase",
    "QQ 音乐": "QQ Music",
    "清除失败：{error}": "Clear failed: {error}",
    "{label} Cookie 已清除，但回读配置失败，请刷新页面确认":
      "{label} cookie cleared, but reading the config back failed; refresh the page to confirm",
    "{label} Cookie 已清除，该平台将退回匿名访问":
      "{label} cookie cleared; this platform will fall back to anonymous access",
    "有效": "Valid",
    "失效": "Invalid",
    "未填写": "Not set",
    "正在检测登录态…": "Checking sign-in status…",
    "域名": "Host",
    "通": "OK",
    "握手": "Handshake",
    "正在分层探测各域名（最多约 20 秒）…": "Probing each host by layer (about 20 seconds max)…",
    "诊断失败：{error}": "Diagnosis failed: {error}",
    "查询中…": "Querying…",
    "正在逐个查询网易云歌手搜索，歌手多时需要一会儿…":
      "Querying NetEase artist search one by one; this can take a while with many artists…",
    "联网查询歌手别名": "Look up artist aliases online",
    "；另有 {n} 位歌手未查询，可分批处理": "; {n} more artists not queried; process them in batches",
    "；首个错误：{error}": "; first error: {error}",
    "已填入 {n} 条别名草稿，确认无误后点「保存设置」，再重新扫描音乐库。":
      "Added {n} alias drafts; after checking them, click Save settings, then rescan the library.",
    "没有新的可确定别名。": "No new aliases could be determined.",
    "查询失败：{error}": "Query failed: {error}",
    "重试查询": "Retry query",
    "开始查询": "Start query",
    "正在扫描待整理目录里的 cue…": "Scanning the inbox for cue files…",
    "扫描待整理目录": "Scan inbox",
    "待整理目录里没有 .cue。把「整轨音频 + 同名 cue」放进待整理目录后再扫描。":
      "No .cue files in the inbox. Put a full-album track plus a matching cue there, then scan again.",
    "这个文件夹里没有可处理的 .cue。": "No processable .cue files in this folder.",
    "轨": "tracks",
    "一轨一个文件，不需要分割": "One file per track; no split needed",
    "补标签 + 改名": "Tag + rename",
    "整轨 {audio}": "Full track {audio}",
    "输出目录": "Output folder",
    "分割": "Split",
    "处理中…": "Processing…",
    "正在按 cue 写标签并改名，进度看顶部任务条": "Writing tags and renaming from the cue; watch the task bar at the top",
    "已开始，文件留在原目录，补完去点「预览整理」入库":
      "Started; files stay in the original folder. When done, click Preview organize to ingest.",
    "补标签 + 改名结束：去点「预览整理」按标签入库":
      "Tag + rename finished: click Preview organize to ingest by tags",
    "处理失败": "Processing failed",
    "续切中…": "Resuming split…",
    "分割中…": "Splitting…",
    "正在续切，已存在的同名分轨会跳过": "Resuming; existing same-name tracks will be skipped",
    "正在切分，进度看顶部任务条": "Splitting; watch the task bar at the top",
    "已开始，切完会在待整理目录里出现分轨文件": "Started; split tracks will appear in the inbox when done",
    "切分结束：去点「预览整理」按标签入库": "Split finished: click Preview organize to ingest by tags",
    "续切": "Resume split",
    "切分": "Split",
    "（残缺分轨可先清掉再重切）": " (clear partial tracks and split again)",
    "目录里已有上次切出的分轨，是否续切？已存在的同名文件会跳过，只补没切完的。":
      "The folder already contains tracks from a previous split. Resume? Existing same-name files are skipped; only missing tracks are written.",
    "已取消：目录里已有同名分轨（可用续切跳过它们）":
      "Cancelled: same-name tracks already exist (resume split to skip them)",
    "分割失败": "Split failed",
    "{what}已取消，未完成的文件保持原样": "{what} cancelled; unfinished files are unchanged",
    "{what}失败": "{what} failed",
    "（详见任务日志）": " (see task logs)",
    "正在计算目标路径…": "Calculating target paths…",
    "计算中…": "Calculating…",
    "预览失败": "Preview failed",
    "预览整理": "Preview organize",
    "先点「改标签」补齐缺失项": "Click Tag first to fill in missing fields",
    "需先修正 · 不入库": "Fix first · not ingested",
    "建议覆盖 · 未开放": "Replace suggested · not available",
    "跳过 · 目标音质未知": "Skip · target quality unknown",
    "跳过 · 已有更好版本": "Skip · better version exists",
    "跳过 · 不覆盖": "Skip · do not overwrite",
    "同名已存在": "Same name exists",
    "批内重复": "Duplicate in batch",
    "可入库 · 有小瑕疵": "Ingestible · minor issues",
    "可入库": "Ingestible",
    "待整理目录共 {n} 首音频：可直接入库 {ready}，能入库但有小瑕疵 {warned}，需先修正不入库 {uncertain}，同名冲突 {conflicts}（本次一律跳过）。这是预览，没有改动任何文件。":
      "{n} tracks in the inbox: {ready} ready, {warned} ingestible with minor issues, {uncertain} need fixes, {conflicts} name conflicts (all skipped). This is a preview; no files were changed.",
    "（未识别目录）": "(unknown folder)",
    "当前文件夹：{folder} · {n} 首": "Current folder: {folder} · {n} tracks",
    "待整理目录里没有可整理的音频文件。": "No audio files to organize in the inbox.",
    "这个文件夹里没有可整理的音频。": "No audio to organize in this folder.",
    "源文件": "Source file",
    "目标路径（可改）": "Target path (editable)",
    "判定": "Verdict",
    "操作": "Actions",
    "共 {n} 首 · 可入库 {ok}": "{n} tracks · {ok} ingestible",
    " · 跳过 {n}": " · {n} skipped",
    "整张入库": "Ingest album",
    "批量改标签": "Batch edit tags",
    "已复用库里已有目录「{dir}」": "Reused existing library folder “{dir}”",
    "随行：{list}": "Sidecars: {list}",
    "歌词 {name}": "lyrics {name}",
    "封面 {name}": "cover {name}",
    "先点左侧「改标签」补齐缺失项": "Click Tag on the left to fill in missing fields",
    "需先修正": "Fix first",
    "覆盖入库": "Overwrite and ingest",
    "入库": "Ingest",
    "改标签": "Edit tags",
    "表格只显示前 200 首，本次共 {n} 首。": "The table shows the first 200 tracks; {n} total.",
    "待整理目录里的文件超过预览上限，只算了一部分。":
      "The inbox exceeds the preview limit; only part of it was calculated.",
    "这条预览已经过期，请重新预览后再改": "This preview is stale; preview again before editing",
    "修改标签": "Edit tags",
    "只改这个文件的标签，不动它当前的位置；保存后会自动重新预览，目标路径按新标签重算。框里的值可能是自动推断出来的（文件名、目录名、专辑艺人），确认无误可直接采用。":
      "Only this file's tags are changed; its current location is untouched. Saving triggers a new preview and recalculates target paths from the new tags. Values may be inferred from filename, folder or album artist; use them if correct.",
    "标题": "Title",
    "演唱者": "Artist",
    "专辑艺人": "Album artist",
    "专辑": "Album",
    "年份": "Year",
    "音轨号": "Track number",
    "碟号": "Disc number",
    "如 2004，留空清除": "e.g. 2004; leave blank to clear",
    "如 03，留空清除": "e.g. 03; leave blank to clear",
    "如 1，留空清除": "e.g. 1; leave blank to clear",
    "保存标签": "Save tags",
    "标签已保存，正在按新标签重新预览": "Tags saved; previewing with the new tags",
    "保存标签失败": "Failed to save tags",
    "这组预览已经过期，请重新预览后再改": "This group preview is stale; preview again before editing",
    "批量修改标签": "Batch edit tags",
    "{label} · {n} 首": "{label} · {n} tracks",
    "下面填了值的字段会写入这组全部 {n} 首；留空表示保持每首原样。同一张专辑的艺术家、专辑艺术家、专辑名和图片通常一致，可以在这里一次改好；标题和音轨号仍按每首保留。":
      "Fields with a value are written to all {n} tracks in this group; blank fields keep each track's original value. Artist, album artist, album and cover are usually shared across an album, so edit them here once; titles and track numbers stay per track.",
    "艺术家": "Artist",
    "专辑名": "Album title",
    "如 {year}，留空不改": "e.g. {year}; leave blank to keep",
    "如 {disc}，留空不改": "e.g. {disc}; leave blank to keep",
    "流派": "Genre",
    "留空不改": "Leave blank to keep",
    "专辑图片": "Album cover",
    "新封面预览": "New cover preview",
    "保存后会直接改写这些源文件的标签和封面，然后自动重新预览；目标路径按新标签重算。不选封面就保持每首原封面。":
      "Saving writes tags and cover directly to the source files, then previews again; target paths are recalculated from the new tags. Without a cover, each track keeps its original cover.",
    "保存到整组": "Save to group",
    "请选择图片文件": "Choose an image file",
    "封面原图不能超过 12 MB": "Cover image must be 12 MB or smaller",
    "读取封面图片失败": "Failed to read cover image",
    "所有字段都是空的：至少填一项标签或选一张封面": "All fields are empty: fill at least one tag or choose a cover",
    "没有文件写入成功": "No files were written",
    "批量改标签失败：{why}": "Batch tag edit failed: {why}",
    "已更新 {updated} 首，{failed} 首失败：{why}": "Updated {updated} tracks; {failed} failed: {why}",
    "已更新 {n} 首的标签/封面，正在按新标签重新预览": "Updated tags/covers for {n} tracks; previewing with the new tags",
    "批量保存标签失败": "Failed to save batch tags",
    "入库中…": "Ingesting…",
    "，随行 {n} 个": ", {n} sidecars",
    "已入库": "Ingested",
    "已入库，但{warning}": "Ingested, but {warning}",
    "未入库": "Not ingested",
    "未入库：{why}": "Not ingested: {why}",
    "入库失败：{error}": "Ingest failed: {error}",
    "这张专辑没有可直接入库的曲目：先补标签或处理同名冲突":
      "No tracks in this album can be ingested directly: fix tags or resolve name conflicts first",
    "整张入库「{label}」\n\n可入库 {n} 首{skipPart}。": "Ingest album “{label}”\n\n{n} tracks can be ingested{skipPart}.",
    "，跳过 {skip} 首（缺标签或同名冲突）": ", {skip} skipped (missing tags or name conflicts)",
    "校验通过后会删除源文件（可在「最近入库」撤销）。":
      "Source files are deleted after verification (can be reverted in Recently added).",
    "源文件保留。": "Source files are kept.",
    "\n\n继续？": "\n\nContinue?",
    "入库中 {done}/{total}": "Ingesting {done}/{total}",
    "目标路径为空": "Target path is empty",
    "请求失败": "Request failed",
    "「{label}」入库完成：成功 {done} 首{failPart}{warnPart}{skipPart}":
      "“{label}” ingested: {done} succeeded{failPart}{warnPart}{skipPart}",
    "，失败 {n} 首（{error}）": ", {n} failed ({error})",
    "，{n} 首已入库但有警告：{warning}": ", {n} ingested with warnings: {warning}",
    "，跳过 {n} 首": ", {n} skipped",
    "本次生效：待整理 {inbox} → 音乐库 {root}；模板 {template}。\n\n":
      "Effective now: inbox {inbox} → library {root}; template {template}.\n\n",
    "（未填）": "(empty)",
    "（默认）": "(default)",
    "将把「待整理」目录里的文件复制到音乐库，逐个校验可读后才删除源文件。\n\n每一条落位都会记进「最近入库」，可随时撤销。是否继续？":
      "Files in the inbox will be copied to the library; each source is deleted only after it verifies as readable.\n\nEvery placement is recorded in Recently added and can be reverted. Continue?",
    "将把「待整理」目录里的文件复制到音乐库，源文件保留。是否继续？":
      "Files in the inbox will be copied to the library; source files are kept. Continue?",
    "已开始整理，进度见底部任务条；完成后这里会给出统计。":
      "Organizing started; watch the task bar at the bottom. Statistics will appear here when done.",
    "整理": "Organize",
    "提交失败": "Submit failed",
    "开始整理": "Start organizing",
    "落位 {placed} 首，跳过 {skipped} 首，失败 {failed} 首，待确认 {unknown} 首。明细见「最近入库」。":
      "Placed {placed}, skipped {skipped}, failed {failed}, pending confirmation {unknown}. See Recently added for details.",
    "把这条记录标记为「已忽略」？文件不会移动，只是不再出现在待处理/整理独占里。":
      "Mark this record as ignored? Files are not moved; it just stops appearing in pending/organize-only views.",
    "把这首歌从音乐库搬回原来的位置？新建的空目录会一起清掉。":
      "Move this track from the library back to its original location? Newly created empty folders will also be removed.",
    "忽略失败": "Ignore failed",
    "撤销失败": "Revert failed",
    "未知错误": "Unknown error",
    "加载更早失败：{why}": "Failed to load older items: {why}",
    "读取失败：{why}": "Read failed: {why}",
    "（单曲）": "(Single track)",
    "待扫描": "Pending scan",
    "有问题": "Has issues",
    "有歌词": "Has lyrics",
    "缺歌词": "No lyrics",
    "已确认 · {tag}": "Confirmed · {tag}",
    "读取失败，重新进入本页重试。": "Read failed; reopen this page to retry.",
    "正在读取最近入库…": "Loading recently added…",
    "还没有已确认的记录。点过「标记无误」的曲目会出现在这里，30 天内仍可取消确认或撤销。":
      "No confirmed records yet. Tracks marked as verified appear here and can be unconfirmed or reverted within 30 days.",
    "没有待确认的自动入库曲目。": "No auto-ingested tracks awaiting confirmation.",
    "{n} 首": "{n} tracks",
    "已加载 {loaded} / {total} 条": "Loaded {loaded} / {total}",
    "加载更早": "Load older",
    "加载中…": "Loading…",
    "从左边选一条记录。": "Select a record on the left.",
    "还没有已确认的记录。点过「标记无误」的曲目会出现在这里，仍可取消确认或撤销。":
      "No confirmed records yet. Tracks marked as verified appear here and can still be unconfirmed or reverted.",
    "目前没有待确认的自动入库曲目。自动整理或手动入库把文件放进库后，没确认过的会出现在这里。":
      "No auto-ingested tracks awaiting confirmation. Files placed by auto-organize or manual ingest that have not been confirmed appear here.",
    "随行文件：{files}（改路径时会一起走）": "Sidecar files: {files} (they move along when the path changes)",
    "这张专辑共 {n} 首{state}：": "This album has {n} tracks {state}:",
    "已确认": "confirmed",
    "在队列里": "in the queue",
    "整张取消确认": "Unconfirm album",
    "整张标记无误": "Mark album verified",
    "整张撤销": "Revert album",
    "（未知）": "(unknown)",
    " · 已有歌词": " · has lyrics",
    " · 已确认": " · confirmed",
    "当前路径（整条改，含文件名；必须在音乐库内，不会覆盖已有文件）":
      "Current path (whole path incl. filename; must be inside the library; never overwrites existing files)",
    "保存新路径": "Save new path",
    "取消确认": "Unconfirm",
    "标记无误": "Mark verified",
    "撤销入库": "Revert ingest",
    "忽略": "Ignore",
    "路径不能为空": "Path cannot be empty",
    "路径没有变化": "Path is unchanged",
    "把这首歌从\n{src}\n移动到\n{dst}\n\n歌词会一起移动，库里已有同名文件时不会覆盖。确定？":
      "Move this track from\n{src}\nto\n{dst}\n\nLyrics move with it; an existing file with the same name is not overwritten. OK?",
    "移动中…": "Moving…",
    "未移动：{why}": "Not moved: {why}",
    "未知原因": "Unknown reason",
    "已移动，正在重新扫描曲库更新索引": "Moved; rescanning the library to update the index",
    "移动失败：{error}": "Move failed: {error}",
    "扫描曲库": "Scan library",
    "直接写进这个音频文件的标签；保存后会自动重新扫描曲库。想换位置请用「保存新路径」，改标签不会移动文件。":
      "Writes tags directly into this audio file; a library rescan follows automatically. To change location use “Save new path”; editing tags never moves files.",
    "留空或没改的字段不会写入": "Blank or unchanged fields are not written",
    "，所以不会误清掉文件里原有的年份、音轨号。框里的值来自曲库索引，可能与文件里的旧标签有出入，确认后再保存。":
      ", so existing year and track numbers are not cleared by accident. Values come from the library index and may differ from the file's tags; verify before saving.",
    "没有改动，标签未写入": "Nothing changed; tags were not written",
    "标签已保存，正在重新扫描曲库": "Tags saved; rescanning the library",
    "取消这条确认？它会回到「待确认」列表，记录和文件都不动。":
      "Unconfirm this item? It returns to the pending list; neither the record nor the file changes.",
    "确认这条落位没问题？确认后会从待确认列表移到「已确认」，记录仍保留，随时可撤销或取消确认。":
      "Confirm this placement? It moves from pending to confirmed; the record is kept and can be reverted or unconfirmed at any time.",
    "已取消确认，记录回到待确认列表": "Unconfirmed; the record is back in the pending list",
    "已标记，记录在「已确认」里，可随时撤销": "Marked; the record is in confirmed and can be reverted at any time",
    "取消确认失败": "Unconfirm failed",
    "标记失败": "Mark failed",
    "只读到 {got} 首，应有 {want} 首，请刷新后重试": "Only {got} of {want} tracks were read; refresh and retry",
    "无法读取完整专辑：{why}": "Could not read the full album: {why}",
    "无法读取完整专辑": "Could not read the full album",
    "取消「{album}」这 {n} 首的确认？它们会整张回到待确认列表，文件和记录都不动。":
      "Unconfirm all {n} tracks of “{album}”? They return to the pending list; files and records are untouched.",
    "确认「{album}」这 {n} 首落位都没问题？确认后会从待确认列表移到「已确认」，记录仍保留，随时可撤销或取消确认。":
      "Confirm all {n} placements of “{album}”? They move from pending to confirmed; records are kept and can be reverted or unconfirmed anytime.",
    "整张{action}完成：成功 {done} 首{failPart}": "Album {action} done: {done} succeeded{failPart}",
    "把「{album}」这 {n} 首一起从音乐库搬回原来的位置？新建的空目录会一起清掉。":
      "Move all {n} tracks of “{album}” back to their original locations? Newly created empty folders are removed too.",
    "整张撤销完成：成功 {done} 首{failPart}": "Album revert done: {done} succeeded{failPart}",
    "读取失败": "Read failed",
    "自定义（见下方模板）": "Custom (see template below)",
    "当前模板：{template}": "Current template: {template}",
    "自定义模板：改下方输入框，用 / 分层，支持 {分类} {专辑艺人} {艺人} {年} {专辑} {碟盘} {曲号:02} {歌名}。":
      "Custom template: edit the input below; use / for levels; supports {分类} {专辑艺人} {艺人} {年} {专辑} {碟盘} {曲号:02} {歌名}.",
    "正在统计…": "Analyzing…",
    "曲库里还没有足够路径可参考（至少要有「目录 + 文件」两层）。先扫描一次曲库，或手动选一个预设。":
      "The library has too few paths to infer from (needs at least folder + file levels). Scan the library first or choose a preset manually.",
    "已按曲库 {matched}/{total} 条路径（{pct}%）推断：{template}":
      "Inferred from {matched}/{total} library paths ({pct}%): {template}",
    "参考路径：": "Example paths:",
    "已写入下方模板输入框，核对后再保存设置。要套用它，点「预览整理」看结果。":
      "Written into the template input below; verify before saving. To apply it, click Preview organize.",
    "推断失败": "Inference failed",
    "按现有库推断": "Infer from library",
    "还没有识别结果。点「识别歌手地区」，会挑一批库里没有分类的艺人去查（每个约一秒），结果存在 {path}。":
      "No recognition results yet. Click Recognize artist regions to look up a batch of unclassified artists (about one second each); results are stored in {path}.",
    "库里没有需要人工确认的艺人。内置清单 {builtin} 条只在后台参与匹配，不在这里展示。":
      "No artists need manual confirmation. The {builtin} built-in entries only participate in matching in the background and are not listed here.",
    "点「识别歌手地区」会补查库里还没分类的艺人；查到的结果会出现在这里。":
      "Recognize artist regions looks up unclassified artists in the library; matches appear here.",
    "未映射": "Unmapped",
    "自动判定": "Auto-detect",
    "手工": "manual",
    "归类": "Assign",
    "忘记": "Forget",
    "需要你确认的艺人 {total} 位": "{total} artists need your confirmation",
    "，其中 {n} 位没映射到分类": ", {n} of them have no mapped category",
    "；内置清单 {n} 条已在后台匹配，不在此列": "; {n} built-in entries already matched in the background and are not listed",
    "（下列前 {n} 位）": " (showing the first {n})",
    "艺人": "Artist",
    "国家 / 地区": "Country / region",
    "会落到 / 手工改": "Resolves to / override",
    "这里只列库里识别到、需要人工确认的艺人。改完点「归类」固定到配置里的 regions.manual，下次识别不会覆盖；选「自动判定」再点归类 = 恢复自动。库里已分好目录的艺人不走这张表。":
      "Only artists recognized in the library that need confirmation are listed. After choosing, click Assign to pin them in regions.manual so later recognition does not overwrite; selecting Auto-detect then Assign restores automatic behavior. Artists already organized into folders are not listed.",
    "归类失败": "Assign failed",
    "删除失败": "Delete failed",
    "正在识别…": "Recognizing…",
    "已开始识别。每个艺人约一秒，进度在右下角任务栏看。":
      "Recognition started; about one second per artist. Watch progress in the task bar at the bottom right.",
    "识别歌手地区": "Recognize artist regions",
    "请先在右侧勾选要修改的曲目": "Select the tracks to edit on the right first",
    "…还有 {n} 首": "…{n} more tracks",
    "快速修改标签": "Quick tag edit",
    "文件夹：{path}": "Folder: {path}",
    "已勾选 {n} 首（只改这些，不改整个文件夹），其中 {writable} 首格式支持写标签{readonlyPart}。统一写入专辑名、专辑艺人、演唱者标签，并可选统一修改专辑封面；不改每首歌的标题与音轨号。":
      "{n} tracks selected (only these, not the whole folder); {writable} are in writable formats{readonlyPart}. Album title, album artist and artist tags are written uniformly, and the album cover can optionally be changed for all; per-track titles and track numbers are untouched.",
    "，{n} 首会被跳过": ", {n} will be skipped",
    "查看将修改的曲目（{n} 首）": "Show tracks to be changed ({n})",
    "专辑名（album）": "Album title (album)",
    "专辑艺人（album artist）": "Album artist",
    "留空则不改动这一项": "Leave blank to keep this field",
    "演唱者（artist，逐首写入）": "Artist (written per track)",
    "留空则不改动这一项；填写后统一写入所有勾选曲目":
      "Leave blank to keep this field; when filled, written to all selected tracks",
    "目录里的曲目若没有专辑艺人标签，下次扫描会按演唱者重新投票专辑归属；同时填写「专辑艺人」可锁定分组。":
      "Tracks without an album artist tag will have album grouping re-voted from artist on the next scan; fill Album artist to lock the grouping.",
    "专辑封面（可选）": "Album cover (optional)",
    "未选择": "None selected",
    "选择图片…": "Choose image…",
    "清除": "Clear",
    "留空则不动封面；选定后写入所有勾选曲目（jpg / png / webp，≤12MB）":
      "Leave empty to keep the cover; once chosen it is written to all selected tracks (jpg / png / webp, ≤12MB)",
    "文本留空且未选封面则不写入。写入采用 staging + 校验，失败不破坏原文件；完成后会记录人工锁定，避免自动刮削再覆盖。":
      "Nothing is written if all text is blank and no cover is chosen. Writes use staging + verification and never damage the original on failure; a manual lock is recorded so auto-scraping does not overwrite it.",
    "确认写入 {n} 首": "Write {n} tracks",
    "只支持 jpg / png / webp 图片": "Only jpg / png / webp images are supported",
    "图片太大（{mb}MB），上限 12MB": "Image too large ({mb}MB); limit is 12MB",
    "读取图片失败": "Failed to read image",
    "专辑名、专辑艺人、演唱者、封面至少填/选一个":
      "Fill or choose at least one of album title, album artist, artist or cover",
    "写入中…": "Writing…",
    "预检：将写入 {n} 首（未写入）{failedPart}": "Dry run: would write {n} tracks (nothing written){failedPart}",
    "，{n} 首会被跳过/失败": ", {n} will be skipped/fail",
    "已写入 {n} 首{failedPart}": "Wrote {n} tracks{failedPart}",
    "，{n} 首失败": ", {n} failed",
    "部分曲目写入失败": "Some tracks failed to write",
    "知道了": "Got it",
    "写入失败：{error}": "Write failed: {error}",
    "还没有曲目数据，点右上角「扫描音乐库」": "No track data yet; click Scan library at the top right",
    "缺{n}": "{n} missing",
    "单曲": "Singles",
    "没有匹配的歌手 / 专辑": "No matching artists / albums",
    "音乐库": "Music library",
    "还没有目录数据": "No folder data yet",
    "曲库 {total} 首，其中有路径信息 {withDir} 首": "{total} tracks in the library, {withDir} with path info",
    "曲库 {n} 首": "{n} tracks in the library",
    "没有匹配的目录": "No matching folders",
    "已清空 {n} 首之前的勾选": "Cleared the previous selection of {n} tracks",
    "读取曲目失败": "Failed to load tracks",
    "重试": "Retry",
    "正在加载曲目数据…": "Loading track data…",
    "首屏只加载专辑清单，曲目明细按需加载":
      "The first screen loads albums only; track details load on demand",
    "缺少歌词": "Missing lyrics",
    "严重问题": "Serious issues",
    "警告提醒": "Warnings",
    "上次扫描": "Last scan",
    "全部曲目": "All tracks",
    "提醒": "Notes",
    "选择 {name}": "Select {name}",
    "未归入专辑": "Not in an album",
    "已处理": "Done",
    " · 纯音乐": " · instrumental",
    "待确认": "Pending confirmation",
    "口径：没有 .lrc 且未标记纯音乐的曲目（纯音乐写占位歌词后不再算缺歌词）。勾选或全选后，用上方「下载歌词」按专辑进入匹配/预览。":
      "Definition: tracks without an .lrc and not marked instrumental (instrumentals with placeholder lyrics are no longer missing lyrics). Select some or all, then use Download lyrics above to match/preview by album.",
    "严重问题：编码乱码、无时间轴。勾选或全选后，用上方「修复所选（仅严重）」只处理这两类问题。":
      "Serious issues: garbled encoding or missing timestamps. Select some or all, then use Fix selected (serious only) above to handle just these two.",
    "警告提醒：双语未整理、歌词没有抬头，以及不影响播放的低级别问题。上方只修警告类；「跳过并锁定」只改状态，不改歌词。":
      "Warnings: unorganized bilingual lyrics, missing lyric headers, and low-level issues that do not affect playback. The action above fixes warnings only; Skip and lock changes status only, not lyrics.",
    "正常：当前没有检测到问题。每行主按钮是「试听核对」，其他操作收在「更多」里。":
      "Normal: no issues detected. Each row's main button is Audition & verify; other actions are under More.",
    "勾选曲目后可批量修复、核对或标记；点曲目名跳到专辑，每行主按钮是当前最该做的下一步。":
      "Select tracks to batch fix, verify or flag; clicking a track name opens its album. Each row's main button is the next best step.",
    "当前范围": "Current scope",
    "{n} 首{label}": "{n} tracks{label}",
    "清除范围": "Clear scope",
    "返回专辑": "Back to albums",
    "当前库里没有「{label}」的曲目": "No “{label}” tracks in the library",
    "首": "tracks",
    "目录浏览模式": "Folder browsing mode",
    "从左侧目录树点一个文件夹，这里就会列出该文件夹（含子目录）的所有曲目。":
      "Click a folder in the folder tree on the left to list all its tracks (including subfolders).",
    "此模式按文件真实路径取歌，不受专辑匹配分组影响。":
      "This mode uses real file paths and is not affected by album grouping.",
    "{show} / {total} 首": "{show} / {total} tracks",
    "返回目录树": "Back to folder tree",
    "按文件夹真实路径取曲目（含子目录），不受专辑匹配分组影响。勾选曲目后可用右上角「快速修改标签」只改所选曲目。":
      "Tracks are taken by real folder path (including subfolders), unaffected by album grouping. After selecting tracks, use Quick tag edit at the top right to change only the selected ones.",
    "没有匹配的歌名 / 演唱者": "No matching titles / artists",
    "这个目录下没有曲目": "No tracks in this folder",
    "{n} 张专辑": "{n} albums",
    "{n} 首曲目": "{n} tracks",
    "已选 {items}": "Selected {items}",
    "匹配 {n} 张专辑": "Match {n} albums",
    "整专辑匹配歌词": "Match whole albums",
    "标记已处理": "Mark done",
    "标记纯音乐": "Mark instrumental",
    "标记不是双语": "Mark not bilingual",
    "取消标记": "Clear mark",
    "标记": "Mark",
    "先勾选曲目": "Select tracks first",
    "{action}完成": "{action} done",
    "{action}失败：{error}": "{action} failed: {error}",
    "先勾选专辑": "Select albums first",
    "选中的专辑没有曲目": "The selected albums have no tracks",
    "搜索歌曲 / 演唱者": "Search titles / artists",
    "在当前视图搜索专辑 / 歌手": "Search albums / artists in the current view",
    "全部专辑": "All albums",
    "未匹配": "Unmatched",
    "已匹配": "Matched",
    "目录模式 · 从左侧选文件夹，可整夹修改标签":
      "Folder mode · choose a folder on the left to tag the whole folder",
    "张": "albums",
    "只统计 {name} 的专辑与曲目；点上面一行可回到全库":
      "Counts only albums and tracks of {name}; click the row above to return to the full library",
    "范围 · {name}": "Scope · {name}",
    "{n} 张": "{n} albums",
    "列表加载失败：{error}": "Failed to load list: {error}",
    "打开专辑详情": "Open album details",
    "查看专辑": "View album",
    "只建立平台专辑映射，不下载歌词": "Only map the platform album; no lyrics are downloaded",
    "匹配专辑": "Match album",
    "先选平台专辑（元数据），再进入歌词预览；确认后才写盘":
      "Choose the platform album (metadata) first, then preview lyrics; nothing is written until you confirm",
    "下载歌词": "Download lyrics",
    "写专辑/演唱者标签并嵌入封面；不改歌词":
      "Writes album/artist tags and embeds the cover; lyrics are untouched",
    "刮削标签": "Scrape tags",
    "按整张专辑生成补缺与差异预览，确认后才写盘":
      "Builds a fill/diff preview for the whole album; nothing is written until you confirm",
    "核对": "Verify",
    "只读核对，不改歌词": "Read-only verification; lyrics are untouched",
    "补歌词（{n} 首：缺歌词/无时间轴）": "Fill lyrics ({n} tracks: missing lyrics / no timestamps)",
    "已有下载任务在进行；这批缺歌词/无时间轴曲目请用「下载歌词」按钮补":
      "Another download job is running; use Download lyrics for these missing-lyrics/no-timestamp tracks",
    "自动补歌词失败：{error}": "Auto lyric fill failed: {error}",
    "所选曲目没有可修复的问题": "The selected tracks have no fixable issues",
    "所选曲目没有可修复的警告问题": "The selected tracks have no fixable warnings",
    "核对歌词": "Verify lyrics",
    "歌词完整，只读核对": "Lyrics complete; read-only check",
    "匹配这张": "Match this album",
    "先选平台专辑（元数据），再进入歌词预览": "Choose the platform album (metadata), then preview lyrics",
    "只建立平台身份": "Only establish platform identity",
    "预览补缺 {n} 首": "Preview filling {n} tracks",
    "缺 {n} 首": "{n} missing",
    "修复 {n} 首": "Fix {n} tracks",
    "本地问题 {n} 处": "{n} local issues",
    "{n} 处本地问题": "{n} local issues",
    "预览对比": "Preview diff",
    "平台曲目数与本地不同": "Platform track count differs from local",
    "按整张专辑预览，已有且差异不大的歌词保留":
      "Preview the whole album; existing lyrics with small differences are kept",
    "未命名专辑": "Untitled album",
    "下载所选专辑歌词": "Download lyrics for selected albums",
    "重新整理所选专辑": "Re-organize selected albums",
    "整理所选专辑": "Organize selected albums",
    "逐张进入歌词预览；未匹配先选平台专辑，确认后才写盘":
      "Opens lyrics preview album by album; unmatched albums pick a platform album first, and nothing is written until confirmed",
    "先看计划，再逐张处理；这里不会一次写盘":
      "Review the plan, then process album by album; nothing is written all at once here",
    "共 {n} 张。点每张专辑的按钮进入对应的预览或修复；写盘仍然要再确认。":
      "{n} albums. Use each album's button to open its preview or fix; writes still require confirmation.",
    "只读访客：可以浏览、搜索、试听和查看歌词；整理/修复/写入操作仅管理员可用":
      "Read-only guest: browse, search, audition and view lyrics; organizing/fixing/writing is admin only",
    "快速修改标签{state}": "Quick tag edit{state}",
    "（选中 {n} 首）": " ({n} selected)",
    "（先勾选曲目）": " (select tracks first)",
    "只对右侧勾选的曲目写专辑名 / 专辑艺人 / 演唱者标签，可选统一替换专辑封面；不走专辑匹配分组":
      "Writes album title / album artist / artist tags only to tracks checked on the right, optionally replacing the album cover; does not use album grouping",
    "全选（{n} 首）": "Select all ({n} tracks)",
    "取消全选": "Deselect all",
    "严重": "Serious",
    "（{n} 首）": " ({n} tracks)",
    "修复所选（仅严重）": "Fix selected (serious only)",
    "本地可修的严重问题（编码乱码等）就地修；缺歌词/无时间轴自动联网补歌词（自动匹配专辑，不弹确认）":
      "Fixes serious local issues (garbled encoding etc.) in place; missing lyrics/no timestamps are fetched online with automatic album matching and no confirmation prompt",
    "修复所选（仅警告）": "Fix selected (warnings only)",
    "只修复警告类问题（双语未整理、抬头缺失、标签不符等），不碰严重类":
      "Fixes warnings only (unorganized bilingual lyrics, missing headers, tag mismatch etc.), never serious issues",
    "跳过并锁定": "Skip and lock",
    "歌词保持不变，之后不再反复处理这些曲目":
      "Lyrics stay unchanged and these tracks will not be reprocessed",
    "核对所选": "Verify selected",
    "只读核对：把本地歌词和平台歌词比一遍，不改文件":
      "Read-only check: compares local and platform lyrics without changing files",
    "用平台专辑元数据写专辑/演唱者，并嵌入封面；不改歌词":
      "Writes album/artist from platform metadata and embeds the cover; lyrics are untouched",
    "全选{tab}{n}": "Select all {tab}{n}",
    "当前类目没有可用动作": "No actions available for this category",
    "匹配所选": "Match selected",
    "只建立平台专辑映射，不下载歌词；失败保持未匹配":
      "Only maps platform albums, no lyric download; failures stay unmatched",
    "直接启动后台任务：先匹配平台专辑（元数据），再按整张专辑补歌词/补时间轴":
      "Starts a background job: map platform albums (metadata) first, then fill lyrics/timestamps per album",
    "全选未匹配": "Select all unmatched",
    "（{n} 张）": " ({n} albums)",
    "直接启动后台任务：按整张专辑补缺/补时间轴；已有且差异不大的歌词保留":
      "Starts a background job: fill gaps/timestamps per album; existing lyrics with small differences are kept",
    "全选已匹配": "Select all matched",
    "直接启动后台任务：未匹配先匹配平台专辑（元数据），已匹配按整张专辑补缺/补时间轴":
      "Starts a background job: unmatched albums are matched first (metadata), matched albums fill gaps/timestamps",
    "整理所选": "Organize selected",
    "直接启动完整自动整理，不再逐张弹计划窗":
      "Starts full auto-organize without per-album plan dialogs",
    "全选专辑": "Select all albums",
    "用平台专辑元数据写专辑/演唱者标签并嵌入封面；不改歌词":
      "Writes album/artist tags from platform metadata and embeds the cover; lyrics are untouched",
    "缺歌词 {n}": "Missing lyrics {n}",
    "乱码 {n}": "Garbled {n}",
    "无轴 {n}": "No timestamps {n}",
    "轴异常 {n}": "Timeline issues {n}",
    "标签 {n}": "Tags {n}",
    "已核对 {done}/{total}": "Verified {done}/{total}",
    " · 疑似 {n}": " · {n} suspect",
    "歌词完好": "Lyrics intact",
    "文件夹名：{name}": "Folder name: {name}",
    "手动选定的版本": "Manually chosen version",
    "已选版本": "Version chosen",
    "平台曲目数与本地不同（缺或多）": "Platform track count differs from local (missing or extra)",
    "版本差异 {local}/{platform}": "Version diff {local}/{platform}",
    "平台自动匹配": "Auto-matched from platform",
    "有候选但还不放心：点「确认匹配」采用建议版本，或点「手动选版本」换一个":
      "Candidates found but unsure: click Confirm match to use the suggestion, or Choose version to pick another",
    "有候选但不放心，点「手动选版本」确认":
      "Candidates found but unsure; click Choose version to confirm",
    "：{name}": ": {name}",
    "采用建议版本「{name}」，只建立映射，不下载歌词":
      "Use suggested version “{name}”; only maps, no lyric download",
    "确认匹配": "Confirm match",
    "已有平台映射": "Platform mapping exists",
    "平台没有找到这张专辑，展示文件夹名":
      "Platform did not find this album; showing the folder name",
    "专辑内艺人各不相同，统一归到「群星」":
      "Artists differ within the album; grouped as Various Artists",
    "这首没有同名 .lrc，没有可写入的歌词：先下载或导入一份 .lrc": "No same-name .lrc to write: download or import a .lrc first",
    "这个音频格式暂不支持写入内嵌歌词（支持 FLAC / MP3），可以改用「导出 lrc」反向同步":
      "This audio format does not support embedded lyrics (FLAC / MP3 only); use Export lrc instead",
    "写入音频内嵌歌词": "Write embedded lyrics",
    "音频<b>已有内嵌歌词</b>，本次会替换它。": "Audio <b>already has embedded lyrics</b>; this run will replace them.",
    "音频<b>目前没有内嵌歌词</b>，本次会新写入一份。": "Audio <b>has no embedded lyrics</b>; this run will write a new copy.",
    "写入内容 = 当前同名 .lrc（{name}）：所有键名里带 LYRIC 的字段（LYRICS、LYRIC、UNSYNCEDLYRICS、SYNCEDLYRICS、自定义 LYRICS-* 等）全部清掉，最后只保留一份 LYRICS。作词人 LYRICIST 属于人员信息，会保留。":
      "Content = the current same-name .lrc ({name}). All fields whose key contains LYRIC (LYRICS, LYRIC, UNSYNCEDLYRICS, SYNCEDLYRICS, custom LYRICS-* …) are cleared, leaving a single LYRICS. LYRICIST is personnel info and is kept.",
    "写入前会先在原目录留底，写完读回校验，校验不过自动还原；写入中途中断不会写坏原文件，通过后留底即删。":
      "A backup is left in the original folder; after writing it is read back and verified, and restored automatically if verification fails. An interrupted write will not corrupt the original, and the backup is removed once verification passes.",
    "注意：当前勾选了「仅预检不写入」，本次只会预检，不会真的写入。":
      "Note: “Dry run only” is checked, so this run only previews and writes nothing.",
    "确认写入": "Confirm write",
    "已提交：写入音频内嵌歌词": "Submitted: write embedded lyrics",
    "提交失败：{error}": "Submit failed: {error}",
    "内嵌歌词导出为 .lrc": "Export embedded lyrics as .lrc",
    "将把音频里内嵌的歌词导出成与音频同名的 .lrc。": "Exports the audio's embedded lyrics to a same-name .lrc.",
    "同名 .lrc「{name}」已存在，继续会覆盖它": "Same-name .lrc “{name}” already exists and will be overwritten",
    "（覆盖前自动备份原文件）。": " (the original is backed up first).",
    "当前没有同名 .lrc，会新建一份。": "No same-name .lrc exists; a new one will be created.",
    "注意：当前勾选了「仅预检不写入」，本次只会预检。":
      "Note: “Dry run only” is checked, so this run only previews.",
    "确认覆盖并导出": "Confirm overwrite & export",
    "确认导出": "Confirm export",
    "内嵌歌词导出": "Embedded lyric export",
    "已提交：内嵌歌词导出": "Submitted: embedded lyric export",
    "已更新标记": "Mark updated",
    "标记失败：{error}": "Failed to update mark: {error}",
    "{desc}：{error}": "{desc}: {error}",
    "{desc}：任务未创建": "{desc}: job was not created",
    "{desc}：任务失败": "{desc}: job failed",
    "自动匹配专辑": "Auto-match albums",
    "单曲匹配歌词": "Per-track lyric matching",
    "单曲匹配提交失败：{error}": "Failed to submit per-track matching: {error}",
    "请先选择专辑": "Select an album first",
    "请先勾选专辑": "Select albums first",
    "批量修复": "Batch fix",
    "有 {n} 张专辑的曲目读取失败（{shown}），本次未提交修复；请稍后重试或刷新曲库":
      "Track lists failed to load for {n} albums ({shown}); no fix was submitted. Retry later or refresh the library.",
    "选中的专辑没有可本地修复的问题": "The selected albums have no locally fixable issues",
    "已匹配{platform} · {name}；要换版本请用「手动匹配专辑」":
      "Matched {platform} · {name}; use “Match album manually” to change versions",
    "没有可确认的建议版本": "No suggested version to confirm",
    "建议版本缺少平台信息，请点「手动选版本」重新选一次":
      "The suggested version is missing platform info; choose a version manually",
    "确认失败：{error}": "Confirm failed: {error}",
    "已确认匹配「{name}」": "Match confirmed: “{name}”",
    "已确认匹配，但刷新列表失败，请刷新页面查看":
      "Match confirmed, but the list failed to refresh; reload the page",
    "自动处理（{n} 张专辑）": "Auto-process ({n} albums)",
    "自动处理 {n} 张专辑": "Auto-process {n} albums",
    "专辑不存在": "Album does not exist",
    "读取刮削结果失败：{error}": "Failed to read scrape result: {error}",
    "刮削标签与封面（{n} 张专辑）": "Scrape tags and cover ({n} albums)",
    "刮削标签与封面（{n} 首）": "Scrape tags and cover ({n} tracks)",
    "名字不对、或者平台上换了名字？直接改下面两个框，手动再查一次（留空 = 用本地标签里的名字）。":
      "Wrong name, or the platform renamed it? Edit the two boxes and search again (blank = use the local tag names).",
    "专辑名，如 光辉岁月-二十周年精选": "Album title, e.g. 光辉岁月-二十周年精选",
    "歌手": "Artist",
    "歌手，如 BEYOND": "Artist, e.g. BEYOND",
    "查询平台": "Platforms",
    "两个平台都查": "Search both platforms",
    "只查 QQ音乐": "QQ Music only",
    "只查 网易云": "NetEase Cloud Music only",
    "手动查询": "Search manually",
    "先填一个专辑名或歌手名": "Enter an album or artist name first",
    "确定取消「{name}」的平台匹配吗？<br>只清除平台映射，恢复为未匹配状态；<b>不会</b>改动音频标签、歌词或已写入的封面，之后可重新选版本。":
      "Remove the platform match for “{name}”?<br>Only the platform mapping is cleared and the album returns to unmatched; audio tags, lyrics and written covers are <b>not</b> touched. You can pick a version again later.",
    "取消匹配失败：{error}": "Failed to unmatch: {error}",
    "已取消匹配": "Match removed",
    "已取消匹配，但刷新列表失败，请刷新页面查看":
      "Match removed, but the list failed to refresh; reload the page",
    "本地 {n} 首 · 文件夹「{dir}」 · {mode}": "{n} local tracks · folder “{dir}” · {mode}",
    "选定后只建立平台映射": "only maps the platform album once selected",
    "手动匹配专辑": "Match album manually",
    "选择平台专辑并下载歌词": "Choose platform album and download lyrics",
    "正在查平台上的各个版本并比对曲目…": "Checking platform versions and comparing tracks…",
    "查询专辑版本": "Query album versions",
    "版本查询失败：{error}": "Version query failed: {error}",
    "正在记录平台专辑匹配…": "Recording the platform album match…",
    "已设为「{name}」{year}{songs}": "Set to “{name}”{year}{songs}",
    "（{year}）": " ({year})",
    " · 平台曲目 {n}": " · {n} platform tracks",
    "设置失败：{error}": "Set failed: {error}",
    "没找到名字对得上的专辑，上面可以手动改名字再查一次；也可以不走专辑匹配，直接按这张专辑的曲目逐首查询并下载歌词。":
      "No album with a matching name was found. Edit the name above and search again, or skip album matching and search/download lyrics track by track.",
    "按单曲逐首匹配歌词": "Match lyrics track by track",
    "本地命中 {hits}/{local} 首 · 平台共 {total} 首": "{hits}/{local} local tracks matched · {total} platform tracks",
    "平台未提供曲目列表（仅按名字与曲目数估算，平台 {total} 首）":
      "The platform provided no track list (estimated from name and track count; {total} platform tracks)",
    "本地多出（平台这张没有）：{names}": "Extra locally (missing from this platform album): {names}",
    "平台多出（本地缺）：{names}": "Extra on the platform (missing locally): {names}",
    "推荐": "Recommended",
    "按曲目表识别": "Identified by track list",
    "当前": "Current",
    "匹配 {score} · 曲目 {n}": "Match {score} · {n} tracks",
    "仍用这张": "Keep this one",
    "用这张匹配": "Match with this one",
    "选这张并预览": "Choose and preview",
    "该歌手的其它专辑（点「指定」直接拿来匹配本专辑）":
      "Other albums by this artist (click “Use” to match this album)",
    " · {n} 首": " · {n} tracks",
    "指定": "Use",
    "同一张专辑的白金版/豪华版/再版曲目数不同，按上面「本地命中」挑最贴合的即可。":
      "Platinum/deluxe/reissue editions of the same album differ in track count; pick the closest one by “local matches” above.",
    "选定后只记住平台专辑和曲目表，不下载歌词；需要歌词再点「预览补缺 / 整张预览」。":
      "Only the platform album and track list are saved; lyrics are not downloaded. Use “Preview missing / Album preview” when you need them.",
    "选定后进入下载预览，确认后才写盘。": "After selecting, the download preview opens; nothing is written until confirmed.",
    "QQ音乐": "QQ Music",
    "平台": "Platform",
    "专辑不在当前曲库": "Album is not in the current library",
    "已匹配{platform} · {name}{songs}": "Matched {platform} · {name}{songs}",
    " · 平台 {n} 首": " · {n} platform tracks",
    "重试预览": "Retry preview",
    "改选专辑版本": "Choose another album version",
    "重新下载整张专辑歌词": "Re-download album lyrics",
    "下载整张专辑歌词": "Download album lyrics",
    "正在比对本地歌词和平台候选…": "Comparing local lyrics with platform candidates…",
    "检索平台歌词，逐首生成差异，不会写盘…":
      "Searching platform lyrics and building per-track diffs; nothing is written…",
    "生成整张专辑预览": "Build album preview",
    "没有内容": "No content",
    "补时间轴": "Add timing",
    "差异大": "Big difference",
    "差异小": "Small difference",
    "锁定": "Locked",
    "无候选": "No candidate",
    "无槽位": "No slot",
    "未知": "Unknown",
    "下载 {name}": "Download {name}",
    "本地暂无 .lrc": "No local .lrc",
    "本地 {n} 行{cover}{untimed}": "{n} local lines{cover}{untimed}",
    " · 覆盖 {pct}": " · {pct} covered",
    " · 无时间轴": " · no timing",
    "{source} · {score} 分 · {lines} 行 · 覆盖 {pct}":
      "{source} · score {score} · {lines} lines · {pct} covered",
    "平台没有可用候选": "No usable platform candidate",
    "相似度 {sim} · 行数差 {delta} · 时间轴覆盖 {before} → {after}":
      "Similarity {sim} · line diff {delta} · timing coverage {before} → {after}",
    " · 正文基本一致，候选可补时间轴": " · text is nearly identical; the candidate can add timing",
    "本地歌词": "Local lyrics",
    "本地没有 .lrc，将直接下载平台歌词": "No local .lrc; platform lyrics will be downloaded directly",
    "平台候选": "Platform candidate",
    "没有可用候选": "No usable candidate",
    "全选": "Select all",
    "已选 0 / {n}": "0 / {n} selected",
    "专辑没有曲目": "The album has no tracks",
    "没有需要展开对比的曲目": "No tracks need a detailed comparison",
    "执行下载": "Download",
    "执行下载 · {n} 首": "Download · {n} tracks",
    "共 {total} 首 · 可下载 {pickable} 首 · 已选 {sel} 首":
      "{total} tracks · {pickable} downloadable · {sel} selected",
    "已选 {sel} / {total}": "{sel} / {total} selected",
    "先勾选要下载的曲目": "Select the tracks to download first",
    "下载歌词（{n} 首）": "Download lyrics ({n} tracks)",
    "下载歌词（{n} 张专辑）": "Download lyrics ({n} albums)",
    "先勾选或全选缺歌词的曲目": "Select or select-all tracks that are missing lyrics",
    "这些曲目没有所属专辑信息": "These tracks have no album info",
    "读取这张专辑的曲目失败：{error}，请刷新后重试":
      "Failed to load this album's tracks: {error}. Refresh and retry.",
    "这张专辑没有可本地修复的问题": "This album has no locally fixable issues",
    "修复本专辑": "Fix this album",
    "该曲目没有可本地修复的问题": "This track has no locally fixable issues",
    "请先在设置里开启「允许重命名音频文件」":
      "Enable “Allow renaming audio files” in Settings first",
    "重命名音频": "Rename audio",
    "平台 {platform} · 缺歌词 {missing} · 差异大待确认 {coverable} · 差异不大跳过 {similar} · 锁定 {locked} · 无候选 {noCand}":
      "Platform {platform} · missing {missing} · big diff to confirm {coverable} · small diff skipped {similar} · locked {locked} · no candidate {noCand}",
    "重新下载整张：左侧列出整张专辑曲目并默认勾选可下载项；perfect / manual 仍锁定，不会被覆盖。":
      "Re-download all: the left panel lists album tracks with downloadable ones checked; perfect / manual stay locked and are not overwritten.",
    "左侧是整张专辑曲目，勾选决定这次写入哪几首；右侧只展开缺歌词和差异大的对比。perfect / manual 已锁定。":
      "The left panel lists album tracks and the checkboxes decide what is written; the right panel expands only missing lyrics and big differences. perfect / manual are locked.",
    "群星": "Various Artists",
    "共 {total} {unit}": "{total} {unit}",
    "上一页": "Previous",
    "下一页": "Next",
    "第 {page}/{pages} 页 · 共 {total} {unit}": "Page {page}/{pages} · {total} {unit}",
    "没有匹配的专辑": "No matching albums",
    "该艺术家没有符合条件的专辑": "This artist has no matching albums",
    "没有符合条件的专辑，先扫描或换个筛选": "No albums match; scan first or change the filter",
    " · {n} 碟": " · {n} discs",
    "收起设置": "Hide settings",
    "更多设置": "More settings",
    "重命名歌词": "Rename lyrics",
    "改用同名歌词": "Use same-name lyrics",
    "补齐抬头": "Fill header",
    "修复标签": "Fix tags",
    "整理双语": "Merge bilingual",
    "修复编码": "Fix encoding",
    "修复时间轴": "Repair timeline",
    "配对歌词": "Pair lyrics",
    "转简体": "To simplified Chinese",
    "转繁体": "To traditional Chinese",
    "整理重复行": "Merge duplicate lines",
    "修复此问题": "Fix this issue",
    "智能匹配": "Smart match",
    "这首歌没有歌词，先检索候选": "This track has no lyrics; search candidates first",
    "当前歌词疑似错配，重新检索候选": "Current lyrics look mismatched; search candidates again",
    "只按这首歌当前的问题做本地修复": "Fix only this track's current issues locally",
    "查看本地歌词与平台差异": "Compare local lyrics with the platform version",
    "试听核对": "Audition & verify",
    "边听边核对歌词时间轴": "Listen and verify lyric timing",
    "预览": "Preview",
    "查看当前 .lrc 内容": "View current .lrc content",
    "多源检索并评估歌词": "Search multiple sources and evaluate lyrics",
    "按当前问题做本地修复": "Fix current issues locally",
    "写入内嵌": "Write inline",
    "把同名 .lrc 写入音频内嵌歌词，会先备份并确认": "Writes the same-name .lrc into embedded lyrics; backs up and confirms first",
    "导出 lrc": "Export lrc",
    "把音频内嵌歌词导出成同名 .lrc": "Exports embedded lyrics to a same-name .lrc",
    "编辑": "Edit",
    "编辑当前 .lrc 并保存": "Edit and save the current .lrc",
    "取消纯音乐": "Unmark instrumental",
    "标纯音乐": "Mark instrumental",
    "取消纯音乐标记": "Clear the instrumental mark",
    "纯音乐：写占位歌词；若已有错配歌词会先备份再替换为占位，不再按缺歌词处理":
      "Instrumental: writes placeholder lyrics; mismatched existing lyrics are backed up and replaced, and the track is no longer treated as missing lyrics",
    "取消已处理": "Unmark done",
    "标已处理": "Mark done",
    "歌词文件不变就不再处理这首歌": "Keeps the lyric file and stops reprocessing this track",
    "取消非双语": "Unmark not-bilingual",
    "不是双语": "Not bilingual",
    "这首的中英同行不是译文，标记后不再报双语未整理":
      "The Chinese/English lines here are not a translation; after marking, it is no longer reported as unmerged bilingual",
    "打开这首歌所属的专辑": "Open the album containing this track",
    "按音频元数据的「音轨号 - 歌名 - 歌手」重命名；文件名已一致时跳过":
      "Renames as “track number - title - artist” from audio metadata; skipped when already matching",
    "编辑标签": "Edit tags",
    "只改这一首的标题/演唱者/专辑/专辑艺人/轨号；写入前备份，不动其他曲目":
      "Changes only this track's title/artist/album/album artist/track number; backs up before writing and leaves other tracks alone",
    "艺人 {name}": "Artist {name}",
    "与平台一致": "Matches platform",
    "本地更优": "Local better",
    "平台更优": "Platform better",
    "正文不符": "Text mismatch",
    "时间轴达标": "Timing OK",
    "时间轴偏短": "Timing too short",
    "已比对：{verdict}": "Compared: {verdict}",
    "纯音乐": "Instrumental",
    "人工标记：这首不按双语处理": "Manual mark: not treated as bilingual",
    "非双语": "Not bilingual",
    " 错配": " mismatch",
    " 疑似": " suspected",
    "已核对{state} {pct}%": "Verified{state} {pct}%",
    "提醒 · ": "Note · ",
    "无问题": "No issues",
    "CD{disc} · {track}　": "CD{disc} · {track} ",
    "下载歌词（补缺 {n} 首）": "Download lyrics (fill {n} tracks)",
    "按整张专辑生成补缺与差异预览；已有且差异不大的歌词默认保留，确认后才写盘":
      "Builds a fill/diff preview for the whole album; existing lyrics with small differences are kept by default, and nothing is written until confirmed",
    "手动选版本": "Choose version manually",
    "从平台候选挑一个版本，只建立映射；要下载再点「下载歌词」":
      "Picks one platform candidate and only maps it; use Download lyrics to download",
    "刮削标签与封面": "Scrape tags and cover",
    "先读取平台结果，逐首确认/修改后再写入；不改歌词":
      "Reads platform results first, then writes after per-track confirmation/editing; lyrics are untouched",
    "整张改标签": "Edit album tags",
    "把这张专辑的所有曲目一起改专辑名、专辑艺人、演唱者与封面；标题和轨号不动":
      "Changes album title, album artist, artist and cover for all tracks; titles and track numbers are untouched",
    "修复本专辑（{n} 首）": "Fix this album ({n} tracks)",
    "只做本地确定性修复": "Only deterministic local fixes",
    "强制重新下载": "Force re-download",
    "覆盖整张专辑的非锁定歌词；先在预览里确认":
      "Overwrites non-locked lyrics for the whole album; confirm in the preview first",
    "取消匹配": "Unmatch",
    "清除平台匹配，恢复为未匹配；不动音频标签和歌词":
      "Clears the platform match and returns to unmatched; audio tags and lyrics are untouched",
    " · {n} 碟（已合并不拆分）": " · {n} discs (merged, not split)",
    "{n} 首缺歌词 · {issues} 处问题": "{n} missing lyrics · {issues} issues",
    "提醒：本地 {local} 首，平台专辑 {platform} 首；多出的 {extra} 首没有平台槽位，不会按歌名换源。":
      "Note: {local} local tracks vs {platform} platform tracks; the extra {extra} have no platform slot and will not be re-sourced by title.",
    "专辑名来源：{source}": "Album title source: {source}",
    "｜文件夹名：{name}": " | Folder name: {name}",
    "← 返回专辑": "← Back to albums",
    "正在读取曲目…": "Loading tracks…",
    "这张专辑没有目录路径，无法整张改标签":
      "This album has no folder path; album-wide tag editing is unavailable",
    "确定": "OK",
  },
};

let i18nLang = null;

function normalizeLang(lang) {
  return I18N_LANGS[lang] ? lang : "zh-CN";
}

function currentLang() {
  if (i18nLang && I18N_LANGS[i18nLang]) return i18nLang;
  try {
    i18nLang = normalizeLang(localStorage.getItem(I18N_LANG_KEY) || "zh-CN");
  } catch (e) {
    i18nLang = "zh-CN";
  }
  return i18nLang;
}

function formatText(text, vars) {
  if (!vars) return text;
  return String(text).replace(/\{(\w+)\}/g, (m, k) => vars[k] == null ? m : String(vars[k]));
}

/* 以中文源文案为 key；没有对应 translation 时原样返回中文，便于渐进迁移。 */
function tr(text, vars) {
  const source = String(text == null ? "" : text);
  const lang = currentLang();
  const dict = I18N_TEXT[lang] || {};
  return formatText(dict[source] || source, vars);
}

/* 静态 HTML 的中文文本节点/标题占位文案。只翻译字典里存在的整段文本，
 * 不碰脚本、样式和 data 值，避免把歌手名/专辑名当成 UI 文案。
 */
function applyI18nDOM(root) {
  if (!root || !document.createTreeWalker) return;
  const lang = currentLang();
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode(node) {
      const parent = node.parentElement;
      if (!parent || /^(SCRIPT|STYLE|TEXTAREA)$/.test(parent.tagName)) return NodeFilter.FILTER_REJECT;
      return /[\u4e00-\u9fff]/.test(node.nodeValue || "") ? NodeFilter.FILTER_ACCEPT : NodeFilter.FILTER_REJECT;
    },
  });
  const nodes = [];
  while (walker.nextNode()) nodes.push(walker.currentNode);
  nodes.forEach(node => {
    const raw = node.nodeValue || "";
    if (!node.__i18nSrc) node.__i18nSrc = raw.trim();
    const src = node.__i18nSrc;
    if (!src) return;
    const left = raw.match(/^\s*/)[0];
    const right = raw.match(/\s*$/)[0];
    const out = lang === "zh-CN" ? src : tr(src);
    if (out !== raw.trim()) node.nodeValue = left + out + right;
  });

  const attrs = ["title", "placeholder", "aria-label"];
  const els = root.querySelectorAll ? Array.from(root.querySelectorAll("*")) : [];
  els.forEach(el => {
    attrs.forEach(attr => {
      const raw = el.getAttribute(attr);
      if (!raw || !/[\u4e00-\u9fff]/.test(raw)) return;
      const key = "__i18n_" + attr.replace(/-/g, "_");
      if (!el[key]) el[key] = raw;
      const out = lang === "zh-CN" ? el[key] : tr(el[key]);
      if (out !== raw) el.setAttribute(attr, out);
    });
  });
}

function setLang(lang) {
  const next = normalizeLang(lang);
  try { localStorage.setItem(I18N_LANG_KEY, next); } catch (e) {}
  i18nLang = next;
  applyI18nDOM(document);
  document.dispatchEvent(new CustomEvent("ld:lang", { detail: { lang: next } }));
}
