/**
 * 设置页里的「动作型」面板：只放按钮 + 就地结果，不放配置表单。
 *
 * 包含目录自检、缓存清理、日志、CSV 报告、更新检查、配置恢复、目录统计等入口。
 * 每个面板自己取数、自己展示，配置类字段仍由 SettingsView 统一保存。
 */
import { useEffect, useState } from "react";
import { apiUrl, get, getText, post } from "../../api/client";
import { Badge, Modal } from "../../components";
import { useUi } from "../../stores/ui";
import { useAuth } from "../../stores/auth";
import { t, trText } from "../../i18n";

const s = (v: unknown) => (v == null ? "" : String(v));
const num = (v: unknown) => Number(v) || 0;

type Row = Record<string, unknown>;

/** 字节数按 KB/MB/GB 显示，避免设置页出现一长串数字。 */
function humanBytes(v: unknown): string {
  const b = num(v);
  if (b < 1024) return `${b} B`;
  if (b < 1024 * 1024) return `${(b / 1024).toFixed(1)} KB`;
  if (b < 1024 * 1024 * 1024) return `${(b / 1024 / 1024).toFixed(1)} MB`;
  return `${(b / 1024 / 1024 / 1024).toFixed(2)} GB`;
}

/** 目录写权限自检：全库体检很吃盘，只由用户手动触发，结果按根目录汇总。 */
export function DirProbePanel() {
  const viewer = useAuth((s) => s.viewer);
  const authLoaded = useAuth((s) => s.loaded);
  const [data, setData] = useState<Row | null>(null);
  const [busy, setBusy] = useState("");
  const running = !!data?.running;

  const load = async () => {
    if (viewer || !authLoaded) return;
    try {
      const r = await get<Row>("/api/dirprobe?consume_warnings=1");
      setData(r);
    } catch (e) {
      useUi.getState().toastErr(`目录自检读取失败：${(e as Error).message}`);
    }
  };

  // 等 /api/health 的访客探测完成再决定是否请求；否则先以 viewer=false 发请求，
  // 只读访客一进设置页就吃 403 toast。
  useEffect(() => {
    if (!authLoaded || viewer) return;
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [authLoaded, viewer]);

  // 体检在后台跑：只有 running 时才 2 秒轮询一次，跑完自动停。
  // 用「上一轮结束再排下一轮」而不是 setInterval：NAS 慢的时候请求会超 2 秒，
  // 定时器叠起来会同时对 /api/dirprobe?consume_warnings=1 发多个请求。
  useEffect(() => {
    if (!running || !authLoaded || viewer) return;
    let stopped = false;
    let timer = 0;
    const tick = async () => {
      await load();
      if (stopped) return;
      timer = window.setTimeout(tick, 2000);
    };
    timer = window.setTimeout(tick, 2000);
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [running, authLoaded, viewer]);

  const refresh = async () => {
    setBusy("refresh");
    try {
      const r = await post<Row>("/api/dirprobe/refresh", {});
      useUi.getState().toastOk(r.already_running ? "已有一轮体检在跑，等它结束" : "已开始全库目录体检");
      await load();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };

  const cancel = async () => {
    setBusy("cancel");
    try {
      await post("/api/dirprobe/cancel", {});
      useUi.getState().toastOk("已取消体检，保留上一次的完整结果");
      await load();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };

  const results = (data?.results as Row[]) || [];
  const warnings = (data?.warnings as unknown[]) || [];

  // 只读访客：目录体检与失败清单后端一律 403，面板只留一句说明，不摆点了就报错的按钮。
  if (viewer) {
    return <p className="muted">{t("ui.settings_panels.read_only_viewers_cannot_run")}</p>;
  }

  return (
    <div className="panel-actions">
      <div className="row-inline wrap">
        <button className="btn ghost" disabled={!!busy || running} hidden={viewer} onClick={() => void refresh()}>
          {t("ui.settings_panels.probe_directory_permissions_again")}</button>
        <button className="btn ghost" disabled={!!busy || !running} hidden={viewer} onClick={() => void cancel()}>
          {t("ui.settings_panels.cancel_check")}</button>
        <a className="btn ghost" href={apiUrl("/api/dirprobe/failed")} target="_blank" rel="noreferrer">
          {t("ui.settings_panels.download_failed_directory_list")}</a>
        <span className="badge badge-muted">
          {running
            ? t("ui.settings_panels.check_in_progress")
            : data?.probed
              ? t("ui.settings_panels.last_check_at", { time: s(data.at) })
              : t("ui.settings_panels.not_checked")}
        </span>
      </div>
      {warnings.length ? <p className="muted">{trText(warnings.map((w) => s(w)).join("；"))}</p> : null}
      {results.length ? (
        <ul className="mini-list">
          {results.slice(0, 6).map((r, i) => {
            const failed = (r.failed as Row[]) || [];
            return (
              <li key={`${s(r.dir)}-${i}`}>
                <span className="mono ellipsis" title={s(r.dir)}>
                  {s(r.dir)}
                </span>{" "}
                <Badge kind={failed.length ? "bad" : "ok"}>{failed.length ? t("ui.settings_panels.unreadable_count", { n: failed.length }) : t("ui.settings_panels.readable")}</Badge>
              </li>
            );
          })}
        </ul>
      ) : data?.probed ? (
        <p className="muted">{t("ui.settings_panels.all_music_directories_are_readable")}</p>
      ) : (
        <p className="muted">{t("ui.settings_panels.click_probe_again_to_traverse")}</p>
      )}
    </div>
  );
}

/** 试听缓存 / 封面缓存：先读占用，再按需清理；封面只回收没有引用的旧图。 */
export function CachePanel() {
  const viewer = useAuth((s) => s.viewer);
  const [data, setData] = useState<Row | null>(null);
  const [busy, setBusy] = useState("");

  const load = async () => {
    try {
      setData(await get<Row>("/api/cache"));
    } catch (e) {
      useUi.getState().toastErr(`缓存状态读取失败：${(e as Error).message}`);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const clearPlay = async () => {
    setBusy("play");
    try {
      const r = await post<Row>("/api/cache/clear", {});
      useUi.getState().toastOk(s(r.message) || "试听缓存已清理");
      await load();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };

  const clearCover = async () => {
    setBusy("cover");
    try {
      const r = await post<Row>("/api/cover/gc", {});
      useUi.getState().toastOk(s(r.message) || "封面缓存已清理");
      await load();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };

  return (
    <div className="panel-actions">
      <p className="muted">
        {t("ui.settings_panels.preview_cache_cover_cache_soft", { files: num(data?.files), bytes: humanBytes(data?.bytes), covers: num(data?.cover_files), cbytes: humanBytes(data?.cover_bytes), limit: humanBytes(data?.cover_limit_bytes) })}
      </p>
      {data?.cover_stats_error ? <p className="error">{trText(s(data.cover_stats_error))}</p> : null}
      <div className="row-inline wrap">
        <button className="btn ghost" disabled={!!busy} hidden={viewer} onClick={() => void clearPlay()}>
          {t("ui.settings_panels.clear_playback_cache")}</button>
        <button className="btn ghost" disabled={!!busy || !!data?.job_busy} hidden={viewer} onClick={() => void clearCover()} title={t("ui.settings_panels.deletes_only_covers_not_referenced")}>
          {t("ui.settings_panels.clear_cover_cache")}</button>
        <button className="btn ghost" disabled={!!busy} onClick={() => void load()}>
          {t("ui.settings_panels.refresh_usage")}</button>
      </div>
    </div>
  );
}

/** 运行日志尾巴：只看不改，排查「扫描为什么没扫到」时用。 */
export function LogsPanel() {
  const viewer = useAuth((s) => s.viewer);
  const authLoaded = useAuth((s) => s.loaded);
  const [open, setOpen] = useState(false);
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);

  const load = async () => {
    if (viewer || !authLoaded) return;
    setBusy(true);
    try {
      const r = await get<Row>("/api/logs");
      setText(s(r.text) || t("ui.settings_panels.log_empty"));
      setOpen(true);
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="panel-actions">
      <div className="row-inline wrap">
        <button className="btn ghost" disabled={busy} hidden={!authLoaded || viewer} onClick={() => void load()}>
          {t("ui.settings_panels.view_run_log")}</button>
        {viewer ? <span className="muted">{t("ui.settings_panels.read_only_viewers_cannot_view_2")}</span> : null}
        {authLoaded && !viewer ? (
          <a className="btn ghost" href={apiUrl("/api/report?format=csv")} target="_blank" rel="noreferrer">
            {t("ui.settings_panels.export_issue_list_csv")}</a>
        ) : null}
      </div>
      {open ? (
        <div className="log-box">
          <div className="row-inline">
            <b>{t("ui.settings_panels.log_tail_up_to_400")}</b>
            <span className="spacer" />
            <button className="btn tiny ghost" onClick={() => void load()}>
              {t("ui.common.refresh")}</button>
            <button className="btn tiny ghost" onClick={() => setOpen(false)}>
              {t("ui.settings_panels.collapse")}</button>
          </div>
          <textarea className="input mono" rows={12} readOnly value={text} spellCheck={false} />
        </div>
      ) : null}
    </div>
  );
}

/** 扫描诊断清单：从最近保留的任务里选一个，下载完整跳过目录清单。 */
export function ScanSkippedPanel() {
  const viewer = useAuth((s) => s.viewer);
  const authLoaded = useAuth((s) => s.loaded);
  const [items, setItems] = useState<Row[]>([]);
  const [jobId, setJobId] = useState("");
  const [busy, setBusy] = useState(false);

  const load = async () => {
    if (viewer || !authLoaded) return;
    setBusy(true);
    try {
      const r = await get<Row>("/api/scan/skipped/list");
      const list = ((r.items as Row[]) || []).filter((x) => s(x.job_id));
      setItems(list);
      setJobId((cur) => (list.some((x) => s(x.job_id) === cur) ? cur : s(list[0]?.job_id)));
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  useEffect(() => {
    if (!authLoaded || viewer) return;
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [authLoaded, viewer]);

  const label = (it: Row) => {
    const at = num(it.at) ? new Date(num(it.at) * 1000) : null;
    const time = at
      ? `${String(at.getMonth() + 1).padStart(2, "0")}-${String(at.getDate()).padStart(2, "0")} ${String(at.getHours()).padStart(2, "0")}:${String(at.getMinutes()).padStart(2, "0")}`
      : t("ui.settings_panels.time_unknown");
    const title = s(it.title) ? trText(s(it.title)) : t("ui.settings_panels.scan_task");
    return t("ui.settings_panels.skipped_empty_roots_bad_roots", {
      time,
      title,
      skipped: num(it.skipped),
      empty: num(it.empty_roots),
      bad: num(it.bad_roots),
    });
  };

  // 清单含完整路径，后端对访客一律 403：面板只留说明，不渲染选任务/下载控件。
  if (viewer) {
    return <p className="muted">{t("ui.settings_panels.read_only_viewers_cannot_view")}</p>;
  }

  return (
    <div className="panel-actions">
      <div className="row-inline wrap">
        <select
          className="input scan-diag-select"
          value={jobId}
          disabled={!items.length || busy}
          aria-label={t("ui.settings_panels.select_scan_task")}
          onChange={(e) => setJobId(e.target.value)}
        >
          {items.length ? null : <option value="">{t("ui.settings_panels.no_downloadable_diagnostic_list_yet")}</option>}
          {items.map((it) => (
            <option key={s(it.job_id)} value={s(it.job_id)}>
              {label(it)}
            </option>
          ))}
        </select>
        <a
          className={`btn ghost${jobId ? "" : " disabled"}`}
          href={jobId ? apiUrl(`/api/scan/skipped?job_id=${encodeURIComponent(jobId)}`) : undefined}
          download="scan-skipped.txt"
          aria-disabled={!jobId}
        >
          {t("ui.settings_panels.download_diagnostic_list")}</a>
        <button className="btn tiny ghost" disabled={busy} onClick={() => void load()}>
          {t("ui.common.refresh")}</button>
      </div>
      <p className="muted">
        {t(items.length
          ? "ui.settings_panels.list_is_plain_with_full"
          : "ui.settings_panels.run_scan_first_latest_20")}
      </p>
    </div>
  );
}

/** 目录统计：库根下第一层文件夹 + 各自专辑数，用来看「歌都堆在哪」。 */
export function TopDirsPanel() {
  const [data, setData] = useState<Row | null>(null);
  const [busy, setBusy] = useState(false);

  const load = async () => {
    setBusy(true);
    try {
      setData(await get<Row>("/api/library/top-dirs"));
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="panel-actions">
      <div className="row-inline wrap">
        <button className="btn ghost" disabled={busy} onClick={() => void load()}>
          {t("ui.settings_panels.library_roots")}</button>
        {data ? <span className="muted">{t("ui.settings_panels.top_level_directories", { n: ((data.names as unknown[]) || []).length })}</span> : null}
      </div>
      {data ? (
        <ul className="mini-list">
          {((data.names as unknown[]) || []).slice(0, 30).map((x, i) => (
            <li key={`${s(x)}-${i}`} className="mono ellipsis" title={s(x)}>
              {s(x)}
            </li>
          ))}
          {((data.names as unknown[]) || []).length > 30 ? <li className="muted">{t("ui.settings_panels.showing_first_30_only")}</li> : null}
        </ul>
      ) : null}
    </div>
  );
}

/** 检查更新：GET 只读状态，POST 才会真去下载；不提供强制重下入口。 */
export function UpdatePanel({ version }: { version: string }) {
  const viewer = useAuth((s) => s.viewer);
  const authLoaded = useAuth((s) => s.loaded);
  const [info, setInfo] = useState<Row | null>(null);

  // 项目已上架飞牛应用中心，GitHub 只托管源码：这里只取当前版本、项目地址与更新提示。
  // /api/update 是 POST（写接口），只读访客一进面板就会被 403；等身份探测完成且确认不是访客再发。
  useEffect(() => {
    if (!authLoaded || viewer) return;
    post<Row>("/api/update", {})
      .then(setInfo)
      .catch(() => {});
  }, [authLoaded, viewer]);

  const rawUrl = s(info?.project_url) || s(info?.url);
  const url = (() => {
    try {
      const u = new URL(rawUrl);
      return u.protocol === "https:" || u.protocol === "http:" ? u.href : "";
    } catch {
      return "";
    }
  })();
  const message = s(info?.message) ? trText(s(info?.message)) : t("ui.settings_panels.published_in_app_center");

  return (
    <div className="panel-actions">
      <div className="row-inline wrap">
        <span className="badge badge-muted">{t("ui.settings_panels.current_version", { version: version || t("ui.common.unknown") })}</span>
        {url ? (
          <a className="btn ghost" href={url} target="_blank" rel="noreferrer">
            {t("ui.common.project_url")}</a>
        ) : null}
      </div>
      <p className="muted">
        {message}
        {url ? (
          <>
            {" · "}
            <a href={url} target="_blank" rel="noreferrer">
              {url}
            </a>
          </>
        ) : null}
      </p>
    </div>
  );
}

/** 配置损坏恢复：只在 /api/health 报 config_corrupt 时才给按钮。 */
export function RestorePanel() {
  const viewer = useAuth((s) => s.viewer);
  const [health, setHealth] = useState<Row | null>(null);
  const [busy, setBusy] = useState(false);

  const load = async () => {
    try {
      setHealth(await get<Row>("/api/health"));
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const restore = async () => {
    setBusy(true);
    try {
      const r = await post<Row>("/api/config/restore-corrupt", {});
      useUi.getState().toastOk(t("ui.settings_panels.restored_from_backup", { from: s(r.restored_from) }));
      await load();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const corrupt = !!health?.config_corrupt;
  return (
    <div className="panel-actions">
      <p className="muted">
        {corrupt
          ? t("ui.settings_panels.current_config_is_corrupted_it", {
              extra: s(health?.config_backup)
                ? t("ui.settings_panels.backup", { path: s(health?.config_backup) })
                : "",
            })
          : t("ui.settings_panels.configuration_is_healthy_no_restore")}
      </p>
      {corrupt ? (
        <div className="row-inline wrap">
          <button
            className="btn ghost"
            disabled={busy || health?.config_restore_allowed === false}
            hidden={viewer}
            onClick={() => void restore()}
            title={t(health?.config_restore_allowed === false ? "ui.settings_panels.only_gateway_admins_or_nas" : "ui.settings_panels.overwrite_current_configuration_with_latest")}
          >
            {t("ui.common.restore_config_from_backup")}</button>
          <button className="btn ghost" disabled={busy} onClick={() => void load()}>
            {t("ui.common.re_check")}</button>
        </div>
      ) : null}
    </div>
  );
}

/** 封面字段诊断：/api/diag/cover 返回纯文本，定位「字段整批丢失」时用。 */
export function CoverDiagPanel() {
  const viewer = useAuth((s) => s.viewer);
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [open, setOpen] = useState(false);

  const run = async () => {
    if (viewer) return;
    setBusy(true);
    try {
      const out = await getText("/api/diag/cover");
      setText(out);
      setOpen(true);
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  // /api/diag/cover 对访客直接 403：按钮置灰点了只会弹错，这里换成说明文字。
  if (viewer) {
    return <p className="muted">{t("ui.settings_panels.read_only_viewers_cannot_use")}</p>;
  }

  return (
    <div className="panel-actions">
      <button className="btn ghost" disabled={busy} onClick={() => void run()} title={t("ui.settings_panels.report_coverage_of_album_dir")}>
        {t(busy ? "ui.settings_panels.analyzing" : "ui.settings_panels.cover_field_diagnostics")}
      </button>
      <p className="muted">{t("ui.settings_panels.read_only_stats_track_album")}</p>
      {open ? (
        <Modal
          title={t("ui.settings_panels.cover_field_diagnostics")}
          subtitle={t("ui.settings_panels.tracks_unique_albums_and_field")}
          onClose={() => setOpen(false)}
          footer={
            <button className="btn ghost" onClick={() => setOpen(false)}>
              {t("ui.common.close")}</button>
          }
        >
          <pre className="diag-out">{text}</pre>
        </Modal>
      ) : null}
    </div>
  );
}
