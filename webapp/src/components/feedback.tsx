/** 全局反馈：右下角提示条、顶部任务条。都直接读 ui / status store，不需要外部传数据。 */
import { useState } from "react";
import { post } from "../api/client";
import { useStatus, liveJob, jobPercent } from "../stores/status";
import { useUi } from "../stores/ui";
import { useCanWrite } from "../stores/auth";

import { t, trJobMessage, trJobTitle, trText } from "../i18n";

export function Toasts() {
  const toasts = useUi((s) => s.toasts);
  const dismiss = useUi((s) => s.dismiss);
  return (
    <div className="toasts" role="status" aria-live="polite">
      {toasts.map((t) => (
        <button key={t.id} className={`toast toast-${t.kind}`} onClick={() => dismiss(t.id)}>
          {trText(t.text)}
        </button>
      ))}
    </div>
  );
}

/** 顶部任务条：只显示当前任务，详情去「任务列表」页。 */
export function JobBar() {
  const canWrite = useCanWrite();
  // 读取当前活跃任务；/api/status 的 job 是最近结束的任务，不能反映运行中的扫描。
  const job = useStatus(liveJob);
  const [busy, setBusy] = useState(false);
  const visible = job && (job.status === "running" || job.status === "cancelling");
  if (!visible) return null;
  const pct = jobPercent(job);
  const count = job.total ? `${job.progress || 0}/${job.total} · ${pct}%` : `${pct}%`;
  // 正在处理的文件名单独占一行、固定一行高：名字每秒都在换，不能让它把卡片撑高撑矮。
  const note = job.message ? trJobMessage(job) : trText(job.stage || "");
  const cancel = async () => {
    if (!canWrite) return;
    setBusy(true);
    try {
      await post(`/api/job/cancel`, { id: job.id });
      useUi.getState().toastWarn("已请求取消，当前这一步做完就停");
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="jobbar">
      <div className="jobbar-head">
        <strong>{job.title ? trJobTitle(job) : job.kind ? trText(job.kind) : t("ui.common.task")}</strong>
        <span className="spacer" />
        <span className="muted jobbar-count">{count}</span>
        {canWrite ? (
          <button className="btn tiny" disabled={busy} onClick={cancel}>
            {t("ui.common.cancel")}</button>
        ) : null}
      </div>
      <div className="jobbar-note" title={note}>
        {note}
      </div>
      <div className="progress">
        <div className="bar" style={{ width: `${Math.min(100, Math.max(0, pct))}%` }} />
      </div>
    </div>
  );
}
