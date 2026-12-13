(function (MLD) {
const { $ } = MLD.dom;
const { esc, api, toast, API_BASE } = MLD.core;
const { tr, trApiItem, trServer, trAutoScrapeSummary } = MLD.i18n;
const { fmtBytes } = MLD.settings;

// 抽屉是否真的打开：cacheSectionVisible 只看 panel 是否 active，
// 请求在关闭抽屉之后才返回时仍会判定「可见」，必须再看这个状态。
function cacheSectionVisible() {
  // 注意：openDrawer 里是先 setDrawerTab（触发本函数）再 setDrawerOpen(true)，
  // 所以这里不能判断 #drawer 是否 hidden，否则首次打开永远判定为不可见。
  // 抽屉关闭时由 setDrawerOpen(false) 主动清掉定时器。
  const panel = document.querySelector('#drawerPanels .drawer-panel[data-dpanel="library"]');
  return !panel || panel.classList.contains("active");
}

// 任务占用时按钮会被禁用；停在这里时每 5 秒重查一次，任务结束后自动恢复，
// 不需要用户反复重开设置页。
async function loadCacheInfo() {
  const box = $("#cacheInfo");
  const btn = $("#btnCacheClear");
  const cbtn = $("#btnCoverGc");
  if (!box) return;
  if (MLD.shared.cacheBusyTimer) { clearTimeout(MLD.shared.cacheBusyTimer); MLD.shared.cacheBusyTimer = null; }
  try {
    const d = await api("/api/cache");
    const files = Number(d.files) || 0;
    const cfiles = Number(d.cover_files) || 0;
    const lfiles = Number(d.cover_legacy_files) || 0;
    const limit = Number(d.cover_limit_bytes) || 0;
    const isSoft = !!d.cover_limit_is_soft;
    const fileErrs = Number(d.cover_file_errors) || 0;
    // 目录不可读，或只是个别缓存文件读失败，都要提示（后端已区分文案）。
    const statsErr = (d.cover_readable === false || fileErrs > 0) ? String(d.cover_stats_error || tr("缓存统计异常")) : "";
    let legacy = "";
    if (lfiles > 0) {
      legacy = `<br><span class="muted">${tr("旧版封面 / 专辑缩略图缓存：{files} 个，共 {size}（<code>data/covers/*.jpg</code>，含当前专辑目录封面的派生缩略图，删除后按需重建）", { files: lfiles, size: fmtBytes(d.cover_legacy_bytes) })}</span>`;
    }
    box.innerHTML = tr("试听缓存：<b>{files}</b> 个文件，共 <b>{size}</b>（<code>data/playcache</code>）<br>", { files, size: fmtBytes(d.bytes) })
      + tr("封面缓存（新）：<b>{files}</b> 个文件（含缩略图），共 <b>{size}</b>", { files: cfiles, size: fmtBytes(d.cover_bytes) })
      + (limit > 0 ? tr("（{kind} {limit}，仅回收无引用旧图）", { kind: isSoft ? tr("软上限") : tr("上限"), limit: fmtBytes(limit) }) : "")
      + legacy
      + (statsErr ? `<br><span class="bad">${tr("封面缓存统计失败：{error}（计数可能为 0，可点「清理封面缓存」查看具体错误）", { error: esc(statsErr) })}</span>` : "");
    if (btn) btn.disabled = files === 0;
    if (cbtn) {
      // 目录读不了时计数为 0 不代表空缓存：保留按钮，让用户能触发并看到失败提示。
      const empty = !statsErr && cfiles === 0 && lfiles === 0;
      // job_busy 与后端 /api/cover/gc 的 ScanJobBusy 是同一个标志，
      // 任务类型增减时前端不需要跟着改。
      const busy = !!d.job_busy;
      cbtn.disabled = empty || busy;
      cbtn.textContent = busy ? tr("任务进行中，结束后可清理") : tr("清理封面缓存");
      cbtn.title = busy ? tr("扫描/修复/整理等任务正在写盘，此时清理可能误删尚未写入曲库的新封面") : (statsErr ? tr("统计失败，仍可尝试清理；目录不可写时会提示删除失败数") : "");
      // 只在设置页当前可见时轮询，关闭抽屉/切走标签后自然停止。
      if (busy && MLD.shared.drawerOpen && cacheSectionVisible()) MLD.shared.cacheBusyTimer = setTimeout(pollCoverBusy, 5000);
    }
  } catch (e) {
    box.innerHTML = `<span class="bad">${tr("读取失败：{error}", { error: esc(e.message) })}</span>`;
    if (btn) btn.disabled = true;
    if (cbtn) cbtn.disabled = true;
  }
}

// 长轮询：只问互斥状态，不重新统计封面目录。任务一结束接口立即返回，
// 再刷新一次缓存信息恢复按钮（恢复延迟 ≈ 200ms，而不是固定 5 秒）。
async function pollCoverBusy() {
  MLD.shared.cacheBusyTimer = null;
  let st;
  try { st = await api("/api/cover/gc/status?wait=1"); }
  catch (e) {
    // 单次请求失败不能让按钮永远卡在「任务进行中」：保留错误提示，稍后重试。
    if (MLD.shared.drawerOpen && cacheSectionVisible()) MLD.shared.cacheBusyTimer = setTimeout(pollCoverBusy, 5000);
    return;
  }
  if (!st || !st.job_busy) { await loadCacheInfo(); return; }
  if (MLD.shared.drawerOpen && cacheSectionVisible()) MLD.shared.cacheBusyTimer = setTimeout(pollCoverBusy, 500);
}

function clearCoverCache() {
  MLD.ui.confirmDo(tr("清理封面缓存"),
    tr("清理 <code>data/covers</code> 下所有「曲库无引用」的封面：包括内容寻址缓存（<code>obj/</code>）、旧版 <code>embedded-*.jpg</code> 和专辑目录缩略图（32/64 位十六进制命名，删除后按需重建）。<br>刚写入 2 分钟内的文件会保留（防止误删正在落盘的新封面），正在扫描时会被拒绝；专辑目录里的 <code>cover.jpg</code> 和音乐文件不会被删除。"),
    tr("确认清理"), async () => {
      const btn = $("#btnCoverGc");
      if (btn) { btn.disabled = true; btn.textContent = tr("清理中…"); }
      try {
        const d = await api("/api/cover/gc", { method: "POST" });
        // 删除失败或文件无法检查（权限/IO）时都用警告色，别让用户以为全部成功。
        const trouble = Number(d.failed || 0) + Number(d.stat_failed || 0);
        const msg = d.message_code
          ? trApiItem({ error_code: d.message_code, error_params: d.message_params, error: d.message })
          : (trServer(d.message) || tr("封面缓存已清理"));
        toast(msg, trouble > 0 ? "warn" : "ok");
      } catch (e) {
        toast(tr("清理失败：{error}", { error: e.message }), "err");
      } finally {
        if (btn) btn.textContent = tr("清理封面缓存");
        await loadCacheInfo();
      }
    });
}

function clearPlayCache() {
  MLD.ui.confirmDo(tr("清理试听缓存"),
    tr("只会删除 <code>data/playcache</code> 里的试听副本，不会碰音乐库和歌词。<br>删除后下次试听会按需重新生成。"),
    tr("确认清理"), async () => {
      const btn = $("#btnCacheClear");
      if (btn) { btn.disabled = true; btn.textContent = tr("清理中…"); }
      try {
        const d = await api("/api/cache/clear", { method: "POST" });
        toast(d.message_code
          ? trApiItem({ error_code: d.message_code, error_params: d.message_params, error: d.message })
          : (trServer(d.message) || tr("试听缓存已清理")), "ok");
      } catch (e) {
        toast(tr("清理失败：{error}", { error: e.message }), "err");
      } finally {
        if (btn) btn.textContent = tr("清理试听缓存");
        await loadCacheInfo();
      }
    });
}

async function loadAutoScrapeState() {
  const box = $("#autoScrapeState");
  if (!box) return null;
  try {
    const s = await api("/api/auto-scrape");
    const when = s.last_run ? new Date(s.last_run * 1000).toLocaleString() : tr("尚未运行");
    const st = { done: tr("完成"), none: tr("没有要处理的曲目"), error: tr("失败"), scan_error: tr("扫描失败"), scan_busy: tr("扫描占用中"), auto_busy: tr("已有任务占用") }[s.last_status] || s.last_status || tr("等待首次运行");
    const summary = trAutoScrapeSummary(s.last_summary_parts, s.last_summary);
    box.innerHTML = `<b>${esc(st)}</b>${s.busy ? tr(" · 正在检查") : ""}<br><span class="muted">${tr("上次：{when}", { when: esc(when) })}${summary ? " · " + esc(summary) : ""}</span>`;
    return s;
  } catch (e) {
    box.innerHTML = `<span class="muted">${tr("状态读取失败")}</span>`;
    return null;
  }
}

/* 「正在检查」不能只靠一次 1.2 秒后的刷新：长任务结束后状态会一直卡在检查中。 */
async function pollAutoScrapeUntilIdle(maxMs) {
  const deadline = Date.now() + (maxMs || 180000);
  await new Promise(r => setTimeout(r, 1200));
  let s = await loadAutoScrapeState();
  while (s && s.busy && Date.now() < deadline) {
    await new Promise(r => setTimeout(r, 2000));
    s = await loadAutoScrapeState();
  }
}

async function triggerAutoScrape() {
  const btn = $("#btnAutoRun");
  if (btn) { btn.disabled = true; btn.textContent = tr("检查中…"); }
  try {
    await api("/api/auto-scrape", { method: "POST", body: "{}" });
    toast(tr("已开始检查新增/变更曲目"));
    pollAutoScrapeUntilIdle();
  } catch (e) {
    toast(e.message || tr("启动失败"), "err");
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("立即检查新增/变更"); }
  }
}

function notifyFormBody() {
  return {
    email_enabled: $("#cfgNotifyEmail").checked,
    email_host: $("#cfgMailHost").value.trim(),
    email_port: Number($("#cfgMailPort").value) || 465,
    email_tls: $("#cfgMailTls").value !== "0",
    email_user: $("#cfgMailUser").value.trim(),
    // 授权码 / Webhook 是只写字段：GET 不回显，留空表示保留已保存的值。
    email_pass: $("#cfgMailPass").value,
    email_from: $("#cfgMailFrom").value.trim(),
    email_to: $("#cfgMailTo").value.trim(),
    wecom_enabled: $("#cfgNotifyWecom").checked,
    wecom_webhook: $("#cfgWecomHook").value.trim(),
    on_download: $("#cfgNotifyDownload").checked,
    on_auto: $("#cfgNotifyAuto").checked,
    on_error: $("#cfgNotifyError").checked,
    on_ingest: $("#cfgNotifyIngest").checked,
  };
}

// 企业微信 Webhook 是否已保存过。GET 不回显地址（只回 wecom_webhook_set），
// 打开设置时输入框始终为空，校验时用它区分「留空沿用」和「真的没填」。
let wecomHookSaved = false;
function setWecomHookSaved(v) { wecomHookSaved = !!v; }

/* 通知配置的前端预校验：后端只在真正发送时 WARN，保存阶段会把
    “启用了但没填地址”的配置写进去，用户以为已经生效。这里在提交前挡住。 */
function validateNotifyConfig(n) {
  if (!n) return "";
  if (n.wecom_enabled) {
    if (!n.wecom_webhook) {
      // Webhook 只写不读：打开设置时输入框为空，留空提交表示沿用已保存的值。
      if (!wecomHookSaved) return tr("企业微信通知已启用，请填写 Webhook 地址");
    } else {
      let u;
      try { u = new URL(n.wecom_webhook); } catch (e) { return tr("企业微信 Webhook 不是合法 URL"); }
      if (u.protocol !== "https:" || u.hostname !== "qyapi.weixin.qq.com" ||
          u.pathname !== "/cgi-bin/webhook/send" || !u.searchParams.get("key")) {
        return tr("企业微信 Webhook 必须是 https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…");
      }
    }
  }
  if (n.email_enabled) {
    const emailRe = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;
    if (!n.email_host) return tr("邮件通知已启用，请填写 SMTP 服务器地址");
    const from = n.email_from || n.email_user;
    if (!from) return tr("邮件通知已启用，请填写发件人邮箱");
    if (!emailRe.test(from)) return tr("发件人邮箱格式不正确：{email}", { email: from });
    if (!n.email_to) return tr("邮件通知已启用，请填写收件人邮箱");
    const bad = n.email_to.split(/[,;，；\s]+/).filter(Boolean).find(x => !emailRe.test(x));
    if (bad) return tr("收件人邮箱格式不正确：{email}", { email: bad });
  }
  return "";
}

async function testNotifyChannel(channel) {  const isEmail = channel === "email";
  const btn = $(isEmail ? "#btnNotifyTestEmail" : "#btnNotifyTestWecom");
  const box = $(isEmail ? "#notifyTestEmailResult" : "#notifyTestWecomResult");
  const label = btn ? btn.textContent : "";
  if (btn) { btn.disabled = true; btn.textContent = tr("发送中…"); }
  if (box) box.innerHTML = `<span class="muted">${tr("正在用当前表单里的{channel}配置发送…", { channel: isEmail ? tr("邮件") : tr("企业微信") })}</span>`;
  try {
    // 只测当前通道，并且直接用页面上当前输入，不需要先保存。
    const r = await api("/api/notify/test", { method: "POST", body: JSON.stringify({ notify: notifyFormBody(), channel }) });
    const res = isEmail ? r.email : r.wecom;
    const code = String((isEmail ? r.email_code : r.wecom_code) || "");
    const params = (isEmail ? r.email_params : r.wecom_params) || {};
    const ok = code === "notify_sent";
    const text = code ? trApiItem({ error_code: code, error_params: params, error: res }) : (res ? tr(res) : tr("没有返回结果"));
    if (box) box.innerHTML = `<span${ok ? "" : ' style="color:var(--red)"'}>${esc(text)}</span>`;
  } catch (e) {
    if (box) box.innerHTML = `<span style="color:var(--red)">${esc(e.message || tr("发送失败"))}</span>`;
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = label; }
  }
}

/* 目录访问体检：默认不探测。只有用户主动点「全库体检」才遍历整库（会唤醒磁盘），
   后台执行、显示进度、可取消。没体检过时明确显示「未体检」，不默认打绿勾。 */
let dirProbeTimer = null;
// 体检进行中每 3 秒轮询一次；只能有一个定时器，且抽屉关闭 / 切离乐库页时停止，
// 否则网络盘卡住时页面会一直后台请求。
function scheduleDirProbe(ms) {
  if (dirProbeTimer) { clearTimeout(dirProbeTimer); dirProbeTimer = null; }
  if (!MLD.shared.drawerOpen || !cacheSectionVisible()) return;
  dirProbeTimer = setTimeout(loadDirProbe, ms);
}
function stopDirProbeTimer() {
  if (dirProbeTimer) { clearTimeout(dirProbeTimer); dirProbeTimer = null; }
}
// 单个音乐根内联渲染的失败目录上限；其余折叠进 <details>，
// 整库只读几千个目录时避免一次生成几千个 DOM 节点。
const DIR_PROBE_FAIL_PREVIEW = 30;

function dirProbeFailLine(f) {
  const dir = typeof f === "string" ? f : ((f && f.dir) || "");
  const why = (f && f.reason) || "";
  return `<div style="margin-left:14px;font-size:11.5px;color:var(--red)">✕ ${esc(dir)}${why ? " — " + esc(why) : ""}</div>`;
}

function dirProbeFailText(f) {
  const dir = typeof f === "string" ? f : ((f && f.dir) || "");
  const why = (f && f.reason) || "";
  return dir + (why ? " — " + why : "");
}

function dirProbeFailedBlock(p) {
  const list = p.failed || [];
  if (!list.length) return "";
  const total = Number(p.failed_total) || list.length;
  const head = list.slice(0, DIR_PROBE_FAIL_PREVIEW).map(dirProbeFailLine).join("");
  let block = head;
  if (list.length > DIR_PROBE_FAIL_PREVIEW) {
    const rest = list.slice(DIR_PROBE_FAIL_PREVIEW).map(dirProbeFailText).join("\n");
    block += `<details style="margin-left:14px;margin-top:4px">
      <summary style="font-size:11.5px;color:var(--red)">${tr("其余 {n} 个失败目录（点击展开）", { n: list.length - DIR_PROBE_FAIL_PREVIEW })}</summary>
      <pre style="white-space:pre-wrap;word-break:break-all;font-size:11.5px;margin:4px 0 0">${esc(rest)}</pre>
    </details>`;
  }
  // 接口每个根最多回传 200 条；被截断时给完整清单下载入口。
  if (p.failed_truncated || total > list.length) {
    block += `<div style="margin-left:14px;font-size:11.5px" class="muted">${tr("共 {total} 个失败目录，页面仅展示前 {shown} 个；", { total, shown: list.length })}<a href="${API_BASE}/api/dirprobe/failed" download>${tr("下载完整清单")}</a></div>`;
  }
  return block;
}

async function loadDirProbe() {
  const body = $("#dirProbeBody");
  if (!body) return;
  let r;
  try { r = await api("/api/dirprobe?consume_warnings=1"); }
  catch (e) {
    body.innerHTML = `<span style="color:var(--red)">${tr("读取体检结果失败：{error}", { error: esc(e.message || e) })}</span>`;
    // 体检可能还在跑：保留错误提示，但稍后继续拉，避免进度永久冻结。
    if (MLD.shared.drawerOpen && cacheSectionVisible()) scheduleDirProbe(3000);
    return;
  }
  if (dirProbeTimer) { clearTimeout(dirProbeTimer); dirProbeTimer = null; }
  const btn = $("#btnDirProbeRefresh");
  if (btn) btn.textContent = r.running ? tr("取消体检") : tr("全库体检");
  // 保存配置时权限检查超时、之后才返回的失败提示：只在这一次拉取时展示。
  const lateWarns = (r.warnings || [])
    .map(w => `<div style="font-size:11.5px;color:var(--red)">✕ ${esc(w)}</div>`).join("");
  if (r.running) {
    body.innerHTML = lateWarns + `<div class="hint" style="font-size:12px;color:var(--accent,#4a90d9)">${tr("⏳ 正在全库体检：已检查 {n} 个目录…（本页会自动刷新；点「取消体检」可中止）", { n: Number(r.checked || 0) })}</div>`;
    scheduleDirProbe(3000);
    return;
  }
  if (!r.probed) {
    body.innerHTML = lateWarns + `<span class="muted">${tr("未体检。点「全库体检」会遍历所有音乐目录并唤醒磁盘，只在排查权限问题时使用。")}</span>`;
    return;
  }
  const list = r.results || [];
  if (!list.length) {
    body.innerHTML = lateWarns + `<span class="muted">${tr("未配置音乐目录，填好保存后再做体检。")}</span>`;
    return;
  }
  const rows = list.map(p => {
    const rw = !p.readable
      ? `${tr("读")} <span style="color:var(--red)">✕</span> / ${tr("写")} <span style="color:var(--red)">✕</span>`
      : p.writable
        ? `${tr("读")} <span style="color:var(--green)">✓</span> / ${tr("写")} <span style="color:var(--green)">✓</span>`
        : `${tr("读")} <span style="color:var(--green)">✓</span> / ${tr("写")} <span style="color:var(--red)">✕</span>`;
    const fails = dirProbeFailedBlock(p);
    return `<div style="padding:6px 0;border-bottom:1px dashed rgba(127,127,127,.25)">
      <div style="font-size:12.5px"><b style="word-break:break-all">${esc(p.dir)}</b> — ${rw}<br>
      <span class="muted" style="font-size:11.5px">${tr("已检查 {n} 个目录（子目录 {sub} 个）", { n: Number(p.checked || 0), sub: Number(p.sub_total || 0) })}</span></div>${fails}</div>`;
  }).join("");
  body.innerHTML = lateWarns + rows
    + `<div class="hint" style="margin-top:8px;font-size:11.5px">${tr("体检时间 {at}。「可写」= 目录能建/删新文件；已有音频文件本身的写权限另见曲目的「标签可写」状态。", { at: esc(r.at) })}</div>`;
}

async function refreshDirProbe(btn) {
  // 先取状态：正在跑时这个按钮是「取消体检」，不重复触发。
  let state = null;
  try { state = await api("/api/dirprobe"); } catch (e) { /* 状态读不到就直接尝试启动 */ }
  if (state && state.running) {
    if (!confirm(tr("正在体检中，确定取消这一轮吗？取消后保留上一次的体检结果。"))) return;
    btn.disabled = true;
    try { await api("/api/dirprobe/cancel", { method: "POST" }); toast(tr("已请求取消体检")); }
    catch (e) { toast(tr("取消失败：{error}", { error: e.message }), "err"); }
    btn.disabled = false;
    scheduleDirProbe(800);
    return;
  }
  if (!confirm(tr("全库体检会遍历所有音乐目录并唤醒磁盘，目录很多时可能持续较久。确定开始？"))) return;
  btn.disabled = true;
  try {
    const r = await api("/api/dirprobe/refresh", { method: "POST" });
    if (r && r.already_running) toast(tr("已有一轮体检在进行中，无需重复触发"));
  } catch (e) { toast(tr("触发体检失败：{error}", { error: e.message }), "err"); }
  btn.disabled = false;
  scheduleDirProbe(800);
}

/* 设置面板出口：缓存、自动刮削、通知预校验、目录体检。 */
Object.assign(MLD.settings, {
  cacheSectionVisible, loadCacheInfo, pollCoverBusy, clearCoverCache, clearPlayCache,
  loadAutoScrapeState, pollAutoScrapeUntilIdle, triggerAutoScrape,
  notifyFormBody, validateNotifyConfig, testNotifyChannel, setWecomHookSaved,
  scheduleDirProbe, stopDirProbeTimer, dirProbeFailLine, dirProbeFailText,
  dirProbeFailedBlock, loadDirProbe, refreshDirProbe,
});
})(window.MLD = window.MLD || {});
