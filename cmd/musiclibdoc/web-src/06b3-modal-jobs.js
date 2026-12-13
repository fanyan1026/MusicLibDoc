/*
 * @export actions: cancelModalJobs, trackModalJob
 * @import core: api
 */
(function (MLD) {
const { api } = MLD.core;

/* ---------------- 重命名预览 ---------------- */
/* ---------------- 候选弹窗 ---------------- */
/* 弹窗只认「关闭」按钮：背景/窗口里的任何点击都不关，避免候选看到一半、编辑的字还没保存就消失。
   Esc 保留为键盘快捷关闭（通知详情 → 弹窗 → 设置抽屉 依次关）。 */
// 弹窗 request -> 它启动的后台查询任务 id；关闭弹窗时一并取消，避免任务条一直转。
const modalJobs = new Map();

function trackModalJob(request, jobId) {
  if (!request || !jobId) return;
  let set = modalJobs.get(request);
  if (!set) { set = new Set(); modalJobs.set(request, set); }
  set.add(jobId);
}

async function cancelModalJobs(request) {
  const set = modalJobs.get(request);
  if (!set || !set.size) return;
  modalJobs.delete(request);
  for (const id of set) {
    try {
      await api("/api/job/cancel", { method: "POST", body: JSON.stringify({ id }) });
    } catch (e) { /* 任务可能已自然结束，忽略 */ }
  }
}

/* 弹窗 request 与后台查询任务的绑定、关闭时取消。 */
Object.assign(MLD.actions, { trackModalJob, cancelModalJobs });
})(window.MLD = window.MLD || {});
