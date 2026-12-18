/**
 * 任务列表：当前任务、排队情况、以及最近的审计记录。
 *
 * 任务进度来自 /api/status 的 job 快照（和顶栏任务条同源），
 * 审计是「谁在什么时候改了什么」，只读展示。
 */
import { useEffect, useRef, useState } from "react";
import { get, post } from "../api/client";
import { Badge, Empty, useAsync } from "../components";
import { useStatus, liveJob, isScanJob, jobPercent } from "../stores/status";
import { useUi } from "../stores/ui";
import { useAuth } from "../stores/auth";
import type { AuditItem } from "../api/types";
import { t, trAuditAction } from "../i18n";
import { t as __t } from "../i18n";

// 后端 queued 是排队任务数组（不是数字）；旧类型当成 number 会渲染成 [object Object]。
type JobsPayload = { running?: Array<{ title?: string; kind?: string }> | null; queued?: unknown[] | number | null; scan_busy?: boolean };

export default function JobsView() {
  // 只读访客：不展示扫描/整理/核对/取消/重试等写入口，后端仍兜底拦截。
  const viewer = useAuth((s) => s.viewer);
  const job = useStatus(liveJob);
  const scanBusy = useStatus((s) => (s.running || []).some((j) => isScanJob(j)));
  const [busy, setBusy] = useState(false);
  const jobs = useAsync<JobsPayload>(() => get("/api/jobs"), []);
  const audit = useAsync<{ items: AuditItem[] }>(() => get("/api/audit?limit=200"), []);

  const [expanded, setExpanded] = useState(false);
  // useAsync 每次渲染都返回新对象；放进轮询 effect 依赖会让 5s 定时器被 2s 的状态刷新不断重置。
  const reloadRef = useRef(jobs.reload);
  reloadRef.current = jobs.reload;

  useEffect(() => {
    if (job?.status === "running" && expanded) {
      const t = setInterval(() => void reloadRef.current(), 5000);
      return () => clearInterval(t);
    }
  }, [job?.status, expanded]);

  // 任务刚结束时 /api/jobs 里的 scan_busy 还是旧值，刷新一次列表把「扫描进行中」收回去。
  useEffect(() => {
    if (job && ["done", "error", "cancelled"].includes(job.status || "")) void jobs.reload();
    // 只认任务 id/status 的变化，避免 jobs 自身更新触发循环。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [job?.id, job?.status]);

  const act = async (path: string, body: Record<string, unknown>, ok: string) => {
    setBusy(true);
    try {
      await post(path, body);
      useUi.getState().toastOk(ok);
      jobs.reload();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const running = job && job.status === "running";
  const queued = Array.isArray(jobs.data?.queued) ? jobs.data.queued.length : Number(jobs.data?.queued ?? 0) || 0;

  return (
    <section className="pane">
      <header className="pane-head">
        <div>
          <h2>{__t("任务列表")}</h2>
          <p className="muted">
            {__t("{state} · 排队 {queued} 个 · 扫描{scan}", {
              state: __t(running ? "有任务在跑" : "当前没有任务"),
              queued,
              scan: __t(jobs.data?.scan_busy || scanBusy ? "进行中" : "空闲"),
            })}
          </p>
        </div>
        <div className="pane-actions">
          <button className="btn ghost" onClick={() => jobs.reload()}>
            {__t("刷新")}</button>
          {!viewer ? (
            <>
              <button className="btn" disabled={busy || scanBusy} onClick={() => void act("/api/scan", { bi: "std" }, "已开始扫描")}>
                {__t("扫描")}</button>
              <button
                className="btn"
                disabled={busy || scanBusy}
                title={__t("忽略已有索引，整库全量重扫")}
                onClick={() => {
                  if (!window.confirm(t("强制重新扫描会忽略已有索引，把整库文件重新扫一遍，比较慢。继续？"))) return;
                  void act("/api/scan", { bi: "std", full: true }, "已开始强制全量重扫");
                }}
              >
                {__t("强制重新扫描")}</button>
              <button className="btn" disabled={busy} onClick={() => void act("/api/auto", {}, "已开始全自动整理")}>
                {__t("全自动整理")}</button>
              <button className="btn" disabled={busy} onClick={() => void act("/api/auto-scrape", {}, "已开始检查新增/变更")}>
                {__t("检查新增/变更")}</button>
              <button
                className="btn ghost"
                disabled={busy}
                onClick={() => {
                  if (!window.confirm(t("整库核对会逐首联网比对歌词内容，可能很久。继续？"))) return;
                  void act("/api/verify", {}, "已开始核对歌词内容");
                }}
              >
                {__t("核对歌词")}</button>
            </>
          ) : null}
        </div>
      </header>

      {job ? (
        <div className="job-card">
          <div className="job-card-head">
            <div>
              <strong>{__t(job.title || job.kind || "任务")}</strong>
              <span className="muted">{__t(` ${job.message || job.stage || ""}`)}</span>
            </div>
            <div className="row-actions">
              {!viewer ? (
                running ? (
                  <button className="btn tiny" disabled={busy} onClick={() => void act("/api/job/cancel", { id: job.id }, "已请求取消")}>
                    {__t("取消")}</button>
                ) : (
                  <button className="btn tiny" disabled={busy} onClick={() => void act("/api/job/retry", { id: job.id }, "已重试")}>
                    {__t("重试")}</button>
                )
              ) : null}
              <button className="btn tiny" onClick={() => setExpanded((v) => !v)}>
                {__t(expanded ? "收起日志" : "看日志")}
              </button>
            </div>
          </div>
          <div className="progress">
            <div className="bar" style={{ width: `${jobPercent(job)}%` }} />
          </div>
          {expanded ? (
            <div className="log">
              {(job.logs || []).length ? (
                (job.logs || []).slice(-200).map((l, i) => (
                  <div key={i} className={`log-line log-${l.l || "info"}`}>
                    {__t(l.m)}
                  </div>
                ))
              ) : (
                <p className="muted">{__t("这个任务还没写日志。")}</p>
              )}
            </div>
          ) : null}
        </div>
      ) : (
        <Empty title={__t("当前没有任务")} hint={__t("扫描、整理、检测都会出现在这里。")} />
      )}

      <h3 className="section-title">{__t("操作记录")}</h3>
      {audit.error ? <p className="error">{__t(audit.error)}</p> : null}
      {audit.data?.items?.length ? (
        <table className="table audit">
          <thead>
            <tr>
              <th>{__t("时间")}</th>
              <th>{__t("动作")}</th>
              <th>{__t("对象")}</th>
              <th>{__t("结果")}</th>
              <th>{__t("用户")}</th>
            </tr>
          </thead>
          <tbody>
            {(audit.data.items || []).map((a, i) => (
              <tr key={i}>
                <td className="muted mono" data-label={__t("时间")}>{a.time}</td>
                <td data-label={__t("动作")}>{__t(trAuditAction(a.action_code, a.action))}</td>
                <td className="ellipsis" data-label={__t("对象")} title={a.target}>
                  {a.target || a.detail || ""}
                </td>
                <td data-label={__t("结果")}>
                  {String(a.status) === "200" || String(a.status) === "ok" || String(a.status) === "success" ? (
                    <Badge kind="ok">{__t("成功")}</Badge>
                  ) : (
                    <Badge kind="bad">{a.status ?? "-"}</Badge>
                  )}
                </td>
                <td className="muted" data-label={__t("用户")}>{a.user || ""}</td>
              </tr>
            ))}
          </tbody>
        </table>
      ) : (
        <p className="muted">{__t(audit.loading ? "正在读取…" : "还没有操作记录。")}</p>
      )}
    </section>
  );
}
