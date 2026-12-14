/* 原生 ES module 构建产物（源：web-src/06a-actions-core.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./06b3-modal-jobs.esm.js";
import "./07-modal.esm.js";

/*
 * @export actions: dryRunNow, flagTrack, hasFixable, localActionsFor, runQueryJob, startJob, syncJobbarSpace, trackById, withDryRun
 * @import actions: trackModalJob
 * @import core: api, toast
 * @import dom: $
 * @import i18n: tr, trApiItem, trServer
 * @import ui: isCurrentModalRequest
 * @import cmd: run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr, trApiItem, trServer } = MLD.i18n;import { $, api, toast } from "./01-core.esm.js";
import { trackModalJob } from "./06b3-modal-jobs.esm.js";
import { isCurrentModalRequest } from "./07-modal.esm.js";

const S = MLD.state;
/* 动作基础层：曲目查找、标记、可修动作、dry-run、任务提交。内嵌歌词两动作在 06a1。 */
export function trackById(id) {
  for (const a of (S.lib.albums || [])) {
    const t = (a.tracks || []).find(x => x.id === id);
    if (t) return t;
  }
  return S.tracks[id] || { id };
}

export async function flagTrack(id, flag, value) {
  try {
    const r = await api("/api/track/flag", {
      method: "POST", body: JSON.stringify(withDryRun({ id, flag, value }))
    });
    toast(r.message_code
      ? trApiItem({ code: r.message_code, params: r.message_params, message: r.message })
      : (trServer(r.message) || tr("已更新标记")), "ok");
    if (r.track) MLD.cmd.run("main.patchLocalTrack", r.track);
    if (S.view === "detail") MLD.cmd.run("detail.renderDetail");
    MLD.cmd.run("main.render");
    MLD.cmd.run("settings.refreshData");
  } catch (e) {
    toast(tr("标记失败：{error}", { error: e.message }), "err");
  }
}

export function localActionsFor(track) {
  const acts = new Set();
  // 「修复」只做本地确定性改动：下载/替换歌词属于下载确认流程，不能混进来。
  // manual 的问题（内嵌写入 / 内嵌导出）也不进「修复」，必须单独确认。
  (track.issues || []).forEach(i => {
    if (!i.fix || i.manual) return;
    if (i.fix === "download_lyric" || i.fix === "replace_lyric") return;
    acts.add(i.fix);
  });
  if (!S.config.rename_audio_with_lrc) acts.delete("rename_audio");
  return Array.from(acts);
}

export function hasFixable(track) {
  // 「重命名音频」开关没开时不算可修复：后端本来就会跳过它，
  // 按钮却还能点，点了只会在明细里留一条 skipped，很容易让人以为点了没生效。
  // manual 的内嵌动作也不进这里：它们有独立按钮，要单独确认。
  return (track.issues || []).some(i => i.fix && i.fix !== "download_lyric" && i.fix !== "replace_lyric" && !i.manual
    && !(i.fix === "rename_audio" && !S.config.rename_audio_with_lrc));
}

export function dryRunNow() {
  // 以页面勾选框为准：以前任务只读 S.dryRun，勾选/取消的事件一旦没同步，
  // 就会出现「没勾选仅预检、结果却还是仅预检没写入」。
  const el = $("#dryRun");
  return el ? !!el.checked : !!S.dryRun;
}

export function withDryRun(body) {
  // 必须显式传：后端 /api/fix 等接口默认是预检，
  // 以前不勾「仅预检不写入」时不带这个字段 → 后端按预检跑，界面却提示修复成功。
  body.dry_run = dryRunNow();
  // 所有写歌词的接口统一带上当前简繁/中英/抬头设置，避免手动与自动各走一套。
  if (S.zhMode) body.zh = S.zhMode;
  if (S.bi) body.bi = S.bi;
  if (!("fill_meta" in body)) body.fill_meta = true;
  return body;
}

// 任务条已经嵌进正文（不再是底部浮层），正文不再需要为它预留高度。
export function syncJobbarSpace() {
  document.documentElement.style.setProperty("--jobbar-h", "0px");
}

export async function startJob(promise, desc, onDone) {
  try {
    const job = await promise;
    if (job && job.id) MLD.cmd.run("jobs.watch", job, false, onDone);
    return job;
  } catch (e) {
    toast(tr("{desc}：{error}", { desc, error: e.message }), "err");
  }
}

// 查询类任务（候选/专辑版本/下载预览）提交后秒回，结果放在 job.summary。
// 这个函数提交任务、等它跑到终态，再把 summary 交给调用方渲染弹窗。
// 与通用的 watchJob 不同：它返回 Promise，便于沿用原有的 async/await 渲染流程。
export function runQueryJob(promise, desc, request) {
  return new Promise((resolve) => {
    promise.then(job => {
      if (!job || !job.id) return resolve({ __error__: tr("{desc}：任务未创建", { desc }) });
      // 弹窗在任务创建前就已关闭：立刻取消，别让任务条空转。
      if (request && !isCurrentModalRequest(request)) {
        api("/api/job/cancel", { method: "POST", body: JSON.stringify({ id: job.id }) }).catch(() => {});
        return resolve({ __error__: tr("任务已取消") });
      }
      trackModalJob(request, job.id);
      MLD.cmd.run("jobs.watch", job, true, (j) => {
        if (j.status === "error") {
          const logs = j.logs || [];
          const last = [...logs].reverse().find(l => l.level === "error" || l.l === "error");
          resolve({ __error__: tr((last && (last.m || last.message || last.msg)) || j.stage || j.message || tr("{desc}：任务失败", { desc })) });
        } else if (j.status === "cancelled") {
          resolve({ __error__: tr("任务已取消") });
        } else {
          resolve(j.summary || {});
        }
      });
    }).catch(e => resolve({ __error__: tr("{desc}：{error}", { desc, error: e.message }) }));
  });
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.actions。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { dryRunNow, flagTrack, hasFixable, localActionsFor, runQueryJob, startJob, syncJobbarSpace, trackById, withDryRun });
