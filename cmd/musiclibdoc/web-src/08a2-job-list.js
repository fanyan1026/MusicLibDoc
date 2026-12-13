/*
 * @export jobs: pollJobs, renderJobList
 * @import core: esc, toast
 * @import dom: $
 * @import i18n: tr, trApiItem, trJobMessage, trJobTitle, trServer
 * @import jobs: jobPct
 * @import net: api
 * @import cmd: on
 */
(function (MLD) {
const { $ } = MLD.dom;
const { esc, toast } = MLD.core;
const { tr, trServer, trApiItem, trJobTitle, trJobMessage } = MLD.i18n;
const { jobPct } = MLD.jobs;

/* 任务面板列表与一次性轮询。 */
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

Object.assign(MLD.jobs, { renderJobList, pollJobs });

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("jobs.renderJobList", renderJobList);
})(window.MLD = window.MLD || {});
