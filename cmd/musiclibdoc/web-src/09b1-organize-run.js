/*
 * @export organize: orgRunSummary, runOrganize
 * @import core: api, esc
 * @import dom: $
 * @import i18n: tr
 * @import intake: loadIntakeQueue
 * @import jobs: watchJob
 * @import organize: jobFailText, orgClearPreviewStale, orgFormSnapshot, previewOrganize
 */
(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { esc, api } = MLD.core;
const { tr } = MLD.i18n;
const { orgFormSnapshot, jobFailText, previewOrganize, orgClearPreviewStale } = MLD.organize;
/* ---------------- 自动整理：执行 ----------------
 * 「开始整理」是这次唯一会真正动文件的入口。提交前必须确认，因为一旦勾了
 * 删源，文件就不在原处了（虽然可从「最近入库」撤销）。
 */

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
      MLD.jobs.watchJob(d.job, false, (j) => {
        if (body) {
          body.innerHTML = j.status === "done"
            ? orgRunSummary(j)
            : `<div class="hint" style="color:#a8720a">${esc(jobFailText(j, tr("整理")))}</div>`;
        }
        // 文件已经被搬走（删源时源文件也不在了）。旧预览里的行不能再点，
        // 清掉缓存并重算一次，目录分组/数量才和磁盘一致。
        S.orgPreviewData = null;
        orgClearPreviewStale();
        MLD.intake.loadIntakeQueue();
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

/* 执行侧出口：只把真正动文件的入口挂到 MLD.organize。 */
Object.assign(MLD.organize, {
  runOrganize, orgRunSummary,
});
})(window.MLD = window.MLD || {});
