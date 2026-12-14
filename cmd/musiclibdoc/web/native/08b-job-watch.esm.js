/* 原生 ES module 构建产物（源：web-src/08b-job-watch.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02b1-library-track-stats.esm.js";
import "./08a2-job-list.esm.js";
import "./08b1-lib-refresh.esm.js";
import "./09b-organize.esm.js";

/*
 * @export jobs: cancelJob, finishWatcher, watchJob
 * @import core: api, toast
 * @import dom: $
 * @import i18n: tr, trApiItem, trJobLog, trServer
 * @import jobs: pollJobs, scheduleLibRefresh
 * @import library: renderTrackResults

 * @import organize: orgMarkPreviewStale
 * @import cmd: on, run
 * @import cmd: on, run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr, trApiItem, trJobLog, trServer } = MLD.i18n;import { $, api, toast } from "./01-core.esm.js";
import { renderTrackResults } from "./02b1-library-track-stats.esm.js";
import { pollJobs } from "./08a2-job-list.esm.js";
import { scheduleLibRefresh } from "./08b1-lib-refresh.esm.js";

const S = MLD.state;

export async function finishWatcher(w, j) {
  if (w.done) return;
  w.done = true;
  S.jobWatchers = (S.jobWatchers || []).filter(x => x !== w);
  if (w.id === S.jobId) {
    const next = MLD.cmd.run("jobs.liveWatchers").find(x => x.last);
    if (next) {
      S.jobId = next.id;
      S.jobKind = next.kind;
      MLD.cmd.run("jobs.renderJob", next.last);
    } else {
      // 没有后继任务时必须清空，否则任何重绘都会把任务条重新顶出来。
      S.jobId = null;
      S.jobKind = "";
    }
  }
  MLD.cmd.run("jobs.syncScanBusy");
  MLD.cmd.run("jobs.syncJobClose");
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
        api("/api/track?id=" + encodeURIComponent(id)).then(r => r.track).catch(() => null)));
      views.forEach(v => MLD.cmd.run("main.patchLocalTrack", v));
      MLD.cmd.run("main.render");
      if (S.view === "detail") MLD.cmd.run("detail.renderDetail");
      if (S.statKind && S.view === "tracks") renderTrackResults();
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

// 连续 5 次拿不到进度的错误收尾在 08b1a（加载晚于本段），此处只做跟随与收尾。

// 每个任务有独立跟随者，避免后提交的任务清掉前一个任务的进度，
// 也避免查询弹窗等不到自己的 summary 而一直转圈；轮询本身由全局定时器统一发起。
export function watchJob(job, silent, onDone) {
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
  MLD.cmd.run("jobs.syncScanBusy");
  $("#jobbar").classList.remove("hidden");
  $("#jobbarSlot").classList.remove("hidden");
  MLD.cmd.run("jobs.renderJob", job);
  MLD.cmd.run("jobs.ensureJobPoller");
}

export async function cancelJob() {
  if (!S.jobId) return;
  const btn = $("#jobCancel");
  btn.disabled = true;
  btn.textContent = tr("取消中…");
  try {
    const r = await api("/api/job/cancel", { method: "POST", body: JSON.stringify({ id: S.jobId }) });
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

/* 任务跟随者：收尾、启动跟随与取消（错误兜底见 08b1a）。 */
// 任务进度/完成回调的入口，10 个段都在用；登记成命令解除双向依赖。
MLD.cmd.on("jobs.watch", watchJob);

// 任务族内部互相调用，登记成命令后各自只依赖 MLD.cmd。
MLD.cmd.on("jobs.finishWatcher", finishWatcher);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.jobs = MLD.jobs || {};
Object.assign(MLD.jobs, { cancelJob, finishWatcher, watchJob });
