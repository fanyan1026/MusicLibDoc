/* 原生 ES module 构建产物（源：web-src/08a1-job-modal.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";

/*
 * @export jobs: closeJobDetail, jobStatusText, openJobDetail, renderJobDetail
 * @import core: esc, jobPct, toast
 * @import dom: $
 * @import i18n: tr, trJobMessage, trJobTitle
 * @import net: api
 * @import cmd: run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { $ } from "./01-core.esm.js";
import { esc, toast, jobPct } from "./01-core.esm.js";
const { tr, trJobTitle, trJobMessage } = MLD.i18n;const S = MLD.state;

/* ---------------- 任务详情 ---------------- */

export function jobStatusText(j) {
  return {
    queued: tr("排队中"), running: tr("进行中"), cancelling: tr("取消中"),
    done: tr("已完成"), error: tr("失败"), cancelled: tr("已取消")
  }[j.status] || (j.status || "-");
}

function jobDetailCell(k, v) {
  return `<div class="job-detail-cell"><div class="k">${esc(k)}</div><div class="v">${esc(v == null || v === "" ? "-" : String(v))}</div></div>`;
}

export function renderJobDetail(j) {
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
      MLD.cmd.run("jobs.watch", Object.assign({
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

export function openJobDetail() {
  if (!S.job) return;
  S.jobDetailOpen = true;
  renderJobDetail(S.job);
  $("#jobModal").classList.remove("hidden");
}

export function closeJobDetail() {
  S.jobDetailOpen = false;
  $("#jobModal").classList.add("hidden");
}

/* 任务详情弹窗：元信息、结果/队列/日志与失败项重试。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.jobs = MLD.jobs || {};
Object.assign(MLD.jobs, { closeJobDetail, jobStatusText, openJobDetail, renderJobDetail });
