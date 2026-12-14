/* 原生 ES module 构建产物（源：web-src/08-jobs.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./06b-download-fix.esm.js";

/*
 * @export jobs: JOB_FINAL, applyWatcherJob, ensureJobPoller, fmtTimeCS, liveWatchers, offsetLabel, syncJobClose
 * @import actions: applyLiveResolveItems, renderMainKeepScroll
 * @import dom: $
 * @import i18n: tr
 * @import net: api
 * @import cmd: on, run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $ } from "./01-core.esm.js";
import { applyLiveResolveItems, renderMainKeepScroll } from "./06b-download-fix.esm.js";

const S = MLD.state;

export function fmtTimeCS(sec) {
  const cs = Math.max(0, Math.round((Number(sec) || 0) * 100));
  return String(Math.floor(cs / 6000)).padStart(2, "0") + ":" +
    String(Math.floor(cs / 100) % 60).padStart(2, "0") + "." + String(cs % 100).padStart(2, "0");
}

export function offsetLabel(ms) {
  const value = (Number(ms) || 0) / 1000;
  return (value > 0 ? "+" : "") + tr("{n} 秒", { n: value.toFixed(1) });
}

/* ---------------- 任务面板 ---------------- */
export const JOB_FINAL = ["done", "error", "cancelled"];

// jobPct 已下沉到 01-core（任务列表/详情/气泡三段都要它，留在本段会连成环）。

// 关闭按钮的可见性只看当前显示的任务：正在跑时藏起来（避免把进度条关掉后再也
// 找不到入口），排队/已结束时显示。以前每次 watchJob 都无条件隐藏、finish 又
// 无条件显示，多个任务并发时按钮会来回闪，而且旧任务还在跑时用户关不掉任务条。
export function syncJobClose() {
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

export function liveWatchers() {
  return (S.jobWatchers || []).filter(w => !w.done);
}

export function ensureJobPoller() {
  if (_jobPollTimer) return;
  if (!MLD.cmd.run("jobs.liveWatchers").length) return;
  _jobPollTimer = setInterval(pollWatchersOnce, 1000);
  S.pollTimer = _jobPollTimer;
  pollWatchersOnce();
}

function stopJobPollerIfIdle() {
  if (MLD.cmd.run("jobs.liveWatchers").length) return;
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
    const live = MLD.cmd.run("jobs.liveWatchers");
    if (!live.length) return;
    let d = null;
    try { d = await MLD.net.api("/api/jobs"); } catch (e) { d = null; }
    if (d) MLD.cmd.run("jobs.renderJobList", d.running, d.queued);
    if (d) {
      S.scanBusyRemote = !!d.scan_busy;
      MLD.cmd.run("jobs.syncScanBusy");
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
      if (w.fails >= 5) MLD.cmd.run("jobs.finishWatcherWithError", w);
    }
  } finally {
    _jobPollBusy = false;
    stopJobPollerIfIdle();
  }
}

export async function applyWatcherJob(w, j) {
  if (w.done || !j) return;
  w.last = j;
  if (w.id === S.jobId) MLD.cmd.run("jobs.renderJob", j);
  // 匹配过程中静默更新当前列表：只改动已命中的专辑卡片，不弹提示、不整库拉取。
  if (w.kind === "resolve") {
    const liveChanged = applyLiveResolveItems(j, w);
    if (liveChanged && (S.view === "albums" || S.view === "detail")) renderMainKeepScroll();
  }
  if (JOB_FINAL.includes(j.status)) await MLD.cmd.run("jobs.finishWatcher", w, j);
}

/* 任务轮询：列表、定时器、跟随者分发。扫描槽位在 08-jobs2 里，本段加载在其后。 */

// 任务族内部互相调用，登记成命令后各自只依赖 MLD.cmd。
MLD.cmd.on("jobs.liveWatchers", liveWatchers);
MLD.cmd.on("jobs.ensureJobPoller", ensureJobPoller);
MLD.cmd.on("jobs.syncJobClose", syncJobClose);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.jobs = MLD.jobs || {};
Object.assign(MLD.jobs, { JOB_FINAL, applyWatcherJob, ensureJobPoller, fmtTimeCS, liveWatchers, offsetLabel, syncJobClose });
