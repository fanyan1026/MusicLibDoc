/* 原生 ES module 构建产物（源：web-src/08a-job-detail.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./06a-actions-core.esm.js";
import "./08-jobs.esm.js";
import "./08a-job-result.esm.js";
import "./08a1-job-modal.esm.js";

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 * @export jobs: renderJob
 * @import actions: syncJobbarSpace
 * @import cmd: on, run
 * @import core: esc, jobPct
 * @import dom: $
 * @import i18n: tr, trJobLog, trJobMessage, trJobTitle
 * @import jobs: JOB_FINAL, jobResultHtml, renderJobDetail
 */

const { tr, trJobLog, trJobMessage, trJobTitle } = MLD.i18n;import { $, esc, jobPct } from "./01-core.esm.js";
import { syncJobbarSpace } from "./06a-actions-core.esm.js";
import { JOB_FINAL } from "./08-jobs.esm.js";
import { renderJobDetail } from "./08a1-job-modal.esm.js";

const S = MLD.state;

// 结果汇总（统计行 + 明细表 + 折叠块）在 08a-job-result，加载晚于本段。
const jobResultHtml = (...a) => MLD.jobs.jobResultHtml(...a);

export function renderJob(j) {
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
  const finished = JOB_FINAL.includes(j.status);
  const resultHtml = jobResultHtml(j, finished);
  if (resultHtml) {
    $("#jobResult").classList.remove("hidden");
    $("#jobResult").innerHTML = resultHtml;
  } else {
    $("#jobResult").classList.add("hidden");
    $("#jobResult").innerHTML = "";
  }
  if (S.jobDetailOpen) renderJobDetail(j);
  MLD.cmd.run("jobs.syncJobClose");
  syncJobbarSpace();
}

/* 任务条：标题/阶段/进度/日志；结果汇总见 08a-job-result。 */

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("jobs.renderJob", renderJob);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.jobs = MLD.jobs || {};
Object.assign(MLD.jobs, { renderJob });
