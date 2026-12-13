/*
 * @export jobs: JOB_FINAL, applyWatcherJob, ensureJobPoller, fmtTimeCS, jobPct, liveWatchers, offsetLabel, syncJobClose
 * @import actions: applyLiveResolveItems, renderMainKeepScroll
 * @import dom: $
 * @import i18n: tr
 * @import jobs: finishWatcher, finishWatcherWithError, renderJob, syncScanBusy

 * @import net: api
 * @import cmd: run
 */
(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { tr } = MLD.i18n;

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
    if (d) MLD.cmd.run("jobs.renderJobList", d.running, d.queued);
    if (d) {
      S.scanBusyRemote = !!d.scan_busy;
      MLD.jobs.syncScanBusy();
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
        await MLD.jobs.applyWatcherJob(w, j);
        continue;
      }
      // 两条请求都拿不到：连续失败到 5 次就以错误终态收尾，别让调用方永远等。
      w.fails++;
      if (w.fails >= 5) MLD.jobs.finishWatcherWithError(w);
    }
  } finally {
    _jobPollBusy = false;
    stopJobPollerIfIdle();
  }
}

async function applyWatcherJob(w, j) {
  if (w.done || !j) return;
  w.last = j;
  if (w.id === S.jobId) MLD.jobs.renderJob(j);
  // 匹配过程中静默更新当前列表：只改动已命中的专辑卡片，不弹提示、不整库拉取。
  if (w.kind === "resolve") {
    const liveChanged = MLD.actions.applyLiveResolveItems(j, w);
    if (liveChanged && (S.view === "albums" || S.view === "detail")) MLD.actions.renderMainKeepScroll();
  }
  if (JOB_FINAL.includes(j.status)) await MLD.jobs.finishWatcher(w, j);
}

/* 任务轮询：列表、定时器、跟随者分发。扫描槽位在 08-jobs2 里，本段加载在其后。 */
MLD.jobs = MLD.jobs || {};
Object.assign(MLD.jobs, {
  fmtTimeCS, offsetLabel, jobPct, JOB_FINAL, syncJobClose,
  liveWatchers, ensureJobPoller, applyWatcherJob,
});
})(window.MLD = window.MLD || {});
