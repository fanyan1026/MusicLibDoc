(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { esc, API_BASE, api, toast } = MLD.core;
const { tr, trServer, trFixDetails, trJobResult, trApiItem, trJobTitle, trJobMessage, trAction, trJobLog } = MLD.i18n;

function fmtTimeCS(sec) {
  const cs = Math.max(0, Math.round((Number(sec) || 0) * 100));
  return String(Math.floor(cs / 6000)).padStart(2, "0") + ":" +
    String(Math.floor(cs / 100) % 60).padStart(2, "0") + "." + String(cs % 100).padStart(2, "0");
}

function offsetLabel(ms) {
  const value = (Number(ms) || 0) / 1000;
  return (value > 0 ? "+" : "") + tr("{n} 秒", { n: value.toFixed(1) });
}

/* ---------------- 任务面板 ---------------- */
const JOB_FINAL = ["done", "error", "cancelled"];

function jobPct(j) {
  // 完成的任务一律显示满格：单曲写入等没有明确 total 的任务，
  // 若只按 progress/total 计算会永远停在 0%，看起来像没结束。
  if (j.status === "done") return 100;
  return j.total ? Math.min(100, Math.round(j.progress / j.total * 100)) : 0;
}

function renderJobList(running, queued) {
  const box = $("#jobList");
  const items = [...(running || []), ...(queued || [])];
  if (!items.length) {
    box.classList.add("hidden");
    box.innerHTML = "";
    return;
  }
  box.classList.remove("hidden");
  box.innerHTML = items.map(j => {
    const pct = jobPct(j);
    const queuedThis = j.status === "queued";
    const noTotalRunning = j.status === "running" && !j.total;
    const tag = queuedThis ? tr("排队 {n}", { n: j.queue_pos || "" }) :
      (j.status === "cancelling" ? tr("取消中") : (noTotalRunning ? tr("处理中") : `${pct}%`));
    return `<div class="job-row" data-id="${esc(j.id)}">
      <span class="jr-title">${queuedThis ? "" : '<span class="spin"></span>'}${esc(trJobTitle(j) || "")}</span>
      <span class="jr-stage muted">${esc(queuedThis ? trJobMessage(j) || tr("排队中") : tr(j.stage || ""))}</span>
      <span class="jr-count">${esc(tag)}</span>
      <button class="mini danger jr-cancel" data-id="${esc(j.id)}">${tr("取消")}</button>
    </div>`;
  }).join("");
  box.querySelectorAll(".jr-cancel").forEach(btn => {
    btn.addEventListener("click", async () => {
      btn.disabled = true;
      try {
        const r = await MLD.net.api("/api/job/cancel", { method: "POST", body: JSON.stringify({ id: btn.dataset.id }) });
        const message = r.message_code
          ? trApiItem({ error_code: r.message_code, error_params: r.message_params, error: r.message })
          : (r.message ? trServer(r.message) : tr("已请求取消"));
        toast(message, "ok");
      } catch (e) {
        toast(e.message, "err");
      } finally {
        btn.disabled = false;
      }
    });
  });
}

async function pollJobs() {
  let d;
  try {
    d = await MLD.net.api("/api/jobs");
  } catch (e) {
    return;
  }
  renderJobList(d.running, d.queued);
  return d;
}

/* 扫描进行中时锁住「扫描 / 全自动」按钮：连点只会堆出一串重复扫描，
   后端现在也会对重复扫描返回 409，这里先在前端挡住。 */
function setScanBusy(on, label) {
  const scan = $("#btnScan"), auto = $("#btnAuto");
  if (scan) {
    scan.disabled = !!on;
    scan.textContent = on ? (label || tr("扫描中…")) : tr("扫描音乐库");
  }
  if (auto) auto.disabled = !!on;
}

// 扫描/全自动按钮的锁定状态由所有正在被跟随的任务共同决定。
// 以前只看全局 S.jobKind：扫描中点一次候选检索，扫描完成后按钮会永久卡在禁用态。
// 这些任务类型都占用后端的扫描槽位（ScanJobBusy），只要有一个在跑，再点扫描
// 只会拿到 409，所以按钮必须一起锁住。download / cue_tag 也在 NewJob 里置了
// HoldsScanSlot（下载要独占扫描槽位），漏加就会出现「按钮能点、后端 409」。
const SCAN_SLOT_KINDS = ["scan", "auto", "watchscan", "fix", "organize", "cue", "cue_tag", "download"];
function syncScanBusy() {
  // 本地跟随的任务 + 后端全局槽位占用：另一台设备/另一个浏览器启动扫描或下载时，
  // 本页面没有对应的 watcher，只看本地会把按钮放出来，点下去就是 409。
  const local = (S.jobWatchers || []).filter(w => !w.done &&
    SCAN_SLOT_KINDS.includes(w.kind));
  const scanning = local.some(w => w.kind === "scan" || w.kind === "auto" || w.kind === "watchscan");
  // 占槽位的也可能是下载/整理，此时显示「任务进行中」，不要谎称正在扫描。
  setScanBusy(local.length > 0 || !!S.scanBusyRemote, scanning ? tr("扫描中…") : tr("任务进行中…"));
}

/* 跨客户端扫描槽位探测：本页面没有跟随任何任务时，1 秒轮询是停的，看不到别的
   浏览器/设备启动的扫描或下载。这里低频读后端全局 scan_busy，只更新按钮可用性，
   不渲染别人的任务（它们的日志/进度不属于当前页面）。 */
let _scanBusyTimer = null;
function ensureScanBusyPoll() {
  if (_scanBusyTimer) return;
  _scanBusyTimer = setInterval(async () => {
    if (document.hidden || liveWatchers().length) return; // 本地任务由 1 秒轮询顺带更新
    try {
      const d = await MLD.net.api("/api/jobs");
      const next = !!(d && d.scan_busy);
      if (next !== !!S.scanBusyRemote) {
        S.scanBusyRemote = next;
        syncScanBusy();
      }
    } catch (e) { /* 网络抖动忽略，下次再试 */ }
  }, 4000);
}

// 关闭按钮的可见性只看当前显示的任务：正在跑时藏起来（避免把进度条关掉后再也
// 找不到入口），排队/已结束时显示。以前每次 watchJob 都无条件隐藏、finish 又
// 无条件显示，多个任务并发时按钮会来回闪，而且旧任务还在跑时用户关不掉任务条。
function syncJobClose() {
  const el = $("#jobClose");
  if (!el || !el.style) return;
  const busy = !!(S.job && (S.job.status === "running" || S.job.status === "cancelling"));
  el.style.display = busy ? "none" : "";
}

/* 全局任务轮询：所有跟随者共用一次 /api/jobs。
   以前每个 watcher 各起一个 1 秒定时器并各自重绘任务列表：扫描 + 全自动并发时
   每秒要发 2 次 /api/jobs（后端每次都要快照全部任务与日志），任务列表 DOM 每秒
   被整体重写 2 次。现在只保留一个定时器，一次请求分发给所有 watcher。 */
let _jobPollTimer = null;
let _jobPollBusy = false;

function liveWatchers() {
  return (S.jobWatchers || []).filter(w => !w.done);
}

function ensureJobPoller() {
  if (_jobPollTimer) return;
  if (!liveWatchers().length) return;
  _jobPollTimer = setInterval(pollWatchersOnce, 1000);
  S.pollTimer = _jobPollTimer;
  pollWatchersOnce();
}

function stopJobPollerIfIdle() {
  if (liveWatchers().length) return;
  if (_jobPollTimer) {
    clearInterval(_jobPollTimer);
    _jobPollTimer = null;
    S.pollTimer = null;
  }
}

async function pollWatchersOnce() {
  if (_jobPollBusy) return;
  _jobPollBusy = true;
  try {
    const live = liveWatchers();
    if (!live.length) return;
    let d = null;
    try { d = await MLD.net.api("/api/jobs"); } catch (e) { d = null; }
    if (d) renderJobList(d.running, d.queued);
    if (d) {
      S.scanBusyRemote = !!d.scan_busy;
      syncScanBusy();
    }
    const running = (d && d.running) || [];
    const queued = (d && d.queued) || [];
    for (const w of live) {
      if (w.done) continue;
      let j = running.find(x => x.id === w.id) || queued.find(x => x.id === w.id) || null;
      if (!j) {
        // 不在运行/排队列表里：任务可能已经结束被摘掉，单独取一次终态与 summary。
        try {
          j = await MLD.net.api("/api/job?id=" + encodeURIComponent(w.id));
        } catch (e) {
          j = null;
        }
      }
      if (j) {
        w.fails = 0;
        await applyWatcherJob(w, j);
        continue;
      }
      // 两条请求都拿不到：连续失败到 5 次就以错误终态收尾，别让调用方永远等。
      w.fails++;
      if (w.fails >= 5) finishWatcherWithError(w);
    }
  } finally {
    _jobPollBusy = false;
    stopJobPollerIfIdle();
  }
}

async function applyWatcherJob(w, j) {
  if (w.done || !j) return;
  w.last = j;
  if (w.id === S.jobId) renderJob(j);
  // 匹配过程中静默更新当前列表：只改动已命中的专辑卡片，不弹提示、不整库拉取。
  if (w.kind === "resolve") {
    const liveChanged = MLD.actions.applyLiveResolveItems(j, w);
    if (liveChanged && (S.view === "albums" || S.view === "detail")) MLD.actions.renderMainKeepScroll();
  }
  if (JOB_FINAL.includes(j.status)) await finishWatcher(w, j);
}

// 收尾时的曲库刷新闸门：多个任务接连结束（扫描完紧接全自动、批量修复分批落库）
// 时，每个任务都拉一遍 /api/library + /api/tracks，会触发多次整库视图重建。
// 这里保证 1.5 秒内只真正刷一次；窗口内的请求合并成一次尾部刷新，最后那笔改动
// 不会被丢掉，只是晚一点可见。
let _libRefreshAt = 0;
let _libRefreshPending = null;
const LIB_REFRESH_GAP_MS = 1500;

function scheduleLibRefresh() {
  const wait = LIB_REFRESH_GAP_MS - (Date.now() - _libRefreshAt);
  if (wait <= 0) {
    _libRefreshAt = Date.now();
    return MLD.settings.refreshData();
  }
  if (_libRefreshPending) return _libRefreshPending.promise;
  let resolveFn = null;
  const promise = new Promise(res => { resolveFn = res; });
  const timer = setTimeout(() => {
    _libRefreshPending = null;
    _libRefreshAt = Date.now();
    MLD.settings.refreshData().then(resolveFn, resolveFn);
  }, wait);
  _libRefreshPending = { promise, timer };
  return promise;
}

async function finishWatcher(w, j) {
  if (w.done) return;
  w.done = true;
  S.jobWatchers = (S.jobWatchers || []).filter(x => x !== w);
  if (w.id === S.jobId) {
    const next = liveWatchers().find(x => x.last);
    if (next) {
      S.jobId = next.id;
      S.jobKind = next.kind;
      renderJob(next.last);
    } else {
      // 没有后继任务时必须清空，否则任何重绘都会把任务条重新顶出来。
      S.jobId = null;
      S.jobKind = "";
    }
  }
  syncScanBusy();
  syncJobClose();
  const kind = j.kind || w.kind || "";
  // 查询类任务不改曲库，没必要为了渲染弹窗再全量拉一遍曲库。
  if (!["candidates", "album_versions", "album_preview", "artist_aliases", "region"].includes(kind)) {
    await scheduleLibRefresh();
    // 扫描 / 自动入库 / 整理 / CUE 分割或补标签都会改变待整理目录里的文件。
    // 任务收尾后把整理预览标成过期，避免用户回到待整理页还看到切分前的旧行。
    if (["scan", "auto", "watchscan", "resolve", "organize", "cue"].includes(kind)
        && typeof MLD.organize?.orgMarkPreviewStale === "function") MLD.organize.orgMarkPreviewStale();
    // 修复任务：补抬头这类改动只落在单曲记录上，整库刷新偶尔会慢一拍；
    // 直接按 summary.applied 里的 id 拉最新记录就地刷新，点完立刻能看到问题消失。
    const done = ((j.summary || {}).applied || []).filter(a => a && a.id);
    if (done.length) {
      const ids = Array.from(new Set(done.map(a => a.id)));
      const views = await Promise.all(ids.map(id =>
        MLD.net.api("/api/track?id=" + encodeURIComponent(id)).then(r => r.track).catch(() => null)));
      views.forEach(v => MLD.main.patchLocalTrack(v));
      MLD.main.renderMain();
      if (S.view === "detail") MLD.detail.renderDetail();
      if (S.statKind && S.view === "tracks") MLD.library.renderTrackResults();
    }
  }
  await pollJobs();
  // 自动匹配专辑按静默模式收尾：列表已经随 live_items 逐条刷新，
  // 不再弹「已匹配 X 张」打断操作；只有失败才保留错误提示。
  const quietResolve = kind === "resolve" && (j.status === "done" || j.status === "cancelled");
  if (!w.silent && !quietResolve) {
    let msg = { done: tr("任务完成"), cancelled: tr("任务已取消") }[j.status] || tr("任务失败");
    // 自动匹配：显示成功/未命中数量，未命中保持未匹配（见后端注释）。
    if (kind === "resolve" && (j.status === "done" || j.status === "cancelled")) {
      const sum = j.summary || {};
      const ok = sum.matched || 0, bad = sum.failed || 0;
      msg = tr("已匹配 {ok} 张，{bad} 张未命中；未命中的保持未匹配，可手动选版本或按单曲补缺", { ok, bad });
      if (j.status === "cancelled") msg = tr("已取消匹配（已匹配 {ok} 张已保存）：{msg}", { ok, msg });
    }
    if (j.status === "error") {
      const lastErr = (j.logs || []).filter(l => l.level === "error" || l.l === "error").pop();
      if (lastErr) {
        const detail = trJobLog(lastErr);
        if (detail) msg += tr("：{detail}", { detail });
      } else if (j.stage) msg += tr("：{detail}", { detail: tr(j.stage) });
    }
    toast(msg, j.status === "error" ? "err" : "ok");
  }
  // 查询类任务的完成回调：把 summary 交回调用方渲染弹窗（候选/版本/预览）。
  if (w.onDone) {
    try { w.onDone(j); } catch (e) { console.error(tr("任务完成回调失败"), e); }
  }
}

// 连续 5 次拿不到进度：构造一个错误终态收尾，让查询 Promise 结束、扫描按钮恢复。
function finishWatcherWithError(w) {
  if (w.done) return;
  const message = tr("任务进度获取失败，任务可能仍在后台运行");
  const j = Object.assign({}, w.last || {}, {
    kind: w.kind,
    status: "error",
    stage: message,
    message,
    logs: ((w.last && w.last.logs) || []).concat([{ level: "error", t: new Date().toLocaleTimeString(), m: message }]),
  });
  w.done = true;
  w.last = j;
  S.jobWatchers = (S.jobWatchers || []).filter(x => x !== w);
  if (w.id === S.jobId) {
    const next = liveWatchers().find(x => x.last);
    if (next) {
      S.jobId = next.id;
      S.jobKind = next.kind;
      renderJob(next.last);
    } else {
      S.jobId = null;
      S.jobKind = "";
    }
    renderJob(j);
  }
  syncScanBusy();
  syncJobClose();
  toast(message, "warn");
  if (w.onDone) {
    try { w.onDone(j); } catch (err) { console.error(tr("任务失败回调失败"), err); }
  }
}

// 每个任务有独立跟随者，避免后提交的任务清掉前一个任务的进度，
// 也避免查询弹窗等不到自己的 summary 而一直转圈；轮询本身由全局定时器统一发起。
function watchJob(job, silent, onDone) {
  if (!job || !job.id) return;
  const existing = (S.jobWatchers || []).find(w => !w.done && w.id === job.id);
  if (existing) {
    // 页面刷新恢复出来的跟随者没有回调；后续调用方补上，不必重复轮询。
    if (typeof onDone === "function") existing.onDone = onDone;
    // 收尾提示按「最近一次跟随」的意图走：先静默跟随、后又非静默调用同一个任务
    // 时应该能弹提示（反之不该弹），否则行为取决于第一次调用，容易与调用方预期不符。
    if (typeof silent === "boolean") existing.silent = !!silent;
    return;
  }
  const w = { id: job.id, kind: job.kind || "", silent: !!silent,
              onDone: typeof onDone === "function" ? onDone : null,
              done: false, fails: 0, last: job, liveSeen: new Set() };
  S.jobWatchers.push(w);
  S.jobId = job.id;
  S.jobKind = w.kind;
  syncScanBusy();
  $("#jobbar").classList.remove("hidden");
  $("#jobbarSlot").classList.remove("hidden");
  renderJob(job);
  ensureJobPoller();
}

async function cancelJob() {
  if (!S.jobId) return;
  const btn = $("#jobCancel");
  btn.disabled = true;
  btn.textContent = tr("取消中…");
  try {
    const r = await MLD.net.api("/api/job/cancel", { method: "POST", body: JSON.stringify({ id: S.jobId }) });
    const message = r.message_code
      ? trApiItem({ error_code: r.message_code, error_params: r.message_params, error: r.message })
      : (r.message ? trServer(r.message) : tr("已请求取消"));
    toast(message, "ok");
  } catch (e) {
    toast(e.message, "err");
  } finally {
    btn.disabled = false;
    btn.textContent = tr("取消任务");
  }
}

function renderJob(j) {
  S.job = j;
  const busy = j.status === "running" || j.status === "cancelling";
  const queued = j.status === "queued";
  const pct = jobPct(j);
  const indeterminate = busy && !j.total;
  $("#jobTitle").innerHTML = `${busy || queued ? '<span class="spin"></span>' : ""}${esc(trJobTitle(j) || "")}`;
  const stageMap = { done: tr("已完成"), error: tr("失败"), cancelled: tr("已取消"), cancelling: tr("正在取消…"), queued: tr("排队中") };
  $("#jobStage").textContent = stageMap[j.status] || tr(j.stage || "");
  const elapsed = Number(j.elapsed) || 0;
  let count = j.total ? `${j.progress}/${j.total} · ${pct}% · ${elapsed}s` : `${elapsed}s`;
  if (queued && j.queue_pos) count += tr(" · 前面还有 {n} 个任务", { n: j.queue_pos - 1 });
  $("#jobCount").textContent = count;
  $("#jobBar").classList.toggle("indeterminate", indeterminate);
  $("#jobBar").style.width = indeterminate ? "" : (queued ? 0 : pct) + "%";
  $("#jobMsg").textContent = trJobMessage(j);
  const cancelBtn = $("#jobCancel");
  cancelBtn.style.display = (busy || queued) ? "" : "none";
  cancelBtn.disabled = j.status === "cancelling";
  $("#jobLog").innerHTML = (j.logs || []).map(l =>
    `<div class="l-${esc(l.l)}">${esc(l.t)} ${esc(trJobLog(l))}</div>`).join("");
  const sum = j.summary || {};
  const finished = JOB_FINAL.includes(j.status);
  const bits = [];
  if (j.kind === "scan" || sum.reused != null) {
    if (sum.reused != null) bits.push(tr("复用 {n}", { n: sum.reused }));
    if (sum.checked != null) bits.push(tr("重检 {n}", { n: sum.checked }));
    if (sum.added != null) bits.push(tr("新增 {n}", { n: sum.added }));
    if (sum.removed) bits.push(tr("移除 {n}", { n: sum.removed }));
    if (sum.instrumental) bits.push(tr("纯音乐 {n}", { n: sum.instrumental }));
    if (sum.cover_failed) bits.push(tr("封面落盘失败 {n}", { n: sum.cover_failed }));
    if (sum.skipped_count) bits.push(tr("目录读取失败 {n}", { n: sum.skipped_count }));
    if (sum.full) bits.push(tr("全量模式"));
  }
  if (j.kind === "verify") {
    const thisRun = sum.this_run != null ? sum.this_run :
      ((sum.ok || 0) + (sum.warn || 0) + (sum.wrong || 0) + (sum.unknown || 0));
    if (thisRun) bits.push(tr("本次比对 {n}", { n: thisRun }));
    if (sum.ok) bits.push(tr("相似 {n}", { n: sum.ok }));
    if (sum.warn) bits.push(tr("偏低 {n}", { n: sum.warn }));
    if (sum.wrong) bits.push(tr("疑似错配 {n}", { n: sum.wrong }));
    if (sum.unknown) bits.push(tr("未核对 {n}", { n: sum.unknown }));
    // skipped 在 verify 里是「沿用上次」的数量（number），在其它任务里是明细数组。
    // 同一字段两种语义，渲染必须按类型分支；新任务请下发 skipped_count /
    // skipped_items，这里优先读新键，旧任务按类型兜底。
    const skippedCount = sum.skipped_count != null ? Number(sum.skipped_count) :
      (typeof sum.skipped === "number" ? sum.skipped : 0);
    if (skippedCount > 0) bits.push(tr("沿用上次 {n}", { n: skippedCount }));
    if (sum.count != null) bits.push(tr("共 {n} 条", { n: sum.count }));
    if (sum.workers) bits.push(tr("{n} 线程", { n: sum.workers }));
  }
  if (sum.doubt_count) bits.push(tr("时间轴存疑 {n}", { n: sum.doubt_count }));
  if (sum.aligned) bits.push(tr("整张对齐 {n}", { n: sum.aligned }));
  // 扫描类任务用 warning 下发「未发现音频文件 / 旧记录已保留」这类必须让
  // 用户看到的信息；以前只写进日志，任务条显示「0 首」看不出异常。
  if (sum.warning) bits.push(trServer(String(sum.warning)));
  if (finished && sum.dry_run) bits.push(tr("仅预检：没有写入任何文件（取消勾选「仅预检不写入」才会真正修改）"));
  const rows = [];
  // 结果行详情带 reason_code 时按码本地化（新任务），旧数据继续回退中文原文。
  const appliedDetail = a => a.reason_code
    ? trApiItem({ error_code: a.reason_code, error_params: a.reason_params, error: a.detail || a.details })
    : trFixDetails(a.detail || a.details || (a.source ? tr("{source} · {score} 分", { source: a.source, score: a.score }) : ""));
  (sum.applied || []).slice(0, 80).forEach(a => rows.push(`<tr><td>${esc(a.action_code ? trAction(a.action_code, a.label || a.action || tr("修复")) : trServer(a.label || a.action || tr("修复")))}</td><td>${esc(a.name)}</td><td>${esc(appliedDetail(a))}</td></tr>`));
  (sum.failed || []).forEach(a => rows.push(`<tr><td style="color:var(--red)">${tr("失败")}</td><td>${esc(a.name || a.id)}</td><td>${esc(trJobResult(a))}</td></tr>`));
  const skippedRows = Array.isArray(sum.skipped_items) ? sum.skipped_items :
    (Array.isArray(sum.skipped) ? sum.skipped : []);
  skippedRows.slice(0, 30).forEach(a => rows.push(`<tr><td style="color:var(--amber)">${a.verdict === "doubt" ? tr("存疑") : tr("跳过")}</td><td>${esc(a.name || a.id)}</td><td>${esc(trJobResult(a))}</td></tr>`));
  const hasRows = rows.length > 0;
  const skippedDirs = (j.kind === "scan" || j.kind === "watchscan" || sum.reused != null) &&
    Array.isArray(sum.skipped_dirs) ? sum.skipped_dirs : [];
  const skippedDirsTotal = Number(sum.skipped_dirs_total || skippedDirs.length);
  // 完整目录清单放在折叠块里，不塞进表格逐行渲染；summary 只带前 200 条，
  // 被截断的部分只能从 /api/scan/skipped 下载（和目录体检的下载入口一致）。
  const skippedDirsLink = skippedDirsTotal > skippedDirs.length ?
    ` <a href="${API_BASE}/api/scan/skipped?job_id=${encodeURIComponent(j.id)}" download>${tr("下载完整清单")}</a>` : "";
  const skippedDirsSuffix = skippedDirsTotal > skippedDirs.length
    ? tr("，仅显示前 {n} 个", { n: skippedDirs.length })
    : tr("，点击展开完整清单");
  const skippedDirsBlock = skippedDirs.length ?
    `<details style="margin-top:8px"><summary>${tr("读取失败目录（共 {n} 个{suffix}）", { n: skippedDirsTotal, suffix: skippedDirsSuffix })}</summary><pre style="white-space:pre-wrap;word-break:break-all">${esc(skippedDirs.join("\n"))}</pre>${skippedDirsLink}</details>` : "";
  // 可疑空根：上次有曲目、本次整根 0 首。旧记录被保留，必须让用户知道
  // 「页面显示 0 首」不等于「曲库已被清空」。
  const emptyRoots = Array.isArray(sum.empty_roots) ? sum.empty_roots : [];
  const emptyRootsBlock = emptyRoots.length ?
    `<details style="margin-top:8px"><summary style="color:var(--amber)">${tr("可疑空根（共 {n} 个，旧记录已保留）", { n: emptyRoots.length })}</summary><pre style="white-space:pre-wrap;word-break:break-all">${esc(emptyRoots.join("\n"))}</pre></details>` : "";
  if (finished && (hasRows || bits.length || skippedDirsBlock || emptyRootsBlock)) {
    $("#jobResult").classList.remove("hidden");
    $("#jobResult").innerHTML =
      (bits.length ? `<div class="muted" style="font-size:12px;margin-bottom:6px">${bits.join(" · ")}</div>` : "") +
      (hasRows ? `<table><thead><tr><th>${tr("动作")}</th><th>${tr("曲目")}</th><th>${tr("结果")}</th></tr></thead><tbody>${rows.join("")}</tbody></table>` : "") +
      skippedDirsBlock + emptyRootsBlock;
  } else {
    $("#jobResult").classList.add("hidden");
    $("#jobResult").innerHTML = "";
  }
  if (S.jobDetailOpen) renderJobDetail(j);
  syncJobClose();
  MLD.actions.syncJobbarSpace();
}

/* ---------------- 任务详情 ---------------- */

function jobStatusText(j) {
  return {
    queued: tr("排队中"), running: tr("进行中"), cancelling: tr("取消中"),
    done: tr("已完成"), error: tr("失败"), cancelled: tr("已取消")
  }[j.status] || (j.status || "-");
}

function jobDetailCell(k, v) {
  return `<div class="job-detail-cell"><div class="k">${esc(k)}</div><div class="v">${esc(v == null || v === "" ? "-" : String(v))}</div></div>`;
}

function renderJobDetail(j) {
  if (!j) return;
  const pct = jobPct(j);
  const countText = j.total ? `${j.progress || 0}/${j.total}（${pct}%）` : `${j.progress || 0}`;
  const queuePos = j.status === "queued" && j.queue_pos ? tr("第 {n} 位", { n: j.queue_pos }) : "-";
  const meta = [
    [tr("任务"), trJobTitle(j) || "-"],
    [tr("状态"), jobStatusText(j)],
    [tr("阶段"), tr(j.stage || "-")],
    [tr("进度"), countText],
    [tr("已用时间"), tr("{n} 秒", { n: j.elapsed || 0 })],
    [tr("任务类型"), j.kind || "-"],
    [tr("排队位置"), queuePos],
    [tr("任务 ID"), j.id || "-"],
  ].map(([k, v]) => jobDetailCell(k, v)).join("");
  const result = $("#jobResult").innerHTML.trim();
  const queue = $("#jobList").innerHTML.trim();
  const logs = $("#jobLog").innerHTML.trim();
  const logCount = (j.logs || []).length;
  const summaryText = JSON.stringify(j.summary || {}, null, 2);
  const failedRows = Array.isArray(j.summary?.failed) ? j.summary.failed : [];
  const failedMap = j.summary?.failed_detail && typeof j.summary.failed_detail === "object" ? Object.keys(j.summary.failed_detail) : [];
  const retryCount = failedRows.length || failedMap.length;
  $("#jobModalTitle").textContent = tr("任务详情");
  $("#jobModalSub").textContent = `${j.id || ""} · ${j.kind || ""}`;
  $("#jobModalBody").innerHTML = `
    <div class="job-detail-grid">${meta}</div>
    ${j.message ? `<div class="job-detail-sec">${tr("当前消息")}</div><div class="hint">${esc(trJobMessage(j))}</div>` : ""}
    <div class="job-detail-sec" style="display:flex;align-items:center;justify-content:space-between;gap:10px">
      <span>${tr("结果汇总")}${retryCount ? tr(" · {n} 项失败", { n: retryCount }) : ""}</span>
      ${retryCount ? `<button class="mini danger" id="jobRetryFailed">${tr("只重试失败项")}</button>` : ""}
    </div>
    <div class="job-result">${result || `<div class="job-detail-empty">${tr("暂无结果汇总")}</div>`}</div>
    <div class="job-detail-sec">${tr("任务队列")}</div>
    <div class="job-list">${queue || `<div class="job-detail-empty">${tr("当前没有其他排队任务")}</div>`}</div>
    <div class="job-detail-sec">${tr("运行日志（{n} 条）", { n: logCount })}</div>
    <div class="job-log">${logs || `<div class="job-detail-empty">${tr("暂无日志")}</div>`}</div>
    <details class="job-json">
      <summary>${tr("原始汇总数据")}</summary>
      <pre>${esc(summaryText)}</pre>
    </details>`;
  const retry = $("#jobRetryFailed");
  if (retry) retry.addEventListener("click", async () => {
    retry.disabled = true;
    retry.textContent = tr("提交中…");
    try {
      const d = await MLD.net.api("/api/job/retry", { method: "POST", body: JSON.stringify({ id: j.id }) });
      // 后端可能只回 {ok, id, message}，不能直接当任务快照渲染（会立刻显示空标题/
      // 未知状态）。与 startJob 一样走「拿到 id 再 watchJob」：先给一个排队占位，
      // 真正的状态由轮询补齐。
      if (!d || !d.id) throw new Error(tr("后端没有返回任务 ID"));
      toast(tr("已提交失败项重试"), "ok");
      watchJob(Object.assign({
        status: "queued", kind: j.kind,
        title: tr("{title}（重试失败项）", { title: trJobTitle(j) || tr("任务") }),
      }, d), false);
    } catch (e) {
      toast(tr("重试失败：{msg}", { msg: e.message }), "err");
      retry.disabled = false;
      retry.textContent = tr("只重试失败项");
    }
  });
}

function openJobDetail() {
  if (!S.job) return;
  S.jobDetailOpen = true;
  renderJobDetail(S.job);
  $("#jobModal").classList.remove("hidden");
}

function closeJobDetail() {
  S.jobDetailOpen = false;
  $("#jobModal").classList.add("hidden");
}

// 曲库内容签名：任意一次成功刷新后同步，供自动刷新判断后端是否真的变了。

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.jobs。 */
MLD.jobs = MLD.jobs || {};
Object.assign(MLD.jobs, {
  renderJobList, pollJobs, setScanBusy, syncScanBusy, fmtTimeCS, offsetLabel,
  watchJob, cancelJob, renderJob, renderJobDetail,
  openJobDetail, closeJobDetail, ensureScanBusyPoll,
});
})(window.MLD = window.MLD || {});
