function refreshData() {
  // 并发调用合并成一次；全部拉完再统一重绘，避免扫描完成后统计、专辑、曲目三份数据不同步
  if (_refreshPromise) return _refreshPromise;
  _refreshPromise = Promise.all([loadLibrary(), loadStatus()])
    .then(() => {
      _libStatsSig = JSON.stringify(S.stats || {});
      renderMain();
      if (S.view === "detail") renderDetail();
      // 顶部「最近入库」的待确认计数要跟着曲库一起更新；但用户正在改路径时
      // 不要整体重绘右侧详情，否则输入框会被重置回原值。
      if (typeof loadIntakeQueue === "function" && !intakeDraftDirty()) loadIntakeQueue();
    })
    .finally(() => { _refreshPromise = null; });
  return _refreshPromise;
}

// 曲库自动刷新：实时监控与自动刮削是后端自发任务，前端不会跟随它们的进度条，
// 页面开着不动就看不到新入库/补好歌词的歌。定时比对 /api/status 的统计快照，
// 曲目数、缺歌词数等真发生变化时才拉全量曲库重绘，纯查询任务不触发。
async function checkLibraryAutoRefresh() {
  try {
    const d = await api("/api/status");
    const sig = JSON.stringify(d.stats || {});
    if (_libStatsSig === null) { _libStatsSig = sig; return; } // 首次只建基线
    if (sig === _libStatsSig) return;
    // 有写库任务正在跑时跳过：任务结束时 finish() 自己会 refreshData，
    // 避免读到中途态触发多余刷新和误报。自动匹配专辑走 live_items 静默刷新，
    // 也不能在这里弹「曲库已更新」的提示。
    if ((d.running || []).some(j => ["scan", "auto", "watchscan", "resolve"].includes(j.kind))) return;
    // 曲库统计变了，说明后台扫描/自动入库搬过文件：待整理预览可能已经和磁盘
    // 不一致。先标过期，用户下次进入时重算；不要直接覆盖用户正在改的路径。
    orgMarkPreviewStale();
    await refreshData();
    toast(tr("曲库已更新，列表已自动刷新"), "ok");
  } catch (_) { /* 轮询失败静默，下一轮重试 */ }
}
function startLibraryAutoRefresh() {
  // 30 秒一次；页面不可见时浏览器会节流定时器，回来时靠 visibilitychange 补一次。
  setInterval(() => {
    if (document.visibilityState === "visible") checkLibraryAutoRefresh().catch(() => {});
  }, 30000);
}

/* ---------------- 设置 ---------------- */
function fmtBytes(n) {
  n = Number(n) || 0;
  if (n >= 1024 * 1024 * 1024) return (n / (1024 * 1024 * 1024)).toFixed(2) + " GB";
  if (n >= 1024 * 1024) return (n / (1024 * 1024)).toFixed(1) + " MB";
  if (n >= 1024) return (n / 1024).toFixed(1) + " KB";
  return n + " B";
}

/* ---------------- 操作记录 ---------------- */

async function openAuditHistory() {
  try {
    const d = await api("/api/audit?limit=200");
    const items = d.items || [];
    const rows = items.map(it => {
      const status = Number(it.status || 0);
      const code = String(it.action_code || "");
      const cls = status >= 400 ? "bad" : ((code === "config_restore" || code === "config_restore_corrupt") ? "warn" : "");
      return `<tr>
        <td>${esc(it.time || "")}</td>
        <td class="${cls}">${esc(trAuditAction(code, it.action || ""))}</td>
        <td>${esc(it.user || "-")}</td>
        <td>${status ? esc(String(status)) : "-"}</td>
        <td>${esc(it.detail || it.target || "")}</td>
      </tr>`;
    }).join("");
    showModal(tr("操作记录"), tr("最近 200 条写操作与备份回滚"), `
      <div class="hint" style="margin-bottom:12px">${tr("只记录动作、目标、操作者和结果，不保存 Cookie、密码或请求正文。新记录在前。")}</div>
      ${rows ? `<table><thead><tr><th>${tr("时间")}</th><th>${tr("动作")}</th><th>${tr("操作者")}</th><th>${tr("状态")}</th><th>${tr("说明")}</th></tr></thead><tbody>${rows}</tbody></table>` : `<div class="empty">${tr("还没有操作记录。保存设置、扫描、修复、写歌词或还原备份后会出现在这里。")}</div>`}
    `, `<button class="btn small ghost" id="auditModalClose">${tr("关闭")}</button>`);
    const close = $("#auditModalClose");
    if (close) close.addEventListener("click", hideModal);
  } catch (e) {
    toast(tr("读取操作记录失败：{error}", { error: e.message }), "err");
  }
}

// 任务占用时按钮会被禁用；停在这里时每 5 秒重查一次，任务结束后自动恢复，
// 不需要用户反复重开设置页。
let cacheBusyTimer = null;
// 抽屉是否真的打开：cacheSectionVisible 只看 panel 是否 active，
// 请求在关闭抽屉之后才返回时仍会判定「可见」，必须再看这个状态。
let drawerOpen = false;

function cacheSectionVisible() {
  // 注意：openDrawer 里是先 setDrawerTab（触发本函数）再 setDrawerOpen(true)，
  // 所以这里不能判断 #drawer 是否 hidden，否则首次打开永远判定为不可见。
  // 抽屉关闭时由 setDrawerOpen(false) 主动清掉定时器。
  const panel = document.querySelector('#drawerPanels .drawer-panel[data-dpanel="library"]');
  return !panel || panel.classList.contains("active");
}

async function loadCacheInfo() {
  const box = $("#cacheInfo");
  const btn = $("#btnCacheClear");
  const cbtn = $("#btnCoverGc");
  if (!box) return;
  if (cacheBusyTimer) { clearTimeout(cacheBusyTimer); cacheBusyTimer = null; }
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
      if (busy && drawerOpen && cacheSectionVisible()) cacheBusyTimer = setTimeout(pollCoverBusy, 5000);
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
  cacheBusyTimer = null;
  let st = null;
  try { st = await api("/api/cover/gc/status?wait=1"); }
  catch (e) {
    // 单次请求失败不能让按钮永远卡在「任务进行中」：保留错误提示，稍后重试。
    if (drawerOpen && cacheSectionVisible()) cacheBusyTimer = setTimeout(pollCoverBusy, 5000);
    return;
  }
  if (!st || !st.job_busy) { await loadCacheInfo(); return; }
  if (drawerOpen && cacheSectionVisible()) cacheBusyTimer = setTimeout(pollCoverBusy, 500);
}

function clearCoverCache() {
  confirmDo(tr("清理封面缓存"),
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
  confirmDo(tr("清理试听缓存"),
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

function setDrawerTab(name) {
  $$("#drawerTabs .drawer-tab").forEach(b => {
    const on = b.getAttribute("data-dtab") === name;
    b.classList.toggle("active", on);
    b.setAttribute("aria-selected", on ? "true" : "false");
  });
  $$("#drawerPanels .drawer-panel").forEach(p => {
    p.classList.toggle("active", p.getAttribute("data-dpanel") === name);
  });
  // 「最近入库」已经移到左侧「待整理」组，不再是设置页，这里不再按需拉账本。
  const panels = $("#drawerPanels");
  if (panels) panels.scrollTop = 0;
  if (name === "library") {
    loadCacheInfo();
    if (drawerOpen) loadDirProbe();
    if (typeof loadOrgStyle === "function") loadOrgStyle();
  } else {
    stopDirProbeTimer();
    if (cacheBusyTimer) { clearTimeout(cacheBusyTimer); cacheBusyTimer = null; }
  }
  if (name === "cookie") checkCookies();
}

async function loadAutoScrapeState() {
  const box = $("#autoScrapeState");
  if (!box) return null;
  try {
    const s = await api("/api/auto-scrape");
    const when = s.last_run ? new Date(s.last_run * 1000).toLocaleString() : tr("尚未运行");
    const st = { done: tr("完成"), none: tr("没有要处理的曲目"), error: tr("失败"), scan_error: tr("扫描失败"), scan_busy: tr("扫描占用中"), auto_busy: tr("已有任务占用") }[s.last_status] || s.last_status || tr("等待首次运行");
    box.innerHTML = `<b>${esc(st)}</b>${s.busy ? tr(" · 正在检查") : ""}<br><span class="muted">${tr("上次：{when}", { when: esc(when) })}${s.last_summary ? " · " + esc(s.last_summary) : ""}</span>`;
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

/* 通知配置的前端预校验：后端只在真正发送时 WARN，保存阶段会把
    “启用了但没填地址”的配置写进去，用户以为已经生效。这里在提交前挡住。 */
function validateNotifyConfig(n) {
  if (!n) return "";
  if (n.wecom_enabled) {
    if (!n.wecom_webhook) {
      // Webhook 只写不读：打开设置时输入框为空，留空提交表示沿用已保存的值。
      if (!wecomHookSaved) return tr("企业微信通知已启用，请填写 Webhook 地址");
    } else {
      let u = null;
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
  if (!drawerOpen || !cacheSectionVisible()) return;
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
    if (drawerOpen && cacheSectionVisible()) scheduleDirProbe(3000);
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

async function openDrawer(tab) {
  // 安装脚本写入的音乐库路径在后端 config.json 里，打开设置时重新拉一次，保证直接带出而不是空框。
  // 拉取失败时绝不能按"空配置"回填：一旦保存就把 music_dirs 等写成空数组，等于清空用户配置。
  S.configLoadFailed = false;
  try { S.config = await api("/api/config"); } catch (e) {
    S.configLoadFailed = true;
    toast(tr("读取设置失败，本次不提供保存：{error}", { error: e.message }), "err");
  }
  const cfgSaveBtn = $("#cfgSave");
  if (cfgSaveBtn) {
    cfgSaveBtn.disabled = !!S.configLoadFailed;
    cfgSaveBtn.title = S.configLoadFailed ? tr("读取设置失败，请关闭后重试") : "";
  }
  const c = S.config;
  $("#cfgDirs").value = (c.music_dirs || []).join("\n");
  $("#cfgScore").value = c.min_match_score != null ? c.min_match_score : 65;
  $("#cfgExisting").value = c.existing_compare || "auto";
  $("#cfgExclude").value = (c.exclude_dirs || []).join(",");
  $("#cfgArtistAliases").value = (c.artist_aliases || []).join("\n");
  $("#cfgArtistSeed").checked = c.artist_alias_seed !== false;
  fillOrgForm(c);
  // 打开设置时顺手拉一次地区缓存，别让面板一直空着。
  loadRegions(false);
  const p = c.providers || {};
  $("#cfgLrclib").checked = !!p.lrclib;
  $("#cfgNetease").checked = !!p.netease;
  $("#cfgQq").checked = !!p.qq;
  $("#cfgLrclibContact").value = (c.lrclib || {}).contact || "";
  // Cookie 是只写字段：GET 不回显明文，输入框始终留空；用显眼的标签展示保存状态，
  // 避免用户看到空框误以为「保存了又没了」。
  const cn = $("#cfgCookieNetease"), cq = $("#cfgCookieQq");
  cn.value = ""; cq.value = "";
  renderCookieSaved();
  invalidateCookieState("Netease");
  invalidateCookieState("Qq");
  $("#cfgProxy").value = (c.net || {}).proxy || "";
  $("#cfgIpv4").checked = (c.net || {}).prefer_ipv4 !== false;
  $("#cfgTrustedProxies").value = (c.trusted_proxies || []).join("\n");
  $("#cfgGatewayAdmins").value = (c.gateway_admins || []).join("\n");
  $("#cfgRenameAudio").checked = !!c.rename_audio_with_lrc;
  $("#cfgTagWrite").checked = !!c.tag_write;
  $("#cfgVerifySkipInstr").checked = c.verify_skip_instrumental !== false;
  // 这三项默认是 true，用 !==false 兼容缺少字段的老配置。
  $("#cfgSkipHidden").checked = c.skip_hidden !== false;
  $("#cfgScanWorkers").value = c.scan_workers || 4;
  $("#cfgWriteInstLrc").checked = c.write_instrumental_lrc !== false;
  const a = c.auto_scrape || {};
  $("#cfgAutoEnabled").checked = !!a.enabled;
  $("#cfgAutoBatch").value = a.max_batch || 200;
  const wf = c.watch || {};
  $("#cfgWatchEnabled").checked = wf.enabled !== false;
  $("#cfgWatchDebounce").value = wf.debounce_seconds || 30;
  const n = c.notify || {};
  $("#cfgNotifyEmail").checked = !!n.email_enabled;
  $("#cfgMailHost").value = n.email_host || "";
  $("#cfgMailPort").value = n.email_port || 465;
  $("#cfgMailTls").value = n.email_tls === false ? "0" : "1";
  $("#cfgMailUser").value = n.email_user || "";
  $("#cfgMailPass").value = "";
  $("#cfgMailPass").placeholder = n.email_pass_set ? tr("已保存授权码，留空保持不变") : tr("留空则保持原密码");
  $("#cfgMailFrom").value = n.email_from || "";
  $("#cfgMailTo").value = n.email_to || "";
  $("#cfgNotifyWecom").checked = !!n.wecom_enabled;
  $("#cfgWecomHook").value = "";
  wecomHookSaved = !!n.wecom_webhook_set;
  $("#cfgWecomHook").placeholder = n.wecom_webhook_set ? tr("已保存 Webhook，留空保持不变；填新值可覆盖") : "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...";
  $("#cfgNotifyDownload").checked = n.on_download !== false;
  $("#cfgNotifyAuto").checked = n.on_auto !== false;
  $("#cfgNotifyError").checked = n.on_error !== false;
  $("#cfgNotifyIngest").checked = !!n.on_ingest;
  $("#cfgUser").value = c.username || "admin";
  $("#cfgPwd").value = "";
  $("#cfgPwdCur").value = "";
  $("#cfgListenPort").value = c.listen_port || 8899;
  setDrawerTab(tab || "library");
  setDrawerOpen(true);
  loadSourceHealth(false);
  loadAutoScrapeState();
}

// 自动整理配置回填：设置抽屉与待整理工作台共用同一份表单。
// 库根下第一层文件夹名，给「地区类别表」的文件夹名一列当候选：
// 用户库里可能叫「1」「中文」这种看不出地区的名字，只能由他来指定。
let catDirCandidates = null;

async function loadCatDirCandidates(force) {
  const list = $("#orgCatDirList");
  if (!list) return;
  if (!catDirCandidates || force) {
    try {
      const d = await api("/api/library/top-dirs");
      catDirCandidates = (d && d.names) || [];
    } catch (e) {
      catDirCandidates = [];
      return;
    }
  }
  list.innerHTML = catDirCandidates
    .map(n => `<option value="${escapeAttr(n)}"></option>`)
    .join("");
}

/* ---------------- 地区类别表 ----------------
 * 用户的理解方式：库里那层文件夹叫「中文」，那「中文」这一类就是华语；
 * 而 CN / TW 的歌手算华语。所以把 categories（类别）/ dirs（类别→文件夹名）/
 * map（国家码→类别）三份配置合成一张表，一行就是「类别 | 库里文件夹叫 | 国家码」。
 */
let catDirRows = [];

// 内置四类与它们默认认的国家码：欧美 / 其它 不填也能用，用户要改就覆盖。
const BUILTIN_CAT_CODES = {
  "华语": ["CN", "HK", "TW", "MO"],
  // SG / MY / ID / TH / PH / VN 等不是按国家定类，而是看歌手是不是中文名，
  // 所以不写进内置码表：写在表里会把当地英文歌手也硬塞成华语。

  "日韩": ["JP", "KR", "KP"],
  "欧美": ["US", "GB", "CA", "AU", "NZ", "IE", "FR", "DE", "IT", "ES", "PT", "NL",
    "BE", "CH", "AT", "SE", "NO", "DK", "FI", "PL", "RU", "GR", "CZ",
    "TR", "IL", "SA", "AE", "QA", "KW", "BH", "OM", "JO", "LB", "IQ", "IR", "EG", "MA", "DZ", "TN",
    "BR", "MX", "AR", "CL", "CO", "PE", "VE", "UY", "EC", "BO", "PY", "CR", "CU", "DO", "PA", "GT", "SV", "HN", "NI", "TT"],
  "其它": [],
};
const BUILTIN_CATS = ["华语", "日韩", "欧美", "其它"];
// 这些地区本地也出中文歌手：不按国家定类，按歌手名是不是中文来判，
// 所以从「华语」那一列里剔掉，免得把当地的英文歌手也塞成华语。
const MULTI_LANG_CODES = ["SG", "MY", "ID", "TH", "PH", "VN", "MM", "KH", "LA", "BN"];

// 没有任何配置时的四行底稿，让打开设置就能照着填。
function catDirSeedRows() {
  return BUILTIN_CATS.map(cat => ({
    cat: cat,
    dir: "",
    codes: (BUILTIN_CAT_CODES[cat] || []).join(","),
  }));
}

function catDirRowsFromConfig(og) {
  const rg = (og && og.regions) || {};
  const dirs = rg.dirs || {};
  const map = rg.map || {};
  // 只有用户还没明确保存过这张表时才展示内置码。保存过一次后，表格就是唯一依据：
  // 清空某行的国家码不能被内置码重新填回来，否则用户永远删不掉。
  const mapExplicit = rg.map_explicit === true;
  const order = [];
  const seen = {};
  const push = (c) => {
    c = String(c || "").trim();
    if (!c || seen[c]) return;
    seen[c] = true;
    order.push(c);
  };
  (og.categories || []).forEach(x => push(x && x.dir));
  Object.keys(dirs).sort().forEach(push);
  Object.keys(map).forEach(k => push(map[k]));
  // 内置四类始终在表里：用户不用自己加「欧美」「其它」。
  BUILTIN_CATS.forEach(push);
  const codesOf = {};
  Object.keys(map).forEach(k => {
    const c = String(map[k] || "").trim();
    if (!c) return;
    (codesOf[c] = codesOf[c] || []).push(k.toUpperCase());
  });
  return order.map(cat => {
    const own = (codesOf[cat] || []).sort();
    const builtin = mapExplicit ? [] : (BUILTIN_CAT_CODES[cat] || []);
    // 没保存过这张表时，内置码和已存的码合并展示；保存过以后只认已存的码，
    // 这样清空「欧美」的国家码、或删掉自建类别后，刷新不会又长回来。
    let codes = own.length ? Array.from(new Set(own.concat(builtin))).sort() : builtin;
    if (cat === "华语") codes = codes.filter(c => !MULTI_LANG_CODES.includes(c));
    return {
      cat: cat,
      dir: String(dirs[cat] || ""),
      codes: codes.join(","),
    };
  });
}

function renderCatDirRows() {
  const box = $("#orgCatDirRows");
  if (!box) return;
  if (!catDirRows.length) catDirRows = catDirSeedRows();
  const head = `<div class="catdir-row catdir-head"><span>${tr("地区类别")}</span><span>${tr("库里该类的文件夹叫什么")}</span><span>${tr("哪些国家码算这一类")}</span><span></span></div>`;
  const body = catDirRows.map((r, i) => `<div class="catdir-row">
      <input type="text" data-i="${i}" data-k="cat" value="${escapeAttr(r.cat)}" placeholder="${tr("新类别")}">
      <input type="text" data-i="${i}" data-k="dir" value="${escapeAttr(r.dir)}" list="orgCatDirList" placeholder="${tr("选库里文件夹")}">
      <input type="text" data-i="${i}" data-k="codes" value="${escapeAttr(r.codes)}" placeholder="${tr("如 CN,HK")}">
      <button class="mini catdir-del" data-i="${i}" title="${tr("删掉这一类")}">${tr("删除")}</button>
    </div>`).join("");
  const hint = `<div class="catdir-hint">${tr("保存后这张表就是唯一依据：之后版本新增的内置国家码不会自动补回，需要时请手工加一行。")}</div>`;
  box.innerHTML = head + body + hint;
}

// 行内编辑直接写回 catDirRows，保存时统一收集，不用逐行读 DOM。
function bindCatDirRows() {
  const box = $("#orgCatDirRows");
  if (!box || box.dataset.bound) return;
  box.dataset.bound = "1";
  box.addEventListener("input", (e) => {
    const t = e.target;
    const i = Number(t.getAttribute("data-i"));
    const k = t.getAttribute("data-k");
    if (!k || !catDirRows[i]) return;
    catDirRows[i][k] = t.value;
  });
  box.addEventListener("click", (e) => {
    if (!e.target.classList.contains("catdir-del")) return;
    const i = Number(e.target.getAttribute("data-i"));
    catDirRows.splice(i, 1);
    renderCatDirRows();
  });
}

/* 表 → 配置：类别名同时补进分类规则（没有关键词也留着，好让扫描去认库里已有的目录）。 */
function orgCategoryTablePayload() {
  const dirs = {};
  const map = {};
  const cats = [];
  catDirRows.forEach((r) => {
    const cat = String(r.cat || "").trim();
    if (!cat) return;
    if (!cats.includes(cat)) cats.push(cat);
    const dir = String(r.dir || "").trim();
    if (dir) dirs[cat] = dir;
    String(r.codes || "").split(/[,，、\s]+/).forEach((c) => {
      c = c.trim().toUpperCase();
      if (c) map[c] = cat;
    });
  });
  const rules = parseCategoryLines($("#cfgOrgCategories") ? $("#cfgOrgCategories").value : "");
  // 表格是类别清单的唯一依据：删掉一行后，分类规则里同名的旧行也要一起丢弃，
  // 否则下次 catDirRowsFromConfig 会从 categories 把这一行重新画回来。
  const tableRules = rules.filter(x => cats.includes(x.dir));
  cats.forEach((cat) => {
    if (!tableRules.some(x => x.dir === cat)) tableRules.push({ dir: cat });
  });
  return { categories: tableRules, dirs: dirs, map: map };
}

/* 整理表单里「分类层」这一段：预览、执行、保存共用，避免预览用一套、入库用另一套。 */
function orgRegionsPayload() {
  const t = orgCategoryTablePayload();
  return {
    enabled: $("#cfgOrgRegionOn") ? $("#cfgOrgRegionOn").checked : true,
    map: t.map,
    // 这次提交的 map/dirs 是整张表的真实状态：保存后前端不再补内置码。
    map_explicit: true,
    default: $("#cfgOrgRegionDefault") ? $("#cfgOrgRegionDefault").value.trim() : "",
    dirs: t.dirs,
    split: {
      mode: ($("#cfgOrgSplitOn") && !$("#cfgOrgSplitOn").checked)
        ? "off"
        : ($("#cfgOrgSplitMode") ? $("#cfgOrgSplitMode").value : "auto"),
      male: $("#cfgOrgSplitMale") ? $("#cfgOrgSplitMale").value.trim() : "",
      female: $("#cfgOrgSplitFemale") ? $("#cfgOrgSplitFemale").value.trim() : "",
      group: $("#cfgOrgSplitGroup") ? $("#cfgOrgSplitGroup").value.trim() : "",
    },
  };
}

function escapeAttr(s) {
  return String(s == null ? "" : s).replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;");
}

function fillOrgForm(c) {
  const og = (c && c.organize) || {};
  if ($("#cfgOrgInbox")) $("#cfgOrgInbox").value = og.inbox || "";
  if ($("#cfgOrgRoot")) $("#cfgOrgRoot").value = og.root || "";
  if ($("#cfgOrgTemplate")) $("#cfgOrgTemplate").value = og.template || "";
  if ($("#cfgOrgOverwrite")) $("#cfgOrgOverwrite").value = og.overwrite || "quality";
  if ($("#cfgOrgDeleteSource")) $("#cfgOrgDeleteSource").checked = og.delete_source !== false;
  if ($("#cfgOrgReuseAlbum")) $("#cfgOrgReuseAlbum").checked = og.reuse_album_dir !== false;
  if ($("#cfgOrgAutoIngest")) $("#cfgOrgAutoIngest").checked = !!og.auto_ingest;
  if ($("#cfgOrgVerifyIntegrity")) $("#cfgOrgVerifyIntegrity").checked = og.verify_integrity !== false;
  if ($("#cfgOrgFfmpegPath")) $("#cfgOrgFfmpegPath").value = og.ffmpeg_path || "";
  if ($("#cfgOrgAutoDelay")) {
    const n = Number(og.auto_ingest_delay);
    $("#cfgOrgAutoDelay").value = String(Number.isFinite(n) && n >= 30 ? n : 120);
  }
  // 分类与地区：回填成可读的文本行。用户在库里已经分好的目录不在这里，
  // 这里只展示规则与缓存——两者都只是「新艺人」的落位依据。
  if ($("#cfgOrgCategories")) $("#cfgOrgCategories").value = categoryLines(og.categories || []);
  const rg = og.regions || {};
  // 两个开关：地区分类层总开关；性别/组合细分开关（关掉等于老的 mode=off）。
  if ($("#cfgOrgRegionOn")) $("#cfgOrgRegionOn").checked = rg.enabled !== false;
  $$("#cfgOrgCategories, #cfgOrgRegionDefault").forEach(el => { el.disabled = rg.enabled === false; });
  if ($("#cfgOrgRegionDefault")) $("#cfgOrgRegionDefault").value = rg.default || "";
  // 地区类别表：类别 / 库里文件夹名 / 国家码，三处配置合成一张表。
  catDirRows = catDirRowsFromConfig(og);
  renderCatDirRows();
  loadCatDirCandidates();
  const spl = rg.split || {};
  // 老配置只有 enabled：false 视作 off，其余一律按 auto（不强制细分）。
  const splitMode = spl.mode || (spl.enabled === false ? "off" : "auto");
  if ($("#cfgOrgSplitOn")) $("#cfgOrgSplitOn").checked = splitMode !== "off";
  // 下拉只留 auto / on；off 由上面的开关表达，老配置的 off 也要能显示。
  if ($("#cfgOrgSplitMode")) $("#cfgOrgSplitMode").value = splitMode === "on" ? "on" : "auto";
  const splOff = splitMode === "off";
  $$("#cfgOrgSplitMode, #cfgOrgSplitMale, #cfgOrgSplitFemale, #cfgOrgSplitGroup")
    .forEach(el => { el.disabled = splOff; });
  if ($("#cfgOrgSplitMale")) $("#cfgOrgSplitMale").value = spl.male || "男歌手";
  if ($("#cfgOrgSplitFemale")) $("#cfgOrgSplitFemale").value = spl.female || "女歌手";
  if ($("#cfgOrgSplitGroup")) $("#cfgOrgSplitGroup").value = spl.group || "组合";
}

/* ---------------- 待整理工作台 ----------------
 * 自动整理 / CUE 分割从设置抽屉搬到左侧「待整理」下，各自一个页面：
 * 左侧列出结果按源目录分组的文件夹，右侧顶部是操作按钮，下面是所选文件夹的列表。
 */
const TOOL_PAGES = {
  organize: {
    title: tr("待整理"),
    sub: tr("待整理目录里的歌曲按标签算出目标路径，预览确认后再入库；参数在设置里。"),
  },
  cue: {
    title: tr("CUE 分割"),
    sub: tr("扫描待整理目录里的整轨 + .cue，切成逐轨 FLAC 后再去自动整理入库。"),
  },
  intake: {
    title: tr("最近入库"),
    sub: tr("自动整理刚放进库里、还没确认的曲目：左边选一条，右边改路径或标签，确认无误点标记。"),
  },
};

function openToolPage(name) {
  const meta = TOOL_PAGES[name];
  if (!meta) return;
  S.toolPage = name;
  document.body.classList.add("tool-mode");
  $("#mainView").classList.add("hidden");
  $("#toolView").classList.remove("hidden");
  const toolbar = document.querySelector(".toolbar.menu");
  if (toolbar) toolbar.classList.add("hidden");
  $("#mainSearch").classList.add("hidden");
  const pf = $("#pageFoot");
  if (pf) pf.classList.add("hidden");
  $("#tree").classList.add("hidden");
  $("#toolTree").classList.remove("hidden");
  $$("#sideTabs .side-tab, #toolTabs .side-tab").forEach(b => b.classList.remove("active"));
  $$(".side-tab[data-tool]").forEach(b => b.classList.toggle("active", b.getAttribute("data-tool") === name));
  $("#toolTitle").textContent = meta.title;
  $("#toolSub").textContent = meta.sub;
  const org = name === "organize";
  const cue = name === "cue";
  const intake = name === "intake";
  $("#toolOrganize").classList.toggle("hidden", !org);
  $("#toolCue").classList.toggle("hidden", !cue);
  $("#toolIntake").classList.toggle("hidden", !intake);
  $("#btnToolCfg").classList.toggle("hidden", !org);
  $("#btnOrgPreview").classList.toggle("hidden", !org);
  $("#btnOrgRun").classList.toggle("hidden", !org);
  $("#btnCueScan").classList.toggle("hidden", !cue);
  const btnIntakeReload = $("#btnIntakeReload");
  if (btnIntakeReload) btnIntakeReload.classList.toggle("hidden", !intake);
  if (intake) initIntakeTool();
  else if (org) initOrganizeTool();
  else initCueTool();
}

function closeToolPage() {
  if (!S.toolPage) return;
  S.toolPage = null;
  document.body.classList.remove("tool-mode");
  $("#toolView").classList.add("hidden");
  $("#mainView").classList.remove("hidden");
  const toolbar = document.querySelector(".toolbar.menu");
  if (toolbar) toolbar.classList.remove("hidden");
  $("#toolTree").classList.add("hidden");
  $("#tree").classList.remove("hidden");
  $$(".side-tab[data-tool]").forEach(b => b.classList.remove("active"));
  renderMain();
}

async function initOrganizeTool() {
  if (!S.config || S.configLoadFailed) {
    try {
      S.config = await api("/api/config");
      S.configLoadFailed = false;
    } catch (e) { /* 读不到配置时保持上一次回填的值，避免把表单清空 */ }
  }
  fillOrgForm(S.config || {});
  loadOrgStyle(false);
  loadRegions(false);
  renderToolFolders();
  // 整理完成或自动入库后缓存会标过期；不能再无条件复用旧预览，
  // 否则默认删源时旧行还在，点「入库」只会报「源文件不存在」。
  if (S.orgPreviewData && !S.orgPreviewStale) renderOrganizePreview(S.orgPreviewData);
  else previewOrganize();
}

function initCueTool() {
  renderToolFolders();
  if (S.cueData) renderCueList(S.cueData);
  else scanCue();
}

// 结果按「源文件所在目录」分组：组织整理看 src，CUE 看 cue 文件本身。
function toolPathOf(it, name) {
  const p = name === "organize" ? (it.src || "") : (it.cue || "");
  const t = p.replace(/\\/g, "/");
  const i = t.lastIndexOf("/");
  return i > 0 ? t.slice(0, i) : t;
}

function toolFolderLabel(p) {
  const t = (p || "").replace(/\\/g, "/");
  return t.slice(t.lastIndexOf("/") + 1) || t || tr("待整理根目录");
}

function toolFilteredItems(data, name) {
  const items = (data && data.items) ? data.items : [];
  const folder = currentToolFolder(name);
  if (!folder) return items;
  return items.filter(it => toolPathOf(it, name) === folder);
}

// 每个工具各自记住选中的文件夹：切到另一个工具再切回来，筛选不会串。
function currentToolFolder(name) {
  const key = name || S.toolPage;
  return (S.toolFolders && S.toolFolders[key]) || "";
}

function setToolFolder(name, folder) {
  if (!S.toolFolders) S.toolFolders = { organize: "", cue: "" };
  S.toolFolders[name] = folder || "";
}

function renderToolFolders() {
  const box = $("#toolTree");
  if (!box) return;
  const name = S.toolPage;
  if (!name) { box.innerHTML = ""; return; }
  if (name === "intake") { renderIntakeList(); return; }
  const data = name === "organize" ? S.orgPreviewData : S.cueData;
  if (!data) {
    box.innerHTML = `<div class="empty">${name === "organize" ? tr("正在读取待整理目录…") : tr("正在扫描 .cue…")}</div>`;
    return;
  }
  if (data.failed) {
    box.innerHTML = `<div class="empty">${name === "organize"
      ? tr("读取失败：检查「整理设置」里的待整理目录与目标库路径。")
      : tr("扫描失败：检查待整理目录是否可读。")}</div>`;
    return;
  }
  const items = (data.items || []).filter(it => name === "organize" || !it.error);
  if (!items.length) {
    box.innerHTML = `<div class="empty">${tr("待整理目录里还没有可处理的内容。")}</div>`;
    return;
  }
  const counts = new Map();
  for (const it of items) {
    const k = toolPathOf(it, name);
    counts.set(k, (counts.get(k) || 0) + 1);
  }
  const folder = currentToolFolder(name);
  let html = `<button class="tool-folder${folder ? "" : " active"}" data-folder="">${tr("全部")}<span class="n">${items.length}</span></button>`;
  Array.from(counts.keys()).sort((a, b) => a.localeCompare(b, "zh")).forEach(k => {
    html += `<button class="tool-folder${folder === k ? " active" : ""}" data-folder="${esc(k)}" title="${esc(k)}">` +
      `${esc(toolFolderLabel(k))}<span class="n">${counts.get(k)}</span></button>`;
  });
  box.innerHTML = html;
}

let drawerScrollY = 0;
function setDrawerOpen(open) {
  const d = $("#drawer");
  if (!d) return;
  const wasOpen = !d.classList.contains("hidden");
  d.classList.toggle("hidden", !open);
  drawerOpen = open;
  // 抽屉关闭后停止「任务进行中」的按钮状态轮询和目录体检轮询。
  if (!open) {
    if (cacheBusyTimer) { clearTimeout(cacheBusyTimer); cacheBusyTimer = null; }
    stopDirProbeTimer();
  }
  document.documentElement.classList.toggle("drawer-open", open);
  document.body.classList.toggle("drawer-open", open);
  if (open && !wasOpen) {
    // 只给 body 加 overflow:hidden 时，桌面端右侧仍能拖动 html 的滚动条。
    // 固定 body 并记住原滚动位置，关闭时无跳动地恢复。
    drawerScrollY = window.scrollY || 0;
    document.body.style.top = `-${drawerScrollY}px`;
    // openDrawer 里的首次加载发生在抽屉真正打开之前，当时会被
    // drawerOpen=false 过滤掉；这里补一次，让进行中的体检继续轮询。
    // 只有当前停在「目录设置」页才需要请求，避免打开别的标签也多一次调用。
    if (cacheSectionVisible()) loadDirProbe();
    // 同理：封面缓存按钮的「任务进行中」轮询也要求 drawerOpen=true，
    // 首次打开时那次 loadCacheInfo 不会起轮询，这里必须重新拉一次，
    // 否则有扫描/下载在跑时按钮会一直卡在禁用态，直到切标签或重开抽屉。
    if (cacheSectionVisible()) loadCacheInfo();
  } else if (!open && wasOpen) {
    document.body.style.top = "";
    window.scrollTo(0, drawerScrollY);
  }
}

function closeDrawer() {
  setDrawerOpen(false);
}

/* 接口状态 / 体检 */
const SRC_STATE = {
  ok: { text: tr("正常"), cls: "ok" },
  empty: { text: tr("无结果"), cls: "warn" },
  degraded: { text: tr("被风控降级"), cls: "bad" },
  down: { text: tr("不可用"), cls: "bad" },
  warn: { text: tr("受限"), cls: "warn" },
  unknown: { text: tr("未检测"), cls: "" },
};

function renderSourceHealth(d) {
  const box = $("#srcHealth");
  if (!box) return;
  const list = (d && d.sources) || {};
  const names = Object.keys(list);
  if (!names.length) { box.innerHTML = `<span class="muted">${tr("尚未检测")}</span>`; return; }
  box.innerHTML = names.map(n => {
    const s = list[n] || {};
    const st = SRC_STATE[s.state] || SRC_STATE.unknown;
    const when = s.ts ? new Date(s.ts * 1000).toLocaleTimeString() : "";
    return `<div class="src-row">
      <span class="src-name">${esc(n)}</span>
      <span class="src-tag ${st.cls}">${st.text}</span>
      <span class="src-msg">${esc(trServer(s.message || ""))}</span>
      <span class="src-time">${esc(when)}</span>
    </div>`;
  }).join("");
}

async function loadSourceHealth(probe) {
  const box = $("#srcHealth");
  if (probe && box) box.innerHTML = `<span class="muted"><span class="spin"></span>${tr("正在请求三个源…")}</span>`;
  try {
    const d = await api("/api/sources" + (probe ? "?probe=1" : ""));
    renderSourceHealth(d);
    if (probe) {
      const sample = d.sample || {};
      toast(tr("体检完成：网易云 {netease} 条，QQ {qq} 条，QQ 歌词{status}", {
        netease: sample.netease || 0,
        qq: sample.qq || 0,
        status: sample.qq_lyric ? tr("正常") : tr("失败"),
      }));
    }
  } catch (e) {
    if (box) box.innerHTML = `<span class="muted">${tr("检测失败：{error}", { error: esc(e.message) })}</span>`;
  }
}

/* Cookie 保存状态：GET 不回显明文，只回传是否已保存 + 字符数 */
function renderCookieSaved() {
  const c = (S.config || {}).cookies || {};
  const set = c.set || {}, sizes = c.len || {};
  [["Netease", "netease", "MUSIC_U=...; __csrf=...; os=pc"],
   ["Qq", "qq", "uin=...; qm_keyst=...; qqmusic_key=..."]].forEach(([suffix, key, sample]) => {
    const badge = $("#ckSaved" + suffix);
    const input = $("#cfgCookie" + suffix);
    const btn = $("#ckClear" + suffix);
    const on = !!set[key + "_set"];
    const n = Number(sizes[key]) || 0;
    if (badge) {
      badge.className = "ck-saved " + (on ? "on" : "off");
      badge.textContent = on ? tr("✓ 已保存（{n} 字符，明文不回显）", { n }) : tr("未保存");
    }
    if (input) input.placeholder = on ? tr("留空 = 沿用已保存的 Cookie；粘贴新值可覆盖") : sample;
    if (btn) {
      btn.style.display = on ? "" : "none";
      btn.dataset.armed = "";
      btn.classList.remove("armed");
      btn.textContent = tr("清除已保存");
    }
  });
}

/* 失效的 Cookie 需要显式清除：留空保存是「保留」语义，清空输入框并不会删除 */
async function clearCookie(platform, suffix, btn) {
  if (btn && btn.dataset.armed !== "1") {
    btn.dataset.armed = "1";
    btn.classList.add("armed");
    btn.textContent = tr("再点一次确认清除");
    setTimeout(() => {
      if (!btn.isConnected) return;
      btn.dataset.armed = "";
      btn.classList.remove("armed");
      btn.textContent = tr("清除已保存");
    }, 4000);
    return;
  }
  const label = platform === "netease" ? tr("网易云") : tr("QQ 音乐");
  try {
    await api("/api/config", { method: "POST", body: JSON.stringify({ cookies: { clear: [platform] } }) });
  } catch (e) {
    toast(tr("清除失败：{error}", { error: e.message || "" }), "err");
    return;
  }
  // 提交已成功，回读失败不能再报「清除失败」——否则用户会以为没清掉而重复操作。
  let readbackErr = null;
  try { S.config = await api("/api/config"); } catch (e) { readbackErr = e; }
  const input = $("#cfgCookie" + suffix);
  if (input) input.value = "";
  renderCookieSaved();
  invalidateCookieState(suffix);
  toast(readbackErr
    ? tr("{label} Cookie 已清除，但回读配置失败，请刷新页面确认", { label })
    : tr("{label} Cookie 已清除，该平台将退回匿名访问", { label }), readbackErr ? "warn" : "ok");
}

/* Cookie 登录态检测 */
const COOKIE_STATE = {
  ok: { text: tr("有效"), cls: "ok" },
  bad: { text: tr("失效"), cls: "bad" },
  warn: { text: tr("受限"), cls: "warn" },
  unset: { text: tr("未填写"), cls: "warn" },
  unknown: { text: tr("未检测"), cls: "" },
};

function renderCookieState(suffix, d) {
  const box = $("#cookieState" + suffix);
  if (!box) return;
  if (!d) {
    box.innerHTML = `<span class="muted">${tr("未检测")}</span>`;
    return;
  }
  const st = COOKIE_STATE[d.state] || COOKIE_STATE.unknown;
  const when = d.ts ? new Date(d.ts * 1000).toLocaleTimeString() : "";
  box.innerHTML = `<span class="src-tag ${st.cls}">${st.text}</span>` +
    `<span class="src-msg">${esc(trServer(d.message || ""))}</span>` +
    (when ? `<span class="src-time">${esc(when)}</span>` : "");
}

let cookieCheckTimer = 0;
let cookieCheckSeq = 0;

function invalidateCookieState(suffix) {
  cookieCheckSeq++;
  clearTimeout(cookieCheckTimer);
  renderCookieState(suffix, null);
}

function scheduleCookieCheck() {
  clearTimeout(cookieCheckTimer);
  cookieCheckTimer = setTimeout(checkCookies, 500);
}

async function checkCookies() {
  clearTimeout(cookieCheckTimer);
  const seq = ++cookieCheckSeq;
  const net = $("#cfgCookieNetease").value.trim();
  const qq = $("#cfgCookieQq").value.trim();
  const payload = {};
  // 输入框为空时不要传空串：后端会沿用 config.json 里已保存的 Cookie。
  // 保存后输入框不回显明文，若把空串传过去，检测会误报「未填写」，
  // 让人误以为 Cookie 没保存上。只有粘贴了新值才用它做临时检测。
  if (net) payload.netease = net;
  if (qq) payload.qq = qq;
  ["Netease", "Qq"].forEach(k => {
    const box = $("#cookieState" + k);
    if (box) box.innerHTML = `<span class="muted"><span class="spin"></span>${tr("正在检测登录态…")}</span>`;
  });
  try {
    const d = await api("/api/cookie/check", {
      method: "POST", body: JSON.stringify(payload)
    });
    if (seq !== cookieCheckSeq) return;
    renderCookieState("Netease", d.netease);
    renderCookieState("Qq", d.qq);
  } catch (e) {
    if (seq !== cookieCheckSeq) return;
    ["Netease", "Qq"].forEach(k => {
      const box = $("#cookieState" + k);
      if (box) box.innerHTML = `<span class="src-tag bad">${tr("失败")}</span><span class="src-msg">${esc(e.message)}</span>`;
    });
  }
}


/* 网络诊断：DNS / TCP / TLS / HTTP 分层结果 */
function renderNet(d) {
  const box = $("#netResult");
  if (!box) return;
  const rows = d.rows || [];
  const cell = (o, okText) => {
    if (!o) return '<span class="muted">—</span>';
    return o.ok ? `<span class="ok">${okText} ${o.ms}ms</span>` : `<span class="bad">${esc((o.err || tr("失败")).slice(0, 46))}</span>`;
  };
  box.innerHTML = `<div class="hint" style="margin-bottom:10px">${esc(d.verdict || "")}</div>
    <table class="net-table"><thead><tr>
      <th>${tr("域名")}</th><th>IPv4</th><th>TCP4</th><th>TLS4</th><th>TCP6</th><th>HTTPS</th>
    </tr></thead><tbody>${rows.map(r => `<tr>
      <td>${esc(r.host)}</td>
      <td class="muted">${esc((r.ipv4 || []).join(", ").slice(0, 40))}</td>
      <td>${cell(r.tcp4, tr("通"))}</td>
      <td>${cell(r.tls4, tr("握手"))}</td>
      <td>${cell(r.tcp6, tr("通"))}</td>
      <td>${cell(r.http, "HTTP")}</td>
    </tr>`).join("")}</tbody></table>`;
}

async function runNetprobe() {
  const box = $("#netResult");
  if (box) box.innerHTML = `<span class="muted"><span class="spin"></span>${tr("正在分层探测各域名（最多约 20 秒）…")}</span>`;
  try {
    const d = await api("/api/netprobe");
    renderNet(d);
  } catch (e) {
    if (box) box.innerHTML = `<span class="muted">${tr("诊断失败：{error}", { error: esc(e.message) })}</span>`;
  }
}

async function lookupArtistAliases() {
  const btn = $("#btnArtistLookup");
  const info = $("#artistLookupInfo");
  if (!btn || !info) return;
  btn.disabled = true;
  btn.textContent = tr("查询中…");
  info.innerHTML = `<span class="muted">${tr("正在逐个查询网易云歌手搜索，歌手多时需要一会儿…")}</span>`;
  try {
    // 联网查询最多 120 秒，改为后台任务避免网关 504；结果从 job.summary 取回。
    const d = await runQueryJob(api("/api/artist-aliases/suggest", { method: "POST", body: "{}" }), tr("联网查询歌手别名"));
    if (d.__error__) throw new Error(d.__error__);
    const box = $("#cfgArtistAliases");
    const existing = new Set(box.value.split("\n").map(s => s.trim()).filter(Boolean));
    const add = [];
    (d.groups || []).forEach(g => (g.lines || []).forEach(line => {
      if (!existing.has(line)) { existing.add(line); add.push(line); }
    }));
    if (add.length) {
      box.value = (box.value.trim() ? box.value.trim() + "\n" : "") + add.join("\n");
    }
    const extra = d.truncated ? tr("；另有 {n} 位歌手未查询，可分批处理", { n: d.truncated }) : "";
    const firstErr = apiErrTexts(d, 1)[0] || "";
    const errText = firstErr ? tr("；首个错误：{error}", { error: firstErr }) : "";
    const note = trApiItem({ error_code: d.note_code, error_params: d.note_params, error: d.note });
    info.innerHTML = `<span class="${add.length ? "ok" : "muted"}">${esc(note)}${extra}${esc(errText)}。${add.length ? tr("已填入 {n} 条别名草稿，确认无误后点「保存设置」，再重新扫描音乐库。", { n: add.length }) : tr("没有新的可确定别名。")}</span>`;
  } catch (e) {
    info.innerHTML = `<span class="bad">${tr("查询失败：{error}", { error: esc(e.message) })}</span><br><button class="btn small ghost" id="aliasRetry">${tr("重试查询")}</button>`;
    const retry = $("#aliasRetry");
    if (retry) retry.addEventListener("click", lookupArtistAliases);
  } finally {
    btn.disabled = false;
    btn.textContent = tr("开始查询");
  }
}

/* ---------------- CUE 处理：整轨 → 分轨；一轨一文件 → 补标签 + 改名 ----------------
 * 单 FILE 的 cue 是整轨，按时间点摊开；
 * 多 FILE 的 cue（一轨一个文件）本来就分好了，只按 cue 补标签、改名，文件留在原地，
 * 之后统一走「预览整理」按标签入库。
 */
async function scanCue() {
  const body = $("#cueBody");
  const btn = $("#btnCueScan");
  S.cueData = null;
  renderToolFolders();
  if (body) body.innerHTML = `<div class="hint">${tr("正在扫描待整理目录里的 cue…")}</div>`;
  if (btn) { btn.disabled = true; btn.textContent = tr("扫描中…"); }
  try {
    const d = await api("/api/cue/list");
    renderCueList(d);
  } catch (e) {
    if (body) body.innerHTML = `<div class="hint" style="color:#b03030">${esc(e.message || tr("扫描失败"))}</div>`;
    S.cueData = { items: [], failed: true };
    renderToolFolders();
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("扫描待整理目录"); }
  }
}

function renderCueList(d) {
  const body = $("#cueBody");
  if (!body) return;
  S.cueData = d;
  const all = d.items || [];
  renderToolFolders();
  const items = toolFilteredItems(d, "cue");
  if (!all.length) {
    body.innerHTML = tr("待整理目录里没有 .cue。把「整轨音频 + 同名 cue」放进待整理目录后再扫描。");
    return;
  }
  if (!items.length) {
    body.innerHTML = tr("这个文件夹里没有可处理的 .cue。");
    return;
  }
  let html = '';
  for (const it of items) {
    if (it.error) {
      html += `<div class="hint" style="color:#a8720a">⚠ ${esc(it.name)}：${esc(trApiItem(it))}</div>`;
      continue;
    }
    if (it.mode === "tag") {
      // 一轨一个文件：不分割，补标签 + 改名，原地不动。
      html += `<div class="hint" style="margin-top:8px">${esc(it.name)} · ${esc(it.album || "")}` +
        `${it.artist ? " / " + esc(it.artist) : ""} · <b>${it.tracks}</b> ${tr("轨")} · ` +
        `<span style="color:#2f6b2f">${tr("一轨一个文件，不需要分割")}</span></div>` +
        `<div style="display:flex;gap:8px;align-items:center;margin:4px 0 0">` +
        `<button class="mini" data-cuetag="${esc(it.cue)}">${tr("补标签 + 改名")}</button>` +
        `<span class="hint org-res"></span></div>`;
      continue;
    }
    const audio = (it.audio || "").replace(/\\/g, "/").split("/").pop();
    html += `<div class="hint" style="margin-top:8px">${esc(it.name)} · ${esc(it.album || "")}` +
      `${it.artist ? " / " + esc(it.artist) : ""} · <b>${it.tracks}</b> ${tr("轨")} · ${tr("整轨 {audio}", { audio: esc(audio) })}</div>` +
      `<div style="display:flex;gap:8px;align-items:center;margin:4px 0 0">` +
      `<input class="org-dst cue-out" spellcheck="false" style="flex:1" value="${esc(it.out_dir || "")}" title="${tr("输出目录")}">` +
      `<button class="mini" data-cuesplit="${esc(it.cue)}" data-cueaudio="${esc(it.audio)}">${tr("分割")}</button>` +
      `<span class="hint org-res"></span></div>`;
  }
  body.innerHTML = html;
}

async function tagCue(btn) {
  const cue = btn.getAttribute("data-cuetag");
  const row = btn.parentElement;
  const res = row ? row.querySelector(".org-res") : null;
  btn.disabled = true;
  btn.textContent = tr("处理中…");
  if (res) res.textContent = tr("正在按 cue 写标签并改名，进度看顶部任务条");
  try {
    const r = await api("/api/cue/tag", {
      method: "POST",
      body: JSON.stringify({ cue }),
    });
    if (res) res.textContent = tr("已开始，文件留在原目录，补完去点「预览整理」入库");
    watchJob(r.job, false, (j) => {
      // 失败/取消不再说「结束，去入库」：那会引导用户去整理一批没写好标签的文件。
      if (res) res.textContent = j.status === "done"
        ? tr("补标签 + 改名结束：去点「预览整理」按标签入库")
        : jobFailText(j, tr("补标签 + 改名"));
      scanCue();
    });
  } catch (e) {
    btn.disabled = false;
    btn.textContent = tr("补标签 + 改名");
    if (res) res.textContent = e.message || tr("处理失败");
  }
}

async function splitCue(btn, resume) {
  const cue = btn.getAttribute("data-cuesplit");
  const audio = btn.getAttribute("data-cueaudio");
  const row = btn.parentElement;
  const input = row ? row.querySelector(".cue-out") : null;
  const res = row ? row.querySelector(".org-res") : null;
  const out = input ? input.value.trim() : "";
  btn.disabled = true;
  btn.textContent = resume ? tr("续切中…") : tr("分割中…");
  if (res) res.textContent = resume ? tr("正在续切，已存在的同名分轨会跳过") : tr("正在切分，进度看顶部任务条");
  try {
    const r = await api("/api/cue/split", {
      method: "POST",
      body: JSON.stringify({ cue, audio, out_dir: out, resume: !!resume }),
    });
    if (res) res.textContent = tr("已开始，切完会在待整理目录里出现分轨文件");
    watchJob(r.job, false, (j) => {
      // 上次切到一半中断时，输出目录里会留下同名分轨；切分任务会带
      // cue_target_exists 错误码结束，这里给一次「续切」机会。
      if (!resume && j.status === "error" && String(j.message_code || "") === "cue_target_exists") {
        if (res) res.textContent = tr("目录里已有上次切出的分轨");
        btn.disabled = false;
        btn.textContent = tr("分割");
        if (window.confirm(tr("目录里已有上次切出的分轨，是否续切？已存在的同名文件会跳过，只补没切完的。"))) {
          return splitCue(btn, true);
        }
        if (res) res.textContent = tr("已取消：目录里已有同名分轨（可用续切跳过它们）");
        scanCue();
        return;
      }
      if (res) res.textContent = j.status === "done"
        ? tr("切分结束：去点「预览整理」按标签入库")
        : jobFailText(j, resume ? tr("续切") : tr("切分")) + tr("（残缺分轨可先清掉再重切）");
      scanCue();
    });
  } catch (e) {
    const msg = e && e.message ? e.message : "";
    // 同步预检失败时同样按错误码判断，不依赖中文文案。
    if (!resume && e && e.code === "cue_target_exists") {
      btn.disabled = false;
      btn.textContent = tr("分割");
      if (window.confirm(tr("目录里已有上次切出的分轨，是否续切？已存在的同名文件会跳过，只补没切完的。"))) {
        return splitCue(btn, true);
      }
      if (res) res.textContent = tr("已取消：目录里已有同名分轨（可用续切跳过它们）");
      return;
    }
    btn.disabled = false;
    btn.textContent = tr("分割");
    if (res) res.textContent = msg || tr("分割失败");
  }
}

/* ---------------- 自动整理：只读预览 ----------------
 * 这一步只把「待整理」目录里的文件算成目标路径，不落任何改动。
 * 结果直接铺在设置抽屉里，不弹窗——需要逐行核对规则时，表格比弹窗好用。
 */
/* 整理表单快照：预览、执行、保存共用同一份取值。
   以前预览/执行都只读已保存配置，用户改完目录/模板没点保存就直接预览，看到的是旧配置算的路径，
   只有「删除源文件」来自当前表单，很容易按旧目录搬文件。 */
function orgFormSnapshot() {
  const v = (id, def = "") => { const el = $("#" + id); return el && typeof el.value === "string" ? el.value : def; };
  const c = (id, def) => { const el = $("#" + id); return el ? !!el.checked : def; };
  const cat = orgCategoryTablePayload();
  return {
    inbox: v("cfgOrgInbox").trim(),
    root: v("cfgOrgRoot").trim(),
    template: v("cfgOrgTemplate").trim(),
    overwrite: v("cfgOrgOverwrite", "quality") || "quality",
    delete_source: c("cfgOrgDeleteSource", true),
    reuse_album_dir: c("cfgOrgReuseAlbum", true),
    auto_ingest: c("cfgOrgAutoIngest", false),
    auto_ingest_delay: Math.min(3600, Math.max(30, Number(v("cfgOrgAutoDelay", "120")) || 120)),
    verify_integrity: c("cfgOrgVerifyIntegrity", true),
    ffmpeg_path: v("cfgOrgFfmpegPath").trim(),
    categories: cat.categories,
    // 与保存时同一套取值：预览/执行看到的就是表格当前的样子。
    regions: orgRegionsPayload(),
  };
}

/* 任务失败/取消时的统一文案：别把失败收尾成「结束了，去下一步」。 */
function jobFailText(j, what) {
  const st = (j && j.status) || "error";
  if (st === "cancelled") return tr("{what}已取消，未完成的文件保持原样", { what });
  const err = ((j && j.logs) || []).filter(l => (l.level || l.l) === "error").pop();
  const detail = err ? (err.m || err.message || err.msg || "") : "";
  const base = tr("{what}失败", { what });
  return base + (detail ? tr("：{detail}", { detail }) : tr("（详见任务日志）"));
}

// 预览过期只提示，不立刻重算：用户可能正在改路径/标签，直接重绘会吞掉输入。
let orgPreviewSeq = 0;      // 只让最后一次预览请求生效
let orgStaleMarkSeq = 0;    // 预览在途时被标过期的次数
function orgMarkPreviewStale() {
  // 即使当前还没有预览结果，也要记一次：预览请求可能正好在途，
  // 返回后要靠这个序号判断“计算期间目录变过”，不能再把结果当最新。
  orgStaleMarkSeq++;
  if (!S.orgPreviewData) return;
  S.orgPreviewStale = true;
  const bar = $("#orgPreviewStale");
  if (bar) bar.classList.remove("hidden");
}
function orgClearPreviewStale() {
  S.orgPreviewStale = false;
  const bar = $("#orgPreviewStale");
  if (bar) bar.classList.add("hidden");
}

async function previewOrganize() {
  const body = $("#orgPreviewBody");
  const btn = $("#btnOrgPreview");
  const seq = ++orgPreviewSeq;
  const staleSeq = orgStaleMarkSeq;
  orgClearPreviewStale();
  if (body) body.innerHTML = `<div class="hint">${tr("正在计算目标路径…")}</div>`;
  if (btn) { btn.disabled = true; btn.textContent = tr("计算中…"); }
  try {
    const d = await api("/api/organize/preview", {
      method: "POST",
      body: JSON.stringify({ organize: orgFormSnapshot() }),
    });
    // 用户连点两次或切换参数时，旧请求回来不要覆盖新结果。
    if (seq !== orgPreviewSeq) return;
    S.orgPreviewData = d;
    // 计算期间自动入库可能已经搬走文件；那时不能把“过期”横幅关掉，
    // 否则这份刚算出来的列表会被当成最新结果。
    if (staleSeq === orgStaleMarkSeq) orgClearPreviewStale();
    else orgMarkPreviewStale();
    renderToolFolders();
    renderOrganizePreview(d);
  } catch (e) {
    if (seq !== orgPreviewSeq) return;
    if (body) body.innerHTML = `<div class="hint" style="color:#b03030">${esc(e.message || tr("预览失败"))}</div>`;
    S.orgPreviewData = { items: [], failed: true };
    renderToolFolders();
  } finally {
    if (seq === orgPreviewSeq && btn) { btn.disabled = false; btn.textContent = tr("预览整理"); }
  }
}

function orgBadge(it) {
  // 缺标签的路径会落到「未知艺人 / 未知专辑」目录，先于冲突判定：
  // 否则「同名已存在」会盖掉真正的原因，看起来像只是撞了重名文件。
  if (it.blocked) {
    return `<span class="org-badge bad" title="${tr("先点「改标签」补齐缺失项")}">${tr("需先修正 · 不入库")}</span>`;
  }
  if (it.conflict === "exists") {
    if (it.verdict === "replace") return `<span class="org-badge ok">${tr("建议覆盖 · 未开放")}</span>`;
    if (it.verdict === "skip_unknown") return `<span class="org-badge warn">${tr("跳过 · 目标音质未知")}</span>`;
    if (it.verdict === "skip_lower") return `<span class="org-badge warn">${tr("跳过 · 已有更好版本")}</span>`;
    if (it.verdict === "skip") return `<span class="org-badge warn">${tr("跳过 · 不覆盖")}</span>`;
    return `<span class="org-badge warn">${tr("同名已存在")}</span>`;
  }
  if (it.conflict === "dup") return `<span class="org-badge bad">${tr("批内重复")}</span>`;
  if (it.conflict === "unknown") return `<span class="org-badge bad">${tr("需先修正 · 不入库")}</span>`;
  if (it.warn) {
    const why = (it.notes || []).join("；");
    return `<span class="org-badge warn" title="${esc(why)}">${tr("可入库 · 有小瑕疵")}</span>`;
  }
  return `<span class="org-badge ok">${tr("可入库")}</span>`;
}

// 顶部统计文案：单独成函数，手动入库后只换这一行，不用重绘整张表（别的行可能已改过路径）。
function orgPreviewMeta(d, shown) {
  const s = (d && d.summary) || {};
  const n = s.inbox_total == null ? shown : s.inbox_total;
  return `<div class="hint" id="orgPreviewMeta" style="font-size:12.5px">${tr("待整理目录共 {n} 首音频：可直接入库 {ready}，能入库但有小瑕疵 {warned}，需先修正不入库 {uncertain}，同名冲突 {conflicts}（本次一律跳过）。这是预览，没有改动任何文件。", {
    n,
    ready: s.ready || 0,
    warned: s.warned || 0,
    uncertain: s.uncertain || 0,
    conflicts: s.conflicts || 0,
  })}</div>`;
}

// 手动入库成功后同步本页状态：从预览数据里去掉这一条，并按后端同一套口径
// 重算数字。否则切左侧文件夹时会用旧数据把已入库的行画回来（看着像没入库）。
function orgDropItem(src, deletedSource) {
  const d = S.orgPreviewData;
  if (!d || !Array.isArray(d.items)) return;
  d.items = d.items.filter(x => x.src !== src);
  const s = d.summary || (d.summary = {});
  let ready = 0, warned = 0, uncertain = 0, conflicts = 0;
  for (const it of d.items) {
    if (it.conflict === "unknown") uncertain++;
    else if (it.conflict === "exists" || it.conflict === "dup") conflicts++;
    else if ((it.notes || []).length || it.dir_hint) warned++;
    else ready++;
  }
  s.total = d.items.length;
  s.ready = ready; s.warned = warned; s.uncertain = uncertain; s.conflicts = conflicts;
  // 只有真的删了源文件，待整理目录里的总数才少一首；保留源文件时它下次还会出现。
  if (deletedSource && s.inbox_total != null) s.inbox_total = Math.max(0, s.inbox_total - 1);
  const meta = $("#orgPreviewMeta");
  if (meta) meta.outerHTML = orgPreviewMeta(d, toolFilteredItems(d, "organize").length);
}

// 待整理按「目标专辑目录」分组：同一张专辑的文件一次入库，不用逐首点。
function orgAlbumKey(it) {
  const dir = (it.dir || "").replace(/\\/g, "/");
  if (dir) return dir;
  const dst = (it.dst || "").replace(/\\/g, "/");
  const cut = dst.lastIndexOf("/");
  return cut > 0 ? dst.slice(0, cut) : tr("（未识别目录）");
}

function orgAlbumLabel(it) {
  if (it.album) return it.album;
  const dir = orgAlbumKey(it).replace(/\\/g, "/");
  const name = dir.split("/").filter(Boolean).pop();
  return name || tr("（未识别目录）");
}

// 只自动/批量处理「目标路径可算、不会覆盖同名」的行；缺标签和冲突留给人工。
function orgCanPlace(it) {
  if (it.blocked || it.conflict === "unknown" || it.conflict === "dup" || it.conflict === "exists") return false;
  return true;
}

function renderOrganizePreview(d) {
  const body = $("#orgPreviewBody");
  if (!body) return;
  S.orgPreviewData = d;
  const all = d.items || [];
  const items = toolFilteredItems(d, "organize");
  const s = d.summary || {};
  const root = (d.root || "").replace(/\\/g, "/");
  const rel = (p) => {
    let t = (p || "").replace(/\\/g, "/");
    if (root && t.startsWith(root + "/")) t = t.slice(root.length + 1);
    return t;
  };
  const name = (p) => {
    const t = (p || "").replace(/\\/g, "/");
    return t.slice(t.lastIndexOf("/") + 1);
  };
  let html = orgPreviewMeta(d, items.length);
  for (const w of (d.warnings || [])) {
    html += `<div class="hint" style="color:#a8720a">⚠ ${esc(w)}</div>`;
  }
  const folder = currentToolFolder("organize");
  if (folder) {
    html += `<div class="hint" style="font-size:12.5px">${tr("当前文件夹：{folder} · {n} 首", { folder: esc(toolFolderLabel(folder)), n: items.length })}</div>`;
  }
  if (!all.length) {
    body.innerHTML = html + `<div class="hint">${tr("待整理目录里没有可整理的音频文件。")}</div>`;
    return;
  }
  if (!items.length) {
    body.innerHTML = html + `<div class="hint">${tr("这个文件夹里没有可整理的音频。")}</div>`;
    return;
  }
  html += `<table class="org-table"><thead><tr><th style="width:20%">${tr("源文件")}</th><th>${tr("目标路径（可改）")}</th><th style="width:13%">${tr("判定")}</th><th style="width:15%">${tr("操作")}</th></tr></thead><tbody>`;
  // 按专辑分组：组头一行显示整张统计与「整张入库」，下面仍是可逐条改的明细。
  const shown = items.slice(0, 200);
  const groups = [];
  const groupIndex = new Map();
  for (const it of shown) {
    const key = orgAlbumKey(it);
    let g = groupIndex.get(key);
    if (!g) {
      g = { key, label: orgAlbumLabel(it), items: [], ok: 0, skip: 0 };
      groupIndex.set(key, g);
      groups.push(g);
    }
    g.items.push(it);
    if (orgCanPlace(it)) g.ok++; else g.skip++;
  }
  for (const g of groups) {
    html += `<tr class="org-album-row"><td colspan="4" style="background:rgba(127,127,127,.07);padding:8px 10px">`
      + `<b>${esc(g.label)}</b> <span class="hint" style="font-size:12px">${tr("共 {n} 首 · 可入库 {ok}", { n: g.items.length, ok: g.ok })}${g.skip ? tr(" · 跳过 {n}", { n: g.skip }) : ""}</span>`
      + `<button class="mini" style="margin-left:10px" data-orgalbum="${esc(g.key)}" data-orgalbumname="${esc(g.label)}"${g.ok ? "" : " disabled"}>${tr("整张入库")}</button>`
      + (g.items.length > 1
        ? `<button class="mini" style="margin-left:6px" data-orgalbumtag="${esc(g.key)}" data-orgalbumtaglabel="${esc(g.label)}">${tr("批量改标签")}</button>`
        : "")
      + `</td></tr>`;
    for (const it of g.items) {
      // 冲突原因和标签缺项是两件事，都要显示：以前 reason 把 notes 顶掉，
      // 撞了同名文件的行就看不到「标签缺专辑/艺人/标题」。
      const notes = (it.notes || []).length ? (it.notes || []).join("；") : "";
      const noteText = [it.reason, notes].filter(Boolean).join("；");
      const note = noteText
        ? `<div class="hint" style="font-size:11.5px;margin-top:2px">${esc(noteText)}</div>`
        : "";
      // 目录重名比文件重名更隐蔽：库里同一张专辑已经有目录，模板只是年份写法不同，
      // 整理完就变成两个目录。这里必须显式提示，不能靠用户自己发现。
      const hint = it.dir_hint ? `<div class="hint" style="font-size:11.5px;margin-top:2px;color:#a8720a">⚠ ${esc(it.dir_hint)}</div>` : "";
      // 复用了库里已有目录：这是「好事」，但用户得知道文件没进按模板算出的新目录。
      const reuse = it.reused
        ? `<div class="hint" style="font-size:11.5px;margin-top:2px;color:#2f7a3e">${tr("已复用库里已有目录「{dir}」", { dir: esc(it.reused) })}</div>`
        : "";
      // 随行文件：歌词与封面会跟着一起进库。提前写出来，免得入完发现「怎么没有封面」。
      const side = (it.lyric || it.cover)
        ? `<div class="hint" style="font-size:11.5px;margin-top:2px;color:#3a6ba5">${tr("随行：{list}", {
          list: [it.lyric ? tr("歌词 {name}", { name: it.lyric }) : "", it.cover ? tr("封面 {name}", { name: it.cover }) : ""].filter(Boolean).map(esc).join(" · "),
        })}</div>`
        : "";
      // 手动入库：路径是输入框，人可以直接改（比如标签算出来的专辑名不对，
      // 但你知道该放哪）。改完点「入库」按你给的路径走，服务端还会再校验一次。
      // blocked 优先于冲突：缺标题/专辑/艺人会落到「未知…」目录，哪怕目标正好
      // 撞了同名文件也不给入库入口，只留「改标签」。
      const blocked = !!it.blocked || it.conflict === "unknown" || it.conflict === "dup";
      const exists = it.conflict === "exists";
      const btn = blocked
        ? `<button class="mini" disabled title="${tr("先点左侧「改标签」补齐缺失项")}">${tr("需先修正")}</button>`
        : `<button class="mini" data-orgsrc="${esc(it.src)}" data-orgov="${exists ? 1 : 0}">${exists ? tr("覆盖入库") : tr("入库")}</button>`;
      html += `<tr><td>${esc(name(it.src))}</td>`
        + `<td><input class="org-dst" spellcheck="false" value="${esc(it.dst)}"${blocked ? " readonly" : ""}>${side}${note}${hint}${reuse}<div class="hint org-res"></div></td>`
        + `<td>${orgBadge(it)}</td><td class="org-ops">`
        + `<button class="mini" data-orgtag="${esc(it.src)}">${tr("改标签")}</button>${btn}</td></tr>`;
    }
  }
  html += '</tbody></table>';
  if (items.length > 200) html += `<div class="hint">${tr("表格只显示前 200 首，本次共 {n} 首。", { n: items.length })}</div>`;
  if (s.truncated) html += `<div class="hint">${tr("待整理目录里的文件超过预览上限，只算了一部分。")}</div>`;
  body.innerHTML = html;
}


/* 待整理目录里的文件还不在库里，走不了库内批量改标签；
 * 这里直接写源文件的标签，保存后自动重新预览，目标路径按新标签重算。 */
function openOrgTagEditor(src) {
  const it = ((S.orgPreviewData && S.orgPreviewData.items) || []).find(x => x.src === src);
  if (!it) {
    toast(tr("这条预览已经过期，请重新预览后再改"), "warn");
    return;
  }
  const val = (x) => esc(x == null ? "" : String(x));
  const base = it.src.replace(/\\/g, "/").split("/").pop() || it.src;
  showModal(tr("修改标签"), base, `
    <div class="hint">${tr("只改这个文件的标签，不动它当前的位置；保存后会自动重新预览，目标路径按新标签重算。框里的值可能是自动推断出来的（文件名、目录名、专辑艺人），确认无误可直接采用。")}</div>
    <div class="tag-form">
      <label class="vfield wide"><span class="vlabel">${tr("标题")}</span><input id="orgTagTitle" type="text" value="${val(it.title)}"></label>
      <label class="vfield"><span class="vlabel">${tr("演唱者")}</span><input id="orgTagArtist" type="text" value="${val(it.artist)}"></label>
      <label class="vfield"><span class="vlabel">${tr("专辑艺人")}</span><input id="orgTagAlbumArtist" type="text" value="${val(it.album_artist || it.artist)}"></label>
      <label class="vfield wide"><span class="vlabel">${tr("专辑")}</span><input id="orgTagAlbum" type="text" value="${val(it.album)}"></label>
      <label class="vfield"><span class="vlabel">${tr("年份")}</span><input id="orgTagYear" type="text" placeholder="${tr("如 2004，留空清除")}" value="${val(it.year)}"></label>
      <label class="vfield"><span class="vlabel">${tr("音轨号")}</span><input id="orgTagTrack" type="text" placeholder="${tr("如 03，留空清除")}" value="${val(it.track)}"></label>
      <label class="vfield"><span class="vlabel">${tr("碟号")}</span><input id="orgTagDisc" type="text" placeholder="${tr("如 1，留空清除")}" value="${val(it.disc)}"></label>
    </div>`,
  `<button class="btn ghost" id="orgTagCancel">${tr("取消")}</button><button class="btn primary" id="orgTagSave">${tr("保存标签")}</button>`);
  $("#orgTagCancel").addEventListener("click", hideModal);
  $("#orgTagSave").addEventListener("click", async () => {
    const btn = $("#orgTagSave");
    btn.disabled = true;
    const body = {
      src: it.src,
      title: $("#orgTagTitle").value.trim(),
      artist: $("#orgTagArtist").value.trim(),
      album_artist: $("#orgTagAlbumArtist").value.trim(),
      album: $("#orgTagAlbum").value.trim(),
      year: $("#orgTagYear").value.trim(),
      track: $("#orgTagTrack").value.trim(),
      disc: $("#orgTagDisc").value.trim(),
    };
    try {
      await api("/api/organize/tags", { method: "POST", body: JSON.stringify(body) });
      hideModal();
      toast(tr("标签已保存，正在按新标签重新预览"));
      previewOrganize();
    } catch (e) {
      btn.disabled = false;
      toast(e.message || tr("保存标签失败"), "err");
    }
  });
}

/* 同一张专辑批量改公共标签：专辑名、专辑艺人、年份、碟号等一次写进整组。
 * 标题和音轨号是每首独立的，不在这里批量覆盖；需要时仍用行内「改标签」。
 * 留空的字段表示不改，避免把合辑里不同的演唱者强行统一。 */
function openOrgAlbumTagEditor(key, label) {
  const all = ((S.orgPreviewData && S.orgPreviewData.items) || []).filter(it => orgAlbumKey(it) === key);
  if (!all.length) {
    toast(tr("这组预览已经过期，请重新预览后再改"), "warn");
    return;
  }
  const first = all[0] || {};
  const val = (x) => esc(x == null ? "" : String(x));
  let coverData = "";
  showModal(tr("批量修改标签"), tr("{label} · {n} 首", { label, n: all.length }), `
    <div class="hint">${tr("下面填了值的字段会写入这组全部 {n} 首；留空表示保持每首原样。同一张专辑的艺术家、专辑艺术家、专辑名和图片通常一致，可以在这里一次改好；标题和音轨号仍按每首保留。", { n: all.length })}</div>
    <div class="tag-form">
      <label class="vfield"><span class="vlabel">${tr("艺术家")}</span><input id="orgBatchArtist" type="text" placeholder="${val(first.artist)}"></label>
      <label class="vfield"><span class="vlabel">${tr("专辑艺术家")}</span><input id="orgBatchAlbumArtist" type="text" placeholder="${val(first.album_artist || first.artist)}"></label>
      <label class="vfield wide"><span class="vlabel">${tr("专辑名")}</span><input id="orgBatchAlbum" type="text" placeholder="${val(first.album)}"></label>
      <label class="vfield"><span class="vlabel">${tr("年份")}</span><input id="orgBatchYear" type="text" placeholder="${tr("如 {year}，留空不改", { year: val(first.year || 2024) })}"></label>
      <label class="vfield"><span class="vlabel">${tr("碟号")}</span><input id="orgBatchDisc" type="text" placeholder="${tr("如 {disc}，留空不改", { disc: val(first.disc || 1) })}"></label>
      <label class="vfield"><span class="vlabel">${tr("流派")}</span><input id="orgBatchGenre" type="text" placeholder="${tr("留空不改")}"></label>
      <label class="vfield wide"><span class="vlabel">${tr("专辑图片")}</span><input id="orgBatchCover" type="file" accept="image/*"><span id="orgBatchCoverName" class="hint" style="font-size:12px"></span></label>
    </div>
    <img id="orgBatchCoverPreview" alt="${tr("新封面预览")}" style="display:none;max-width:140px;max-height:140px;margin-top:8px;border-radius:6px">
    <div class="hint" style="margin-top:8px">${tr("保存后会直接改写这些源文件的标签和封面，然后自动重新预览；目标路径按新标签重算。不选封面就保持每首原封面。")}</div>`,
  `<button class="btn ghost" id="orgBatchTagCancel">${tr("取消")}</button><button class="btn primary" id="orgBatchTagSave">${tr("保存到整组")}</button>`);
  $("#orgBatchTagCancel").addEventListener("click", hideModal);
  $("#orgBatchCover").addEventListener("change", () => {
    const f = $("#orgBatchCover").files[0];
    const p = $("#orgBatchCoverPreview");
    const name = $("#orgBatchCoverName");
    coverData = "";
    if (p) { p.style.display = "none"; p.removeAttribute("src"); }
    if (name) name.textContent = "";
    if (!f) return;
    if (!f.type || !f.type.startsWith("image/")) {
      toast(tr("请选择图片文件"), "warn");
      $("#orgBatchCover").value = "";
      return;
    }
    if (f.size > 12 * 1024 * 1024) {
      toast(tr("封面原图不能超过 12 MB"), "warn");
      $("#orgBatchCover").value = "";
      return;
    }
    const fr = new FileReader();
    fr.onload = () => {
      coverData = String(fr.result || "");
      if (p) { p.src = coverData; p.style.display = "block"; }
      if (name) name.textContent = f.name;
    };
    fr.onerror = () => toast(tr("读取封面图片失败"), "err");
    fr.readAsDataURL(f);
  });
  $("#orgBatchTagSave").addEventListener("click", async () => {
    const btn = $("#orgBatchTagSave");
    const fields = {
      artist: $("#orgBatchArtist").value.trim(),
      album_artist: $("#orgBatchAlbumArtist").value.trim(),
      album: $("#orgBatchAlbum").value.trim(),
      year: $("#orgBatchYear").value.trim(),
      disc: $("#orgBatchDisc").value.trim(),
      genre: $("#orgBatchGenre").value.trim(),
    };
    const body = { srcs: all.map(it => it.src) };
    let n = 0;
    for (const [k, v] of Object.entries(fields)) {
      if (v) { body[k] = v; n++; }
    }
    if (!n) {
      if (!coverData) {
        toast(tr("所有字段都是空的：至少填一项标签或选一张封面"), "warn");
        return;
      }
    }
    if (coverData) body.cover_data = coverData;
    btn.disabled = true;
    try {
      const d = await api("/api/organize/tags/batch", { method: "POST", body: JSON.stringify(body) });
      const updated = (d && d.updated) || 0;
      const failed = (d && d.failed) || 0;
      if (!updated) {
        const why = apiErrTexts(d, 3).join("；") || tr("没有文件写入成功");
        toast(tr("批量改标签失败：{why}", { why }), "err");
        btn.disabled = false;
        return;
      }
      hideModal();
      if (failed) toast(tr("已更新 {updated} 首，{failed} 首失败：{why}", {
        updated, failed, why: apiErrTexts(d, 2).join("；"),
      }), "warn");
      else toast(tr("已更新 {n} 首的标签/封面，正在按新标签重新预览", { n: updated }));
      previewOrganize();
    } catch (e) {
      btn.disabled = false;
      toast(e.message || tr("批量保存标签失败"), "err");
    }
  });
}

/* ---------------- 自动整理：执行 ----------------
 * 「开始整理」是这次唯一会真正动文件的入口。提交前必须确认，因为一旦勾了
 * 删源，文件就不在原处了（虽然可从「最近入库」撤销）。
 */
/* 手动入库：单条确认。目标路径以输入框里的为准，服务端会再校验
 * 「在库内 / 扩展名一致 / 源存在」；覆盖需要显式确认，只影响这一条。
 */
async function organizeOne(src, dst, overwrite, row) {
  const res = row ? row.querySelector(".org-res") : null;
  const btn = row ? row.querySelector("[data-orgsrc]") : null;
  const del = $("#cfgOrgDeleteSource") ? $("#cfgOrgDeleteSource").checked : true;
  if (btn) btn.disabled = true;
  if (res) { res.style.color = ""; res.textContent = tr("入库中…"); }
  try {
    const d = await api("/api/organize/one", {
      method: "POST",
      body: JSON.stringify({ src, dst, overwrite: !!overwrite, delete_source: del }),
    });
    if (d && d.status === "placed") {
      const extra = d.sidecars ? tr("，随行 {n} 个", { n: d.sidecars }) : "";
      if (res) res.textContent = tr("已入库") + extra;
      // 成功就移除这一行，避免同一首被点两次
      if (row) row.remove();
      // 预览数据也要同步：否则切左侧文件夹时旧数据会把这一行画回来。
      orgDropItem(src, del);
      if (d.integrity_warning) {
        toast(trResponseWarning(d, "integrity"), "warn");
      }
      // 文件已落位但账本没保存 = 这次入库没有撤销记录，不能说「完全成功」。
      // d.ledger_warning 只含原因（后端不再带「文件已入库，但」），这里统一补语气。
      if (d.ledger_warning) {
        toast(tr("已入库，但{warning}", { warning: trResponseWarning(d, "ledger") }), "warn");
      }
      // 手动入库会进待确认队列，侧栏数字要立刻更新。
      if (typeof loadIntakeQueue === "function") loadIntakeQueue();
      return;
    }
    const why = (d && (trOrganizeNote(d) || d.status)) || tr("未入库");
    if (res) { res.style.color = "#a8720a"; res.textContent = tr("未入库：{why}", { why }); }
    if (btn) btn.disabled = false;
  } catch (err) {
    if (res) { res.style.color = "#c0392b"; res.textContent = tr("入库失败：{error}", { error: (err && err.message) || err }); }
    if (btn) btn.disabled = false;
  }
}

// 整张专辑入库：只处理目标路径可算、不会覆盖同名文件的行；缺标签/冲突跳过。
async function organizeAlbum(key, label, btn) {
  const all = ((S.orgPreviewData && S.orgPreviewData.items) || []).filter(it => orgAlbumKey(it) === key);
  const ok = all.filter(orgCanPlace);
  const skip = all.length - ok.length;
  if (!ok.length) {
    toast(tr("这张专辑没有可直接入库的曲目：先补标签或处理同名冲突"), "warn");
    return;
  }
  const del = $("#cfgOrgDeleteSource") ? $("#cfgOrgDeleteSource").checked : true;
  const ask = tr("整张入库「{label}」\n\n可入库 {n} 首{skipPart}。", {
    label,
    n: ok.length,
    skipPart: skip ? tr("，跳过 {skip} 首（缺标签或同名冲突）", { skip }) : "",
  })
    + (del ? tr("校验通过后会删除源文件（可在「最近入库」撤销）。") : tr("源文件保留。"))
    + tr("\n\n继续？");
  if (!window.confirm(ask)) return;
  if (btn) { btn.disabled = true; btn.textContent = tr("入库中 {done}/{total}", { done: 0, total: ok.length }); }
  let done = 0, fail = 0, warn = 0;
  let firstErr = "", firstWarn = "";
  for (const it of ok) {
    const rowBtn = Array.from(document.querySelectorAll("[data-orgsrc]"))
      .find(b => b.getAttribute("data-orgsrc") === it.src);
    const row = rowBtn ? rowBtn.closest("tr") : null;
    // 批量入库也按用户当场改过的目标路径走，不能用预览时的旧值把改动吞了。
    const dstInput = row ? row.querySelector(".org-dst") : null;
    const dst = dstInput ? dstInput.value.trim() : it.dst;
    if (!dst) { fail++; if (!firstErr) firstErr = tr("目标路径为空"); continue; }
    try {
      const d = await api("/api/organize/one", {
        method: "POST",
        body: JSON.stringify({ src: it.src, dst, overwrite: false, delete_source: del }),
      });
      if (d && d.status === "placed") {
        done++;
        if (d.integrity_warning || d.ledger_warning) {
          warn++;
          if (!firstWarn) firstWarn = trResponseWarning(d, "integrity") || trResponseWarning(d, "ledger");
        }
        if (row) row.remove();
        orgDropItem(it.src, del);
      } else {
        fail++;
        if (!firstErr) firstErr = (d && (trOrganizeNote(d) || d.status)) || tr("未入库");
      }
    } catch (e) {
      fail++;
      if (!firstErr) firstErr = (e && e.message) || tr("请求失败");
    }
    if (btn) btn.textContent = tr("入库中 {done}/{total}", { done: done + fail, total: ok.length });
  }
  if (btn) btn.textContent = tr("整张入库");
  if (typeof loadIntakeQueue === "function") loadIntakeQueue();
  const failPart = fail ? tr("，失败 {n} 首（{error}）", { n: fail, error: firstErr }) : "";
  const warnPart = warn ? tr("，{n} 首已入库但有警告：{warning}", { n: warn, warning: firstWarn }) : "";
  const skipPart = skip ? tr("，跳过 {n} 首", { n: skip }) : "";
  toast(tr("「{label}」入库完成：成功 {done} 首{failPart}{warnPart}{skipPart}", {
    label, done, failPart, warnPart, skipPart,
  }), fail || warn ? "warn" : "ok");
  // 重新算一遍预览，避免分组头统计和行数对不上。
  previewOrganize();
}

async function runOrganize() {
  const body = $("#orgRunBody");
  const btn = $("#btnOrgRun");
  const snap = orgFormSnapshot();
  const del = snap.delete_source;
  // 确认框里直接写本次真正生效的目录和模板，避免「以为按新配置搬，其实按旧的」。
  const scope = tr("本次生效：待整理 {inbox} → 音乐库 {root}；模板 {template}。\n\n", {
    inbox: snap.inbox || tr("（未填）"),
    root: snap.root || tr("（未填）"),
    template: snap.template || tr("（默认）"),
  });
  const ask = scope + (del
    ? tr("将把「待整理」目录里的文件复制到音乐库，逐个校验可读后才删除源文件。\n\n每一条落位都会记进「最近入库」，可随时撤销。是否继续？")
    : tr("将把「待整理」目录里的文件复制到音乐库，源文件保留。是否继续？"));
  if (!window.confirm(ask)) return;
  if (body) body.innerHTML = "";
  if (btn) { btn.disabled = true; btn.textContent = tr("提交中…"); }
  try {
    const d = await api("/api/organize/run", {
      method: "POST",
      body: JSON.stringify({ delete_source: del, organize: snap }),
    });
    if (d && d.job) {
      if (body) body.innerHTML = `<div class="hint">${tr("已开始整理，进度见底部任务条；完成后这里会给出统计。")}</div>`;
      watchJob(d.job, false, (j) => {
        if (body) {
          body.innerHTML = j.status === "done"
            ? orgRunSummary(j)
            : `<div class="hint" style="color:#a8720a">${esc(jobFailText(j, tr("整理")))}</div>`;
        }
        // 文件已经被搬走（删源时源文件也不在了）。旧预览里的行不能再点，
        // 清掉缓存并重算一次，目录分组/数量才和磁盘一致。
        S.orgPreviewData = null;
        orgClearPreviewStale();
        loadIntakeQueue();
        if (S.toolPage === "organize") previewOrganize();
      });
    }
  } catch (e) {
    if (body) body.innerHTML = `<div class="hint" style="color:#b03030">${esc(e.message || tr("提交失败"))}</div>`;
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("开始整理"); }
  }
}

function orgRunSummary(j) {
  const s = (j && j.summary) || {};
  const fail = (s.failed || 0) + (s.unknown || 0);
  const color = fail > 0 ? "color:#a8720a" : "";
  return `<div class="hint" style="${color}">${tr("落位 {placed} 首，跳过 {skipped} 首，失败 {failed} 首，待确认 {unknown} 首。明细见「最近入库」。", {
    placed: s.placed || 0,
    skipped: s.skipped || 0,
    failed: s.failed || 0,
    unknown: s.unknown || 0,
  })}</div>`;
}

/* ---------------- 最近入库 ---------------- */
async function ignoreIntake(id) {
  if (!window.confirm(tr("把这条记录标记为「已忽略」？文件不会移动，只是不再出现在待处理/整理独占里。"))) return;
  try {
    await api("/api/intake/forget", { method: "POST", body: JSON.stringify({ id }) });
    loadIntakeQueue();
  } catch (e) {
    if (!intakeError(e, tr("忽略失败"))) alert(e.message || tr("忽略失败"));
  }
}

async function revertIntake(id) {
  if (!window.confirm(tr("把这首歌从音乐库搬回原来的位置？新建的空目录会一起清掉。"))) return;
  try {
    await api("/api/intake/revert", { method: "POST", body: JSON.stringify({ id }) });
    await refreshData();
    loadIntakeQueue();
  } catch (e) {
    if (!intakeError(e, tr("撤销失败"))) alert(e.message || tr("撤销失败"));
  }
}

// 工作台打开时把错误写进右侧结果行；设置抽屉里没有这一行，才回退到 alert。
function intakeError(e, fallback) {
  const res = $("#intakeRes");
  if (!res) return false;
  res.style.color = "#c0392b";
  res.textContent = (e && e.message) || fallback;
  return true;
}

/* ---------------- 最近入库工作台 ----------------
 * 设置抽屉里的「最近入库」是入库流水（全量、含手动与已撤销）；这里是待办队列：
 * 只列「自动整理刚放进库、还没被确认」的曲目。左边一条一条列，右边是这条的
 * 目标路径、标签与处理按钮。确认过的不再出现，没确认的会一直留着。
 */
let intakeQueueSeq = 0;
const INTAKE_PAGE_SIZE = 200;

function renderIntakeScopeTabs() {
  const scope = S.intakeScope === "confirmed" ? "confirmed" : "pending";
  const pendingN = $("#intakePendingN");
  const confirmedN = $("#intakeConfirmedN");
  if (pendingN) pendingN.textContent = String(Number(S.intakeCount || 0));
  if (confirmedN) confirmedN.textContent = String(Number(S.intakeConfirmedCount || 0));
  $$("#intakeScopeTabs [data-intake-scope]").forEach(btn => {
    const active = btn.getAttribute("data-intake-scope") === scope;
    btn.classList.toggle("primary", active);
    btn.classList.toggle("ghost", !active);
  });
}

async function loadIntakeQueue(more = false) {
  const seq = ++intakeQueueSeq;
  const onPage = S.toolPage === "intake";
  const scope = S.intakeScope === "confirmed" ? "confirmed" : "queue";
  const offset = onPage && more ? Number(S.intakeOffset || 0) : 0;
  try {
    // 页面上按 200 条分页；整张操作会在点击时单独取完整专辑，避免页边界
    // 只处理半张专辑。不在页面时只取 1 条，主要为了拿计数。
    const limit = onPage ? String(INTAKE_PAGE_SIZE) : "1";
    const d = await api(`/api/intake/recent?scope=${scope}&limit=${limit}&offset=${offset}`);
    if (seq !== intakeQueueSeq) return;
    S.intakeCount = Number(d.queue || 0);
    S.intakeConfirmedCount = Number(d.confirmed || 0);
    if (onPage) {
      const items = d.items || [];
      S.intakeQueue = more ? (S.intakeQueue || []).concat(items) : items;
      S.intakeOffset = offset + items.length;
      S.intakeHasMore = !!d.has_more;
      S.intakeTotal = Number(d.total || 0);
      // 选中的那条被标记/撤销后从队列消失，自动落到第一条，别让右侧停在空气上。
      if (!intakeItemById(S.intakeSel)) S.intakeSel = (S.intakeQueue[0] || {}).id || null;
      renderIntakeList();
      renderIntakeDetail();
      renderIntakeScopeTabs();
    }
    renderMenu();
  } catch (e) {
    if (seq !== intakeQueueSeq) return;
    // 分页失败不能把已经加载的几百条清空：保留原列表，只提示这次没取到更早的。
    if (more) {
      toast(tr("加载更早失败：{why}", { why: (e.message || tr("未知错误")) }), "err");
      if (S.toolPage === "intake") renderIntakeList();
      return;
    }
    S.intakeQueue = null;
    S.intakeCount = 0;
    S.intakeConfirmedCount = 0;
    S.intakeOffset = 0;
    S.intakeHasMore = false;
    S.intakeTotal = 0;
    const box = $("#toolTree");
    if (S.toolPage === "intake" && box) {
      box.innerHTML = `<div class="empty">${tr("读取失败：{why}", { why: esc(e.message || tr("未知错误")) })}</div>`;
    }
    if (onPage) renderIntakeScopeTabs();
    renderMenu();
  }
}

function intakeItemById(id) {
  return (S.intakeQueue || []).find(x => x.id === id);
}

// 最近入库右侧的路径输入框是否已被用户改过；后台刷新时用它决定是否跳过重绘。
function intakeDraftDirty() {
  if (S.toolPage !== "intake") return false;
  const input = $("#intakeDst");
  const it = intakeItemById(S.intakeSel);
  if (!input || !it) return false;
  return input.value.trim() !== ((it.dst || "").trim());
}

function intakeTitleOf(it) {
  // 优先标签标题：刚落库还没扫到索引时 title 只是磁盘文件名，
  // 同专辑里两首同名文件就分不出谁是谁；有 tag_title 就用它。
  const raw = (it && (it.tag_title || it.title || it.dst)) || "";
  const tail = raw.replace(/\\/g, "/").split("/").pop() || raw;
  return tail.replace(/\.(flac|mp3|m4a|wav|ape|dsf|ogg|wma|aac)$/i, "");
}

// 同一次入库的专辑：目标路径的目录相同就视为同一张，批量确认/撤销按这个分组。
function intakeAlbumKey(it) {
  if (it && it.album_key) return it.album_key;
  const p = ((it && it.dst) || "").replace(/\\/g, "/");
  const cut = p.lastIndexOf("/");
  return cut > 0 ? p.slice(0, cut) : p;
}

function intakeAlbumName(it) {
  if (it && it.album) return it.album;
  const parts = intakeAlbumKey(it).split("/").filter(Boolean);
  return parts.pop() || tr("（单曲）");
}

function intakeAlbumItems(it) {
  const key = intakeAlbumKey(it);
  return (S.intakeQueue || []).filter(x => intakeAlbumKey(x) === key);
}

function intakeSideTag(it) {
  let tag;
  if (!it.in_library) tag = tr("待扫描");
  else if (it.track_status === "bad") tag = tr("有问题");
  else tag = it.lrc ? tr("有歌词") : tr("缺歌词");
  // 确认只表示“人看过了”，不能盖掉缺歌词/有问题这些还要处理的信息。
  return it.review === "ok" ? tr("已确认 · {tag}", { tag }) : tag;
}

function renderIntakeList() {
  const box = $("#toolTree");
  if (!box) return;
  if (S.intakeQueue === null) { box.innerHTML = `<div class="empty">${tr("读取失败，重新进入本页重试。")}</div>`; return; }
  if (S.intakeQueue === undefined) { box.innerHTML = `<div class="empty">${tr("正在读取最近入库…")}</div>`; return; }
  const items = S.intakeQueue || [];
  if (!items.length) {
    box.innerHTML = S.intakeScope === "confirmed"
      ? `<div class="empty">${tr("还没有已确认的记录。点过「标记无误」的曲目会出现在这里，30 天内仍可取消确认或撤销。")}</div>`
      : `<div class="empty">${tr("没有待确认的自动入库曲目。")}</div>`;
    return;
  }
  let html = "";
  const seenKeys = new Set();
  for (const it of items) {
    const key = intakeAlbumKey(it);
    if (!seenKeys.has(key)) {
      const n = Number(it.album_count || items.filter(x => intakeAlbumKey(x) === key).length);
      html += `<div class="hint" style="padding:8px 10px 2px;font-size:12px;font-weight:600;opacity:.85">`
        + `${esc(intakeAlbumName(it))} <span style="font-weight:400;opacity:.7">· ${tr("{n} 首", { n })}</span></div>`;
      seenKeys.add(key);    }
    html += `<button class="tool-folder${it.id === S.intakeSel ? " active" : ""}" data-intake-id="${esc(it.id)}" title="${esc(it.dst || "")}">` +
      `${esc(intakeTitleOf(it))}<span class="n">${esc(intakeSideTag(it))}</span></button>`;
  }
  if (S.intakeHasMore) {
    html += `<div class="hint" style="padding:10px 10px 4px;text-align:center">`
      + `${tr("已加载 {loaded} / {total} 条", { loaded: items.length, total: Number(S.intakeTotal || 0) })}</div>`
      + `<div style="padding:0 10px 10px"><button class="btn ghost" id="intakeMore" style="width:100%">${tr("加载更早")}</button></div>`;
  }
  box.innerHTML = html;
  const more = $("#intakeMore");
  if (more) more.addEventListener("click", () => {
    more.disabled = true;
    more.textContent = tr("加载中…");
    loadIntakeQueue(true);
  });
}

function renderIntakeDetail() {
  const body = $("#intakeDetail");
  if (!body) return;
  const it = intakeItemById(S.intakeSel);
  if (!it) {
    body.innerHTML = `<div class="hint">${S.intakeQueue && S.intakeQueue.length
      ? tr("从左边选一条记录。")
      : (S.intakeScope === "confirmed"
        ? tr("还没有已确认的记录。点过「标记无误」的曲目会出现在这里，仍可取消确认或撤销。")
        : tr("目前没有待确认的自动入库曲目。自动整理或手动入库把文件放进库后，没确认过的会出现在这里。"))}</div>`;
    return;
  }
  const confirmed = it.review === "ok" || S.intakeScope === "confirmed";
  const when = (at) => {
    if (!at) return "";
    const d = new Date(at * 1000);
    const mm = String(d.getMonth() + 1).padStart(2, "0");
    const dd = String(d.getDate()).padStart(2, "0");
    const hh = String(d.getHours()).padStart(2, "0");
    const mi = String(d.getMinutes()).padStart(2, "0");
    return `${mm}-${dd} ${hh}:${mi}`;
  };
  const side = (it.sidecars || []).length
    ? `<div class="hint" style="font-size:12px;margin-top:2px">${tr("随行文件：{files}（改路径时会一起走）", { files: (it.sidecars || []).map(esc).join(" · ") })}</div>`
    : "";
  const noteText = trOrganizeNote(it);
  const note = noteText ? `<div class="hint" style="font-size:12px;margin-top:2px">${esc(noteText)}</div>` : "";
  const siblings = intakeAlbumItems(it);
  const albumTotal = Number(it.album_count || siblings.length);
  const albumTools = albumTotal > 1
    ? `<div class="tool-actions" style="margin-top:8px;padding-top:8px;border-top:1px dashed rgba(127,127,127,.25)">
        <span class="hint" style="font-size:12px">${tr("这张专辑共 {n} 首{state}：", { n: albumTotal, state: confirmed ? tr("已确认") : tr("在队列里") })}</span>
        <button class="btn ghost" id="intakeMarkAlbum">${confirmed ? tr("整张取消确认") : tr("整张标记无误")}（${tr("{n} 首", { n: albumTotal })}）</button>
        <button class="btn ghost" id="intakeRevertAlbum">${tr("整张撤销")}（${tr("{n} 首", { n: albumTotal })}）</button>
      </div>`
    : "";
  body.innerHTML = `
    <div class="intake-head">
      <h3>${esc(intakeTitleOf(it))}</h3>
      <span class="org-badge ${it.track_status === "bad" ? "bad" : "ok"}">${esc(intakeSideTag(it))}</span>
    </div>
    <div class="hint" style="font-size:12px;margin-top:4px">${tr("入库时间 {time} · 专辑 {album}", {
      time: esc(when(it.at)),
      album: esc(it.album || tr("（未知）")),
    })}${it.lrc ? tr(" · 已有歌词") : ""}${confirmed ? tr(" · 已确认") : ""}</div>
    <label class="field" style="margin-top:10px">
      <span>${tr("当前路径（整条改，含文件名；必须在音乐库内，不会覆盖已有文件）")}</span>
      <input id="intakeDst" type="text" spellcheck="false" value="${esc(it.dst || "")}">
    </label>
    ${side}${note}
    <div class="tool-actions" style="margin-top:10px">
      <button class="btn primary" id="intakeSaveDst">${tr("保存新路径")}</button>
      <button class="btn ghost" id="intakeEditTags">${tr("改标签")}</button>
      <button class="btn ghost" id="intakeMark">${confirmed ? tr("取消确认") : tr("标记无误")}</button>
      <button class="btn ghost" id="intakeRevertOne">${tr("撤销入库")}</button>
      <button class="btn ghost" id="intakeIgnoreOne">${tr("忽略")}</button>
    </div>
    ${albumTools}
    <div class="hint" id="intakeRes" style="margin-top:8px"></div>`;
  const btnDst = $("#intakeSaveDst");
  if (btnDst) btnDst.addEventListener("click", () => saveIntakePath(it));
  const btnTag = $("#intakeEditTags");
  if (btnTag) btnTag.addEventListener("click", () => openIntakeTagEditor(it));
  const btnMark = $("#intakeMark");
  if (btnMark) btnMark.addEventListener("click", () => markIntake(it, confirmed));
  const btnRev = $("#intakeRevertOne");
  if (btnRev) btnRev.addEventListener("click", () => revertIntake(it.id));
  const btnIgn = $("#intakeIgnoreOne");
  if (btnIgn) btnIgn.addEventListener("click", () => ignoreIntake(it.id));
  const btnMarkAl = $("#intakeMarkAlbum");
  if (btnMarkAl) btnMarkAl.addEventListener("click", () => markIntakeAlbum(it, confirmed));
  const btnRevAl = $("#intakeRevertAlbum");
  if (btnRevAl) btnRevAl.addEventListener("click", () => revertIntakeAlbum(it));
}

function initIntakeTool() {
  renderToolFolders();
  renderIntakeScopeTabs();
  // 进入页面先丢掉上一次的局部缓存：不在页面时只拉 1 条用于计数，
  // 直接拿它渲染会把完整队列画成一首。
  S.intakeQueue = undefined;
  S.intakeOffset = 0;
  S.intakeHasMore = false;
  S.intakeTotal = 0;
  renderIntakeList();
  renderIntakeDetail();
  loadIntakeQueue();
}

function setIntakeScope(scope) {
  const next = scope === "confirmed" ? "confirmed" : "pending";
  if (S.intakeScope === next) return;
  S.intakeScope = next;
  S.intakeSel = null;
  S.intakeQueue = undefined;
  S.intakeOffset = 0;
  S.intakeHasMore = false;
  S.intakeTotal = 0;
  renderIntakeScopeTabs();
  renderIntakeList();
  renderIntakeDetail();
  loadIntakeQueue();
}

function intakeResBox() { return $("#intakeRes"); }

async function saveIntakePath(it) {
  const input = $("#intakeDst");
  const res = intakeResBox();
  const dst = input ? input.value.trim() : "";
  if (!dst) { if (res) { res.style.color = "#c0392b"; res.textContent = tr("路径不能为空"); } return; }
  if (dst === it.dst) { if (res) { res.style.color = ""; res.textContent = tr("路径没有变化"); } return; }
  const ask = tr("把这首歌从\n{src}\n移动到\n{dst}\n\n歌词会一起移动，库里已有同名文件时不会覆盖。确定？", { src: it.dst, dst });
  if (!window.confirm(ask)) return;
  if (res) { res.style.color = ""; res.textContent = tr("移动中…"); }
  try {
    const d = await api("/api/intake/move", { method: "POST", body: JSON.stringify({ id: it.id, dst }) });
    if (!d || d.status !== "placed") {
      if (res) { res.style.color = "#a8720a"; res.textContent = tr("未移动：{why}", { why: (d && (trOrganizeNote(d) || d.status)) || tr("未知原因") }); }
      return;
    }
    toast(tr("已移动，正在重新扫描曲库更新索引"));
    await loadIntakeQueue();
    triggerIntakeScan();
  } catch (e) {
    // 错误提示必须用 toast：#intakeRes 会被随后的 renderIntakeDetail 整体重建，
    // 写在节点上的文字会瞬间消失。
    const msg = (e && e.message) || String(e);
    if (Number(e && e.status) === 409) {
      toast(msg, "warn");
    } else {
      toast(tr("移动失败：{error}", { error: msg }), "err");
    }
    await loadIntakeQueue();
  }
}

function triggerIntakeScan() {
  // 移动/改标签后曲库索引还指着旧路径或旧标签，必须重扫一次才对得上。
  if (typeof startJob !== "function") return;
  startJob(api("/api/scan", { method: "POST", body: JSON.stringify({ bi: S.bi || "std" }) }), tr("扫描曲库"));
}

function openIntakeTagEditor(it) {
  const val = (x) => esc(x == null ? "" : String(x));
  showModal(tr("修改标签"), intakeTitleOf(it), `
    <div class="hint">${tr("直接写进这个音频文件的标签；保存后会自动重新扫描曲库。想换位置请用「保存新路径」，改标签不会移动文件。")}<b>${tr("留空或没改的字段不会写入")}</b>${tr("，所以不会误清掉文件里原有的年份、音轨号。框里的值来自曲库索引，可能与文件里的旧标签有出入，确认后再保存。")}</div>
    <div class="tag-form">
      <label class="vfield wide"><span class="vlabel">${tr("标题")}</span><input id="intakeTagTitle" type="text" value="${val(it.tag_title || it.title)}"></label>
      <label class="vfield"><span class="vlabel">${tr("演唱者")}</span><input id="intakeTagArtist" type="text" value="${val(it.tag_artist || it.artist)}"></label>
      <label class="vfield"><span class="vlabel">${tr("专辑艺人")}</span><input id="intakeTagAlbumArtist" type="text" value="${val(it.album_artist_tag || it.artist)}"></label>
      <label class="vfield wide"><span class="vlabel">${tr("专辑")}</span><input id="intakeTagAlbum" type="text" value="${val(it.tag_album || it.album)}"></label>
      <label class="vfield"><span class="vlabel">${tr("音轨号")}</span><input id="intakeTagTrack" type="text" value="${val(it.track_no)}"></label>
      <label class="vfield"><span class="vlabel">${tr("碟号")}</span><input id="intakeTagDisc" type="text" value="${val(it.disc)}"></label>
    </div>`,
  `<button class="btn ghost" id="intakeTagCancel">${tr("取消")}</button><button class="btn primary" id="intakeTagSave">${tr("保存标签")}</button>`);
  $("#intakeTagCancel").addEventListener("click", hideModal);
  $("#intakeTagSave").addEventListener("click", async () => {
    const btn = $("#intakeTagSave");
    // 只发改过的非空字段：留空/没动的一律不传，避免把文件里原有标签（如年份、音轨号）清掉。
    const cur = {
      title: it.tag_title || it.title || "",
      artist: it.tag_artist || it.artist || "",
      album_artist: it.album_artist_tag || it.artist || "",
      album: it.tag_album || it.album || "",
      track: it.track_no || "",
      disc: it.disc || "",
    };
    const form = {
      title: $("#intakeTagTitle").value.trim(),
      artist: $("#intakeTagArtist").value.trim(),
      album_artist: $("#intakeTagAlbumArtist").value.trim(),
      album: $("#intakeTagAlbum").value.trim(),
      track: $("#intakeTagTrack").value.trim(),
      disc: $("#intakeTagDisc").value.trim(),
    };
    const body = { src: it.dst };
    for (const k of Object.keys(form)) {
      if (form[k] && form[k] !== cur[k]) body[k] = form[k];
    }
    if (Object.keys(body).length === 1) {
      toast(tr("没有改动，标签未写入"), "warn");
      return;
    }
    btn.disabled = true;
    try {
      await api("/api/organize/tags", { method: "POST", body: JSON.stringify(body) });
      hideModal();
      toast(tr("标签已保存，正在重新扫描曲库"));
      loadIntakeQueue();
      triggerIntakeScan();
    } catch (e) {
      btn.disabled = false;
      toast(e.message || tr("保存标签失败"), "err");
    }
  });
}

async function markIntake(it, unconfirm) {
  const ask = unconfirm
    ? tr("取消这条确认？它会回到「待确认」列表，记录和文件都不动。")
    : tr("确认这条落位没问题？确认后会从待确认列表移到「已确认」，记录仍保留，随时可撤销或取消确认。");
  if (!window.confirm(ask)) return;
  try {
    await api("/api/intake/mark", {
      method: "POST",
      body: JSON.stringify({ id: it.id, review: unconfirm ? "" : "ok" }),
    });
    toast(unconfirm ? tr("已取消确认，记录回到待确认列表") : tr("已标记，记录在「已确认」里，可随时撤销"));
    loadIntakeQueue();
  } catch (e) {
    alert(e.message || (unconfirm ? tr("取消确认失败") : tr("标记失败")));
  }
}

// 整张操作不能只处理当前分页里的半张专辑：页边界所在的专辑要再拉一次完整集合。
// 补拉失败或拿到的条数少于 album_count 时直接报错，不能拿已加载的子集假装整张。
async function intakeAlbumAll(it) {
  const loaded = intakeAlbumItems(it);
  const want = Number(it.album_count || 0);
  if (want <= loaded.length) return loaded;
  try {
    const scope = S.intakeScope === "confirmed" ? "confirmed" : "queue";
    const d = await api(`/api/intake/recent?scope=${scope}&limit=0`);
    const key = intakeAlbumKey(it);
    const full = (d.items || []).filter(x => intakeAlbumKey(x) === key);
    if (full.length < want) {
      throw new Error(tr("只读到 {got} 首，应有 {want} 首，请刷新后重试", { got: full.length, want }));
    }
    return full;
  } catch (e) {
    throw new Error(tr("无法读取完整专辑：{why}", { why: (e.message || tr("未知错误")) }));
  }
}

// 整张确认/取消确认：同一目录的曲目一次处理完，省得一张专辑点十几遍。
async function markIntakeAlbum(it, unconfirm) {
  let items;
  try {
    items = await intakeAlbumAll(it);
  } catch (e) {
    toast(e.message || tr("无法读取完整专辑"), "err");
    return;
  }
  if (!items.length) return;
  const total = items.length;
  const ask = unconfirm
    ? tr("取消「{album}」这 {n} 首的确认？它们会整张回到待确认列表，文件和记录都不动。", { album: intakeAlbumName(it), n: total })
    : tr("确认「{album}」这 {n} 首落位都没问题？确认后会从待确认列表移到「已确认」，记录仍保留，随时可撤销或取消确认。", { album: intakeAlbumName(it), n: total });
  if (!window.confirm(ask)) return;
  let done = 0, fail = 0, first = "";
  for (const x of items) {
    try {
      await api("/api/intake/mark", {
        method: "POST",
        body: JSON.stringify({ id: x.id, review: unconfirm ? "" : "ok" }),
      });
      done++;
    } catch (e) {
      fail++;
      if (!first) first = (e && e.message) || (unconfirm ? tr("取消确认失败") : tr("标记失败"));
    }
  }
  const failPart = fail ? tr("，失败 {n} 首（{error}）", { n: fail, error: first }) : "";
  toast(tr("整张{action}完成：成功 {done} 首{failPart}", {
    action: unconfirm ? tr("取消确认") : tr("标记"), done, failPart,
  }), fail ? "warn" : "ok");
  await loadIntakeQueue();
}

// 整张撤销：逐条搬回原位置；已刮削/文件已不在的记录会失败并说明，不影响其他首。
async function revertIntakeAlbum(it) {
  let items;
  try {
    items = await intakeAlbumAll(it);
  } catch (e) {
    toast(e.message || tr("无法读取完整专辑"), "err");
    return;
  }
  if (!items.length) return;
  const total = items.length;
  if (!window.confirm(tr("把「{album}」这 {n} 首一起从音乐库搬回原来的位置？新建的空目录会一起清掉。", { album: intakeAlbumName(it), n: total }))) return;
  let done = 0, fail = 0, first = "";
  for (const x of items) {
    try {
      await api("/api/intake/revert", { method: "POST", body: JSON.stringify({ id: x.id }) });
      done++;
    } catch (e) {
      fail++;
      if (!first) first = (e && e.message) || tr("撤销失败");
    }
  }
  const failPart = fail ? tr("，失败 {n} 首（{error}）", { n: fail, error: first }) : "";
  toast(tr("整张撤销完成：成功 {done} 首{failPart}", { done, failPart }), fail ? "warn" : "ok");
  await refreshData();
  loadIntakeQueue();
}

/* ---------------- 命名风格：预设 + 反推 ---------------- */

let orgStyleCache = null;

async function loadOrgStyle(force) {
  const sel = $("#cfgOrgStyle");
  const body = $("#orgStyleBody");
  if (!sel) return;
  if (orgStyleCache && !force) { fillOrgStyles(sel, orgStyleCache); return; }
  try {
    const d = await api("/api/organize/style");
    orgStyleCache = d;
    fillOrgStyles(sel, d);
  } catch (e) {
    if (body) body.innerHTML = `<span style="color:#b03030">${esc(e.message || tr("读取失败"))}</span>`;
  }
}

function fillOrgStyles(sel, d) {
  const cur = ($("#cfgOrgTemplate") || {}).value || "";
  const presets = d.presets || [];
  sel.innerHTML = `<option value="">${tr("自定义（见下方模板）")}</option>` +
    presets.map((p, i) => `<option value="${i}">${esc(tr(p.name))}</option>`).join("");
  let idx = "";
  for (let i = 0; i < presets.length; i++) {
    if (presets[i].template === cur) { idx = String(i); break; }
  }
  sel.value = idx;
  const body = $("#orgStyleBody");
  if (body && !body.innerHTML.trim()) {
    const tpl = cur || (presets[0] ? presets[0].template : "");
    if (tpl) body.innerHTML = tr("当前模板：{template}", { template: `<code>${esc(tpl)}</code>` });
  }
}

function applyOrgPreset() {
  const sel = $("#cfgOrgStyle");
  const input = $("#cfgOrgTemplate");
  const body = $("#orgStyleBody");
  if (!sel || !input) return;
  const presets = (orgStyleCache || {}).presets || [];
  const i = Number(sel.value);
  if (sel.value === "" || !presets[i]) {
    if (body) body.innerHTML = tr("自定义模板：改下方输入框，用 / 分层，支持 {分类} {专辑艺人} {艺人} {年} {专辑} {碟盘} {曲号:02} {歌名}。");
    return;
  }
  const p = presets[i];
  input.value = p.template;
  if (body) body.innerHTML = `<code>${esc(p.template)}</code><br>${esc(tr(p.note || ""))}`;
}

async function detectOrgStyle() {
  const btn = $("#btnOrgDetect");
  const body = $("#orgStyleBody");
  if (btn) { btn.disabled = true; btn.textContent = tr("正在统计…"); }
  try {
    await loadOrgStyle(true);
    const d = orgStyleCache || {};
    const g = d.detected;
    if (!g || !g.template) {
      if (body) body.innerHTML = `<span style="color:#a8720a">${tr("曲库里还没有足够路径可参考（至少要有「目录 + 文件」两层）。先扫描一次曲库，或手动选一个预设。")}</span>`;
      return;
    }
    const pct = Math.round((g.ratio || 0) * 100);
    const samples = (g.samples || []).map((x) => `<code>${esc(x)}</code>`).join("<br>");
    if (body) {
      body.innerHTML = tr("已按曲库 {matched}/{total} 条路径（{pct}%）推断：{template}", {
        matched: g.matched, total: g.total, pct, template: `<code>${esc(g.template)}</code>`,
      }) +
        (g.note ? `<div style="color:#a8720a;margin-top:4px">${esc(g.note)}</div>` : "") +
        (samples ? `<div class="muted" style="margin-top:4px;font-size:11.5px">${tr("参考路径：")}<br>${samples}</div>` : "") +
        `<div style="margin-top:6px">${tr("已写入下方模板输入框，核对后再保存设置。要套用它，点「预览整理」看结果。")}</div>`;
    }
    const input = $("#cfgOrgTemplate");
    if (input) input.value = g.template;
    const sel = $("#cfgOrgStyle");
    if (sel) sel.value = "";
  } catch (e) {
    if (body) body.innerHTML = `<span style="color:#b03030">${esc(e.message || tr("推断失败"))}</span>`;
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("按现有库推断"); }
  }
}


// ---- 分类层：分类规则 + 地区缓存 ----
// 规则用文本行编辑：每行「目录 | 关键词,关键词 | 字形」。
// 后两段可以省；字形只认 han / kana / hangul / latin。
const orgScripts = ["han", "kana", "hangul", "latin"];

function parseCategoryLines(text) {
  const out = [];
  String(text || "").split("\n").forEach((line) => {
    const t = line.trim();
    if (!t || t.startsWith("#")) return;
    const parts = t.split("|").map((x) => x.trim());
    const dir = parts[0] || "";
    if (!dir) return;
    const rule = { dir: dir };
    const kws = (parts[1] || "").split(/[,，、]/).map((x) => x.trim()).filter(Boolean);
    if (kws.length) rule.keywords = kws;
    const script = (parts[2] || "").toLowerCase();
    if (orgScripts.includes(script)) rule.script = script;
    out.push(rule);
  });
  return out;
}

function categoryLines(cats) {
  return (cats || []).map((c) => {
    const dir = c.dir || "";
    const kw = (c.keywords || []).join(",");
    const sc = c.script || "";
    if (!kw && !sc) return dir;
    return dir + " | " + kw + " | " + sc;
  }).join("\n");
}

function parseRegionLines(text) {
  const m = {};
  String(text || "").split("\n").forEach((line) => {
    const t = line.trim();
    if (!t || t.startsWith("#")) return;
    const i = t.search(/\s/);
    if (i < 0) return;
    const code = t.slice(0, i).trim().toUpperCase();
    const dir = t.slice(i + 1).trim();
    if (code && dir) m[code] = dir;
  });
  return m;
}

function regionLines(map) {
  return Object.keys(map || {}).sort().map((k) => k + " " + map[k]).join("\n");
}

// 地区缓存单独存一份，避免每次打开设置都请求。
let orgRegionsCache = null;

async function loadRegions(force) {
  const body = $("#orgRegionBody");
  if (!body) return;
  if (orgRegionsCache && !force) { renderRegions(orgRegionsCache); return; }
  try {
    const d = await api("/api/artist-regions");
    orgRegionsCache = d;
    renderRegions(d);
  } catch (e) {
    body.innerHTML = `<span style="color:#b03030">${esc(e.message || tr("读取失败"))}</span>`;
  }
}

function renderRegions(d) {
  const body = $("#orgRegionBody");
  if (!body || !d) return;
  const total = d.total || 0;
  if (!total) {
    body.innerHTML = tr("还没有识别结果。点「识别歌手地区」，会挑一批库里没有分类的艺人去查（每个约一秒），结果存在 {path}。", { path: "<code>data/artist_region.json</code>" });
    return;
  }
  const items = d.items || [];
  const unmapped = d.unmapped || 0;
  const builtin = d.builtin || 0;
  const cats = d.cats || [];
  if (!items.length) {
    body.innerHTML = tr("库里没有需要人工确认的艺人。内置清单 {builtin} 条只在后台参与匹配，不在这里展示。", { builtin }) +
      `<div class="muted" style="font-size:11.5px;margin-top:4px">${tr("点「识别歌手地区」会补查库里还没分类的艺人；查到的结果会出现在这里。")}</div>`;
    return;
  }
  const rows = items.slice(0, 500).map((it) => {
    // 下拉本身已经显示「类别（目录）」，这里只在细分层或未映射时补一行说明。
    const cat = it.category
      ? (it.category.indexOf(" / ") >= 0 ? `<span style="color:#1a7f37">${esc(it.category)}</span>` : "")
      : `<span style="color:#a8720a">${tr("未映射")}</span>`;
    const kind = [it.type, it.gender].filter(Boolean).join(" · ");
    // 下拉里只放用户类别表里的类别名；空值 = 恢复按识别结果自动判。
    const opts = [`<option value="">${tr("自动判定")}</option>`].concat(
      cats.map((c) => {
        const label = c.name && c.name !== c.dir ? `${c.name}（${c.dir}）` : (c.dir || c.name);
        return `<option value="${esc(c.name || c.dir)}"${(c.name === it.base || c.dir === it.base) ? " selected" : ""}>${esc(label)}</option>`;
      })
    ).join("");
    return `<tr><td>${esc(it.name || it.key)}${it.manual ? ` <span class="muted" style="font-size:11px">${tr("手工")}</span>` : ""}</td>` +
      `<td>${esc(it.code || "?")} ${esc(it.area || "")}` +
      (kind ? `<div class="muted" style="font-size:11px">${esc(kind)}</div>` : "") +
      `</td><td>${cat}<div style="margin-top:3px;display:flex;gap:4px;align-items:center">` +
      `<select class="mini-cat" data-regioncat="${esc(it.key)}">${opts}</select>` +
      `<button class="mini" style="white-space:nowrap" data-regionset="${esc(it.key)}">${tr("归类")}</button></div></td>` +
      `<td><button class="mini" style="white-space:nowrap" data-regionforget="${esc(it.key)}">${tr("忘记")}</button></td></tr>`;
  }).join("");
  body.innerHTML = tr("需要你确认的艺人 {total} 位", { total: `<b>${total}</b>` }) +
    (unmapped ? tr("，其中 {n} 位没映射到分类", { n: `<b>${unmapped}</b>` }) : "") +
    (builtin ? tr("；内置清单 {n} 条已在后台匹配，不在此列", { n: `<b>${builtin}</b>` }) : "") +
    (items.length < total ? tr("（下列前 {n} 位）", { n: items.length }) : "") +
    `<table class="org-table" style="margin-top:6px"><thead><tr><th>${tr("艺人")}</th><th>${tr("国家 / 地区")}</th><th>${tr("会落到 / 手工改")}</th><th></th></tr></thead><tbody>${rows}</tbody></table>` +
    `<div class="muted" style="font-size:11.5px;margin-top:4px">${tr("这里只列库里识别到、需要人工确认的艺人。改完点「归类」固定到配置里的 regions.manual，下次识别不会覆盖；选「自动判定」再点归类 = 恢复自动。库里已分好目录的艺人不走这张表。")}</div>`;
}

/* 手工归类：把某位艺人固定到某个类别（清空 = 恢复自动）。 */
async function setRegionCategory(key, cat) {
  const body = $("#orgRegionBody");
  try {
    await api("/api/artist-regions/manual", {
      method: "POST",
      body: JSON.stringify({ artist: key, category: (cat || "").trim() }),
    });
    await loadRegions(true);
  } catch (e) {
    if (body) body.innerHTML = `<span style="color:#b03030">${esc(e.message || tr("归类失败"))}</span>`;
  }
}

async function forgetRegion(key) {
  if (!key) return;
  try {
    await api("/api/artist-regions/forget", { method: "POST", body: JSON.stringify({ artist: key }) });
    await loadRegions(true);
  } catch (e) {
    const body = $("#orgRegionBody");
    if (body) body.innerHTML = `<span style="color:#b03030">${esc(e.message || tr("删除失败"))}</span>`;
  }
}

async function runRegionCheck() {
  const btn = $("#btnRegionCheck");
  const body = $("#orgRegionBody");
  if (btn) { btn.disabled = true; btn.textContent = tr("正在识别…"); }
  try {
    const r = await api("/api/artist-regions/check", { method: "POST", body: "{}" });
    if (body) body.innerHTML = tr("已开始识别。每个艺人约一秒，进度在右下角任务栏看。");
    if (r && r.job) {
      watchJob(r.job, false, () => { orgRegionsCache = null; loadRegions(true); });
    }
  } catch (e) {
    if (body) body.innerHTML = `<span style="color:#b03030">${esc(e.message || tr("启动失败"))}</span>`;
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("识别歌手地区"); }
  }
}

