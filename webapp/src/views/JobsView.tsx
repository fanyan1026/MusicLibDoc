/**
 * 任务列表：当前任务、排队情况、以及最近的审计记录。
 *
 * 任务进度来自 /api/status 的 job 快照（和顶栏任务条同源），
 * 审计是「谁在什么时候改了什么」，只读展示。
 */
import { useEffect, useRef, useState } from "react";
import { apiUrl, get, post } from "../api/client";
import { Badge, Empty, useAsync } from "../components";
import { useStatus, liveJob, isScanJob, jobPercent } from "../stores/status";
import { useUi } from "../stores/ui";
import { useAuth } from "../stores/auth";
import { isJobActive, type AuditItem } from "../api/types";
import { t, t as __t, trAuditAction } from "../i18n";

// 后端 queued 是排队任务数组（不是数字）；旧类型当成 number 会渲染成 [object Object]。
type JobsPayload = { running?: Array<{ title?: string; kind?: string }> | null; queued?: unknown[] | number | null; scan_busy?: boolean };

export default function JobsView() {
  // 只读访客：不展示扫描/整理/核对/取消/重试等写入口，后端仍兜底拦截。
  const viewer = useAuth((s) => s.viewer);
  const authLoaded = useAuth((s) => s.loaded);
  const job = useStatus(liveJob);
  const scanBusy = useStatus((s) => (s.running || []).some((j) => isScanJob(j)));
  const [busy, setBusy] = useState(false);
  const jobs = useAsync<JobsPayload>(() => get("/api/jobs"), []);
  // /api/audit 对只读访客 403：等身份探测完成且确认不是访客后再请求，免首屏必然报错。
  const audit = useAsync<{ items: AuditItem[] }>(
    () => (authLoaded && !viewer ? get("/api/audit?limit=200") : Promise.resolve({ items: [] })),
    [authLoaded, viewer],
  );

  const [expanded, setExpanded] = useState(false);
  // useAsync 每次渲染都返回新对象；放进轮询 effect 依赖会让 5s 定时器被 2s 的状态刷新不断重置。
  const reloadRef = useRef(jobs.reload);
  reloadRef.current = jobs.reload;
  // 上一次列表请求还没回来就跳过这一拍：/api/jobs 走 NAS 时偶尔要好几秒，
  // 不挡的话 5s 定时器会连着排好几次请求，任务结束后还继续刷。
  const loadingRef = useRef(jobs.loading);
  loadingRef.current = jobs.loading;

  useEffect(() => {
    if (!viewer && isJobActive(job?.status) && expanded) {
      const t = setInterval(() => {
        if (!loadingRef.current) reloadRef.current();
      }, 5000);
      return () => clearInterval(t);
    }
  }, [viewer, job?.status, expanded]);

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

  const running = job?.status === "running" || job?.status === "cancelling";
  const queued = Array.isArray(jobs.data?.queued) ? jobs.data.queued.length : Number(jobs.data?.queued ?? 0) || 0;

  // 任务卡片右下角那个按钮必须跟「任务现在处于什么状态」对应，不能一律「重试」：
  //  - 进行中 / 正在停止：取消（停止中不可再点，避免连点）
  //  - 扫描 / 全自动已结束：被取消 → 「继续…」；跑完/出错 → 「重新…」
  //  - 只有 fix/download/resolve 才有「失败项」概念，且确实有失败项时才给重试
  // 其余任务类型（核对、整理、CUE、地区…）没有可重试明细，不给按钮，避免点了
  // 只弹一句「当前任务类型不支持失败项重试」。
  const status = job?.status || "";
  const kind = job?.kind || "";
  const stopping = status === "cancelling";
  const active = status === "running" || stopping;
  const autoJob = kind === "auto";
  // 监听扫描是被动触发的，没有原始请求可重放，也不该从这里手动续。
  const resumable = kind === "scan" || kind === "auto";
  const retryable = ["fix", "download", "resolve"].includes(kind);
  const summary = job?.summary as {
    failed?: unknown;
    failed_total?: unknown;
    failed_detail?: unknown;
    drop_blocked?: boolean;
    recovery_blocked?: boolean;
    force_recovery_required?: boolean;
    skipped_dirs?: string[];
    skipped_dirs_total?: number;
    skipped_count?: number;
    bad_roots?: string[];
    found?: number;
    previous?: number;
  } | undefined;
  const failedRows = summary?.failed;
  // fix/download 的失败项是曲目数组；resolve 的 failed 只是数字，专辑清单在
  // failed_detail 里。只认数组会让「匹配专辑」永远拿不到重试入口。
  // summary.failed 最多带前 1000 条明细，真实总数以 failed_total 为准。
  const failedTotal = typeof summary?.failed_total === "number" ? summary.failed_total : null;
  const failedCount =
    kind === "resolve"
      ? summary?.failed_detail && typeof summary.failed_detail === "object"
        ? Object.keys(summary.failed_detail as Record<string, unknown>).length
        : 0
      : failedTotal !== null
        ? failedTotal
        : Array.isArray(failedRows)
          ? failedRows.length
          : 0;
  const resuming = status === "cancelled";
  const dropBlocked = kind === "scan" && status === "done" && summary?.drop_blocked === true;
  const recoveryBlocked = kind === "scan" && summary?.force_recovery_required === true;
  // 坏路径清单：summary 自带前 200 条 + 总数，完整清单用 /api/scan/skipped 下载。
  const skippedDirs = Array.isArray(summary?.skipped_dirs) ? summary.skipped_dirs : [];
  const badRoots = Array.isArray(summary?.bad_roots) ? summary.bad_roots : [];
  const skippedTotal = typeof summary?.skipped_dirs_total === "number" ? summary.skipped_dirs_total : skippedDirs.length;
  const resumeLabel = autoJob
    ? __t(resuming ? "继续整理" : "重新整理")
    : __t(resuming ? "继续扫描" : "重新扫描");

  const forceApplyDrop = async () => {
    if (!job) return;
    const found = typeof summary?.found === "number" ? summary.found : 0;
    const previous = typeof summary?.previous === "number" ? summary.previous : 0;
    if (
      !window.confirm(
        t(
          "确认文件确实被大量删除？本次扫描仅找到 {found} 首（原有 {previous} 首），强制应用会删除缺失曲目的库内记录与人工标记（不会删除磁盘音频文件）。",
          { found, previous },
        ),
      )
    ) {
      return;
    }
    setBusy(true);
    try {
      await post("/api/scan", { bi: "std", full: job.full === true, force: true });
      useUi.getState().toastOk(__t("已开始扫描并强制应用结果"));
      void useStatus.getState().refresh();
      jobs.reload();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const forceRecover = async () => {
    if (!job) return;
    if (
      !window.confirm(
        t(
          "确认强制恢复曲库？本次完整扫描不完整（跳过/读取失败目录 {n} 个），强制恢复会用这次扫到的曲目重建损坏的曲库；被跳过目录里的旧记录可能丢失（不会删除磁盘音频文件）。",
          { n: skippedTotal },
        ),
      )
    ) {
      return;
    }
    setBusy(true);
    try {
      await post("/api/scan", { bi: "std", full: true, force: false, force_recovery: true });
      useUi.getState().toastOk(__t("已开始强制恢复曲库"));
      void useStatus.getState().refresh();
      jobs.reload();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  // 继续/重新都尽量让服务端按原任务参数重发：扫描的 full 决定能不能命中断点，
  // 全自动的 album_ids 决定写盘范围，任何一个猜错都会从头扫或放大到整库。
  const resumeOrRestart = async () => {
    if (!job) return;
    setBusy(true);
    try {
      if (resuming || autoJob) {
        await post("/api/job/resume", { id: job.id });
        useUi
          .getState()
          .toastOk(
            autoJob
              ? __t(resuming ? "已继续全自动整理" : "已重新开始全自动整理")
              : __t("已继续扫描"),
          );
      } else {
        // 扫描跑完/出错后重来：沿用原任务的 full。全量扫描的“重新扫描”
        // 不能静默降级成增量，否则用户以为重扫了整库，实际只处理变更。
        await post("/api/scan", { bi: "std", full: job.full === true });
        useUi.getState().toastOk(__t("已开始重新扫描"));
      }
      void useStatus.getState().refresh();
      jobs.reload();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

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
          {authLoaded && !viewer ? (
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
              {authLoaded && !viewer ? (
                active ? (
                  <button
                    className="btn tiny"
                    disabled={busy || stopping}
                    onClick={() => void act("/api/job/cancel", { id: job.id }, "已请求取消")}
                  >
                    {__t(stopping ? "正在停止…" : "取消")}</button>
                ) : resumable && dropBlocked ? (
                  <button className="btn tiny" disabled={busy || scanBusy} onClick={() => void forceApplyDrop()}>
                    {__t("仍要应用本次结果")}</button>
                ) : resumable && recoveryBlocked ? null : resumable ? (
                  <button className="btn tiny" disabled={busy || scanBusy} onClick={() => void resumeOrRestart()}>
                    {resumeLabel}</button>
                ) : retryable && failedCount > 0 ? (
                  <button className="btn tiny" disabled={busy} onClick={() => void act("/api/job/retry", { id: job.id }, __t("已重试失败项"))}>
                    {__t("重试失败项")}</button>
                ) : null
              ) : null}
              {authLoaded && !viewer ? (
                <button className="btn tiny" onClick={() => setExpanded((v) => !v)}>
                  {__t(expanded ? "收起日志" : "看日志")}
                </button>
              ) : null}
            </div>
          </div>
          <div className="progress">
            <div className="bar" style={{ width: `${jobPercent(job)}%` }} />
          </div>
          {recoveryBlocked ? (
            <div className="error">
              <p>
                {__t("完整扫描不完整（跳过/读取失败目录 {n} 个），曲库损坏保护未解除。请先核对下面的坏路径清单，再决定是否强制恢复曲库。", {
                  n: skippedTotal,
                })}
              </p>
              {badRoots.length ? (
                <details>
                  <summary>{__t("不可访问的音乐目录（{n} 个）", { n: badRoots.length })}</summary>
                  <ul className="hints">
                    {badRoots.map((p, i) => (
                      <li key={i} className="mono">{p}</li>
                    ))}
                  </ul>
                </details>
              ) : null}
              <details>
                <summary>{__t("查看坏路径清单（{n} 个）", { n: skippedTotal })}</summary>
                {skippedDirs.length ? (
                  <ul className="hints">
                    {skippedDirs.map((p, i) => (
                      <li key={i} className="mono">{p}</li>
                    ))}
                  </ul>
                ) : (
                  <p className="muted">{__t("本次没有记录具体坏路径，可能只有读取失败的曲目。")}</p>
                )}
                {job.id ? (
                  <a href={apiUrl(`/api/scan/skipped?job_id=${encodeURIComponent(job.id)}`)} target="_blank" rel="noreferrer">
                    {__t("下载完整坏路径清单")}
                  </a>
                ) : null}
              </details>
              {authLoaded && !viewer ? (
                <button className="btn tiny" disabled={busy || scanBusy} onClick={() => void forceRecover()}>
                  {__t("确认强制恢复曲库")}
                </button>
              ) : null}
            </div>
          ) : null}
          {dropBlocked ? (
            <p className="error">
              {__t("本次扫描仅找到 {found} 首（原有 {previous} 首），降幅超过 50%，曲库未改动。若确认是真实删除文件，请点「仍要应用本次结果」。", {
                found: summary?.found ?? 0,
                previous: summary?.previous ?? 0,
              })}
            </p>
          ) : null}
          {authLoaded && !viewer && expanded ? (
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

      {authLoaded && !viewer ? (
        <>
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
        </>
      ) : null}
    </section>
  );
}
