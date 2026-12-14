/* 原生 ES module 构建产物（源：web-src/08b1a-job-watch-error.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";

/*
 * @export jobs: finishWatcherWithError
 * @import core: toast
 * @import i18n: tr

 * @import cmd: on, run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { toast } from "./01-core.esm.js";
const { tr } = MLD.i18n;const S = MLD.state;

// 连续 5 次拿不到进度：构造一个错误终态收尾，让查询 Promise 结束、扫描按钮恢复。
export function finishWatcherWithError(w) {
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
    const next = MLD.cmd.run("jobs.liveWatchers").find(x => x.last);
    if (next) {
      S.jobId = next.id;
      S.jobKind = next.kind;
      MLD.cmd.run("jobs.renderJob", next.last);
    } else {
      S.jobId = null;
      S.jobKind = "";
    }
    MLD.cmd.run("jobs.renderJob", j);
  }
  MLD.cmd.run("jobs.syncScanBusy");
  MLD.cmd.run("jobs.syncJobClose");
  toast(message, "warn");
  if (w.onDone) {
    try { w.onDone(j); } catch (err) { console.error(tr("任务失败回调失败"), err); }
  }
}

// 任务族内部互相调用，登记成命令后各自只依赖 MLD.cmd。
MLD.cmd.on("jobs.finishWatcherWithError", finishWatcherWithError);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.jobs = MLD.jobs || {};
Object.assign(MLD.jobs, { finishWatcherWithError });
