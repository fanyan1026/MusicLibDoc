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
