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
import { t as __t } from "../../i18n";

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
    return <p className="muted">{__t("只读访客不能使用目录权限体检")}</p>;
  }

  return (
    <div className="panel-actions">
      <div className="row-inline wrap">
        <button className="btn ghost" disabled={!!busy || running} hidden={viewer} onClick={() => void refresh()}>
          {__t("重新探测目录权限")}</button>
        <button className="btn ghost" disabled={!!busy || !running} hidden={viewer} onClick={() => void cancel()}>
          {__t("取消体检")}</button>
        <a className="btn ghost" href={apiUrl("/api/dirprobe/failed")} target="_blank" rel="noreferrer">
          {__t("下载失败目录清单")}</a>
        <span className="badge badge-muted">
          {__t(running ? "体检进行中…" : data?.probed ? `上次体检 ${s(data.at)}` : "未体检")}
        </span>
      </div>
      {warnings.length ? <p className="muted">{__t(warnings.map((w) => s(w)).join("；"))}</p> : null}
      {results.length ? (
        <ul className="mini-list">
          {results.slice(0, 6).map((r, i) => {
            const failed = (r.failed as Row[]) || [];
            return (
              <li key={`${s(r.dir)}-${i}`}>
                <span className="mono ellipsis" title={s(r.dir)}>
                  {s(r.dir)}
                </span>{" "}
                <Badge kind={failed.length ? "bad" : "ok"}>{__t(failed.length ? `${failed.length} 个不可读` : "可读")}</Badge>
              </li>
            );
          })}
        </ul>
      ) : data?.probed ? (
        <p className="muted">{__t("所有音乐目录都可读。")}</p>
      ) : (
        <p className="muted">{__t("点「重新探测」才会全库遍历，平时不自动扫盘。")}</p>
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
        {__t(`试听缓存 ${num(data?.files)} 个 / ${humanBytes(data?.bytes)}；封面缓存 ${num(data?.cover_files)} 个 / ${humanBytes(data?.cover_bytes)}（上限软限制 ${humanBytes(data?.cover_limit_bytes)}）`)}
      </p>
      {data?.cover_stats_error ? <p className="error">{__t(s(data.cover_stats_error))}</p> : null}
      <div className="row-inline wrap">
        <button className="btn ghost" disabled={!!busy} hidden={viewer} onClick={() => void clearPlay()}>
          {__t("清理试听缓存")}</button>
        <button className="btn ghost" disabled={!!busy || !!data?.job_busy} hidden={viewer} onClick={() => void clearCover()} title={__t("只删没有被曲库引用的封面，被引用的不会动")}>
          {__t("清理封面缓存")}</button>
        <button className="btn ghost" disabled={!!busy} onClick={() => void load()}>
          {__t("刷新占用")}</button>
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
      setText(s(r.text) || "（日志为空）");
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
          {__t("查看运行日志")}</button>
        {viewer ? <span className="muted">{__t("只读访客不能查看运行日志")}</span> : null}
        {authLoaded && !viewer ? (
          <a className="btn ghost" href={apiUrl("/api/report?format=csv")} target="_blank" rel="noreferrer">
            {__t("导出问题清单 CSV")}</a>
        ) : null}
      </div>
      {open ? (
        <div className="log-box">
          <div className="row-inline">
            <b>{__t("日志尾巴（最多 400 行）")}</b>
            <span className="spacer" />
            <button className="btn tiny ghost" onClick={() => void load()}>
              {__t("刷新")}</button>
            <button className="btn tiny ghost" onClick={() => setOpen(false)}>
              {__t("收起")}</button>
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
      : __t("时间未知");
    const title = s(it.title) ? __t(s(it.title)) : __t("扫描任务");
    return __t("{time} · {title}（跳过 {skipped} / 空根 {empty} / 坏根 {bad}）", {
      time,
      title,
      skipped: num(it.skipped),
      empty: num(it.empty_roots),
      bad: num(it.bad_roots),
    });
  };

  // 清单含完整路径，后端对访客一律 403：面板只留说明，不渲染选任务/下载控件。
  if (viewer) {
    return <p className="muted">{__t("只读访客不能查看扫描诊断清单")}</p>;
  }

  return (
    <div className="panel-actions">
      <div className="row-inline wrap">
        <select
          className="input scan-diag-select"
          value={jobId}
          disabled={!items.length || busy}
          aria-label={__t("选择扫描任务")}
          onChange={(e) => setJobId(e.target.value)}
        >
          {items.length ? null : <option value="">{__t("还没有可下载的诊断清单")}</option>}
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
          {__t("下载诊断清单")}</a>
        <button className="btn tiny ghost" disabled={busy} onClick={() => void load()}>
          {__t("刷新")}</button>
      </div>
      <p className="muted">
        {__t(items.length
          ? "清单是纯文本，含完整路径：跳过目录、可疑空根、不可访问的音乐根都在里面。"
          : "先跑一次扫描；扫描结束后这里会列出最近 20 份可下载的诊断清单。")}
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
          {__t("统计库根目录")}</button>
        {data ? <span className="muted">{__t("{n} 个一级目录", { n: ((data.names as unknown[]) || []).length })}</span> : null}
      </div>
      {data ? (
        <ul className="mini-list">
          {((data.names as unknown[]) || []).slice(0, 30).map((x, i) => (
            <li key={`${s(x)}-${i}`} className="mono ellipsis" title={s(x)}>
              {s(x)}
            </li>
          ))}
          {((data.names as unknown[]) || []).length > 30 ? <li className="muted">{__t("…只显示前 30 个")}</li> : null}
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
  const message = s(info?.message) || "已上架飞牛应用中心，请前往应用中心检查更新；源码与问题反馈见项目地址。";

  return (
    <div className="panel-actions">
      <div className="row-inline wrap">
        <span className="badge badge-muted">{__t("当前版本 {version}", { version: version || __t("未知") })}</span>
        {url ? (
          <a className="btn ghost" href={url} target="_blank" rel="noreferrer">
            {__t("项目地址")}</a>
        ) : null}
      </div>
      <p className="muted">
        {__t(message)}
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
      useUi.getState().toastOk(__t("已从备份恢复：{from}", { from: s(r.restored_from) }));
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
          ? __t("当前配置处于损坏状态，可用备份恢复{extra}。", {
              extra: s(health?.config_backup)
                ? __t("（备份：{path}）", { path: s(health?.config_backup) })
                : "",
            })
          : __t("当前配置正常，无需恢复。")}
      </p>
      {corrupt ? (
        <div className="row-inline wrap">
          <button
            className="btn ghost"
            disabled={busy || health?.config_restore_allowed === false}
            hidden={viewer}
            onClick={() => void restore()}
            title={__t(health?.config_restore_allowed === false ? "只允许网关管理员或 NAS 本机恢复" : "用最近一次可用备份覆盖当前配置")}
          >
            {__t("从备份恢复配置")}</button>
          <button className="btn ghost" disabled={busy} onClick={() => void load()}>
            {__t("重新检测")}</button>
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
    return <p className="muted">{__t("只读访客不能使用诊断接口")}</p>;
  }

  return (
    <div className="panel-actions">
      <button className="btn ghost" disabled={busy} onClick={() => void run()} title={__t("统计 album_dir / 内嵌封面字段 / 老字段的覆盖率")}>
        {__t(busy ? "正在统计…" : "封面字段诊断")}
      </button>
      <p className="muted">{__t("只读统计：看曲目的专辑目录与封面字段覆盖率，不改任何文件。")}</p>
      {open ? (
        <Modal
          title={__t("封面字段诊断")}
          subtitle={__t("tracks / unique albums 与字段覆盖率")}
          onClose={() => setOpen(false)}
          footer={
            <button className="btn ghost" onClick={() => setOpen(false)}>
              {__t("关闭")}</button>
          }
        >
          <pre className="diag-out">{text}</pre>
        </Modal>
      ) : null}
    </div>
  );
}
