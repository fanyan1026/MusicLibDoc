(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { toast } = MLD.core;
const { tr, trServer, trApiItem, trJobLog } = MLD.i18n;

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

const { liveWatchers, syncScanBusy, syncJobClose, pollJobs, ensureJobPoller, renderJob } = MLD.jobs;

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

/* 任务跟随者：收尾、错误兜底、启动跟随与取消。 */
Object.assign(MLD.jobs, {
  watchJob, cancelJob, finishWatcher, finishWatcherWithError,
});
})(window.MLD = window.MLD || {});
