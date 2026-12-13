/*
 * @export jobs: finishWatcherWithError
 * @import core: toast
 * @import i18n: tr
 * @import jobs: liveWatchers, renderJob, syncJobClose, syncScanBusy
 */
(function (MLD) {
const S = MLD.state;
const { toast } = MLD.core;
const { tr } = MLD.i18n;

const { liveWatchers, syncScanBusy, syncJobClose, renderJob } = MLD.jobs;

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

MLD.jobs.finishWatcherWithError = finishWatcherWithError;
})(window.MLD = window.MLD || {});
