/**
 * 乐库专辑：左侧专辑网格 + 打开单张专辑看曲目。
 *
 * 数据只用库里的骨架（专辑 + 统计），曲目明细在打开专辑时按 id 单独取，
 * 万级曲库首屏不会被明细拖慢。
 *
 * 卡片封面下有「查看 / 匹配·下载歌词 / 核对 / 刮削标签」，
 * 顶部对勾选的专辑做批量（匹配、下载歌词、整理、核对、刮削、无损检测），
 * 勾选和全选只作用于当前筛选结果，不动全库。
 */
import { useEffect, useMemo, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { AlbumCover, Empty } from "../components";
import { jobVerdict, post, waitJob } from "../api/client";
import { useUi } from "../stores/ui";
import { useStatus } from "../stores/status";
import AlbumDetail, { stateBadge } from "./AlbumDetail";
import { AlbumPreviewModal } from "./album/AlbumPreviewModal";
import { AlbumVersionPicker } from "./AlbumExtra";
import { useLibrary } from "../stores/library";
import { useAuth } from "../stores/auth";
import type { Album, Job } from "../api/types";
import { t as __t } from "../i18n";

const PAGE_SIZE = 24;
type Filter = "all" | "none" | "matched" | "missing" | "bad" | "warn" | "ok";

const FILTERS: Array<{ key: Filter; label: string }> = [
  { key: "all", label: "全部" },
  { key: "none", label: "未匹配" },
  { key: "matched", label: "已匹配" },
  { key: "missing", label: "缺歌词" },
  { key: "bad", label: "严重问题" },
  { key: "warn", label: "警告提醒" },
  { key: "ok", label: "正常" },
];

/** 已匹配态是 state = auto / auto_version，未匹配是 none / review。 */
function isMatched(al: Album): boolean {
  const st = al.state || "";
  return st === "auto" || st === "auto_version";
}

function albumMatch(al: Album, filter: Filter): boolean {
  const s = al.stats || {};
  const missing = s.missing || 0;
  const bad = s.bad || 0;
  const warn = (s.warn || 0) + (s.info || 0);
  const ok = s.ok || 0;
  if (filter === "all") return true;
  if (filter === "none") return !isMatched(al);
  if (filter === "matched") return isMatched(al);
  if (filter === "missing") return missing > 0;
  if (filter === "bad") return bad > 0;
  if (filter === "warn") return warn > 0;
  return ok > 0 && !missing && !bad && !warn;
}

export default function AlbumsView() {
  // 只读访客：不展示任何批量/行内写操作入口，后端仍兜底拦截。
  const viewer = useAuth((s) => s.viewer);
  const albums = useLibrary((s) => s.albums);
  const loading = useLibrary((s) => s.loading);
  const loaded = useLibrary((s) => s.loaded);
  const error = useLibrary((s) => s.error);
  const loadLibrary = useLibrary((s) => s.loadLibrary);
  const [params, setParams] = useSearchParams();
  const rawFilter = params.get("filter") || "";
  const filter: Filter = FILTERS.some((f) => f.key === rawFilter) ? (rawFilter as Filter) : "all";
  const query = params.get("q") || "";
  const rawPage = Math.max(0, (Number.parseInt(params.get("page") || "1", 10) || 1) - 1);
  /** 筛选、搜索词、页码统一写进 URL（replace 避免每敲一个字多一条历史），刷新/后退可恢复。 */
  const updateParams = (patch: Record<string, string | null>, push = false) => {
    const next = new URLSearchParams(params);
    for (const [k, v] of Object.entries(patch)) {
      if (v === null || v === "") next.delete(k);
      else next.set(k, v);
    }
    setParams(next, { replace: !push });
  };
  const setFilter = (f: Filter) => updateParams({ filter: f === "all" ? null : f, page: null });
  const setQuery = (q: string) => updateParams({ q, page: null });
  const setPage = (next: number) => updateParams({ page: next > 0 ? String(next + 1) : null });
  const [sel, setSel] = useState<Set<string>>(new Set());
  const [openId, setOpenId] = useState<string | null>(null);
  const [previewId, setPreviewId] = useState<string | null>(null);
  // 卡片上「下载歌词」和「歌词对比」打开的是同一张歌词列表弹窗，只是标题不同：
  // 点「下载歌词」先列出本地与平台歌词供勾选确认，不直接自动下载。
  const [previewTitle, setPreviewTitle] = useState("歌词对比");
  const [matchId, setMatchId] = useState<string | null>(null);
  const [busy, setBusy] = useState("");

  const artist = params.get("artist") || "";
  const dir = params.get("dir") || "";
  // 从「乐库目录」点某首曲目的「专辑」按钮过来时会带 ?open=<album_id>，直接展开详情。
  const openParam = params.get("open") || "";
  const activeId = openId || openParam;

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    const dirN = dir.replace(/\\/g, "/").replace(/\/+$/, "");
    return albums.filter((al) => {
      if (artist && al.artist_id !== artist) return false;
      if (dirN) {
        const ad = (al.dir || "").replace(/\\/g, "/").replace(/\/+$/, "");
        if (!(ad === dirN || ad.startsWith(dirN + "/"))) return false;
      }
      if (!albumMatch(al, filter)) return false;
      if (q && !(`${al.name} ${al.artist}`.toLowerCase().includes(q))) return false;
      return true;
    });
  }, [albums, artist, dir, filter, query]);

  const scopeKey = `${artist}\u0000${dir}`;
  const scopeRef = useRef(scopeKey);
  useEffect(() => {
    // 左栏切换歌手/目录属于外部 URL 变化，换范围时回到第一页（保留筛选与搜索词）。
    if (scopeRef.current !== scopeKey) {
      scopeRef.current = scopeKey;
      if (params.get("page")) updateParams({ page: null });
    }
  }, [scopeKey]);

  const pages = Math.max(1, Math.ceil(filtered.length / PAGE_SIZE));
  // 结果收缩后当前页可能越界：先夹到有效范围，再把 URL 里的页码夹回有效值，避免出现空白页。
  const safePage = Math.min(rawPage, pages - 1);
  const shown = filtered.slice(safePage * PAGE_SIZE, safePage * PAGE_SIZE + PAGE_SIZE);
  useEffect(() => {
    // 曲库还没加载完时不能按空结果把 URL 页码夹掉，否则刷新恢复第 2 页会先被删成第 1 页。
    if (loaded && rawPage !== safePage) updateParams({ page: safePage > 0 ? String(safePage + 1) : null });
  }, [loaded, rawPage, safePage]);

  // 筛选变了就把选择收回当前结果里，避免「选中了却看不见」。
  useEffect(() => {
    const alive = new Set(filtered.map((al) => al.id));
    setSel((prev) => {
      const next = new Set(Array.from(prev).filter((id) => alive.has(id)));
      return next.size === prev.size ? prev : next;
    });
  }, [filtered]);

  // 歌手/目录是用户数据原样展示；筛选无匹配时的静态回退文案仍要翻译。
  const matchedArtist = artist ? albums.find((a) => a.artist_id === artist)?.artist : "";
  const title = artist ? (matchedArtist || __t("歌手")) : dir ? (dir.split("/").pop() || dir) : __t("乐库专辑");
  const selCount = sel.size;

  const toggle = (id: string) => {
    setSel((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const selectAll = (on: boolean) => {
    setSel(on ? new Set(filtered.map((al) => al.id)) : new Set());
  };

  /** 批量动作统一走后台任务，点完立刻刷新一次状态让顶栏任务条出现。 */
  const run = async (label: string, path: string, body: Record<string, unknown>, needSel = true) => {
    const ids = needSel ? Array.from(sel) : filtered.map((al) => al.id);
    if (needSel && !ids.length) {
      useUi.getState().toastWarn("先勾选专辑，或用「全选当前」");
      return;
    }
    setBusy(label);
    try {
      await post<Job>(path, { ...body, album_ids: ids });
      useUi.getState().toastOk(`${label}：已提交 ${ids.length} 张专辑`);
      void useStatus.getState().refresh();
    } catch (e) {
      useUi.getState().toastErr(`${label}失败：${(e as Error).message}`);
    } finally {
      setBusy("");
    }
  };

  /** 单张卡片上的动作：只报一张，失败提示带上专辑名。
   *  「匹配专辑」是短任务，直接等结果并把平台有没有找到说出来；其他动作是
   *  长任务，只报已提交，进度看顶栏任务条。 */
  const runOne = async (al: Album, label: string, path: string, body: Record<string, unknown>) => {
    setBusy(`${al.id}:${label}`);
    try {
      const job = await post<Job>(path, { ...body, album_ids: [al.id] });
      if (label === "匹配专辑") {
        const done = await waitJob(job.id, 90000);
        const v = jobVerdict(done);
        if (v.ok) useUi.getState().toastOk(`${al.name}：${v.text}`);
        else useUi.getState().toastErr(`${al.name}：${v.text}`);
        await loadLibrary();
      } else {
        useUi.getState().toastOk(`${al.name}：${label}已提交`);
      }
      void useStatus.getState().refresh();
    } catch (e) {
      useUi.getState().toastErr(`${al.name} ${label}失败：${(e as Error).message}`);
    } finally {
      setBusy("");
    }
  };

  const tagBody = { local_fix: false, download: false, tag_fix: true, album_match: true, instrumental: false, fill_meta: true };

  /** 真假无损检测：勾选专辑时只测所选，未勾选时仍是整库任务。 */
  const runLossless = async (force: boolean) => {
    const ids = Array.from(sel);
    const scoped = ids.length > 0;
    const label = scoped ? (force ? "重新检测所选" : "无损检测所选") : (force ? "重新检测" : "无损检测");
    setBusy(label);
    try {
      await post<Job>("/api/lossless", scoped ? { force, album_ids: ids } : { force });
      const scope = scoped ? `所选 ${ids.length} 张专辑` : "整库";
      const mode = force ? "强制重测" : "按需检测";
      useUi.getState().toastOk(`${label}：已提交，${scope}${mode}，进度见任务条`);
      void useStatus.getState().refresh();
    } catch (e) {
      useUi.getState().toastErr(`${label}失败：${(e as Error).message}`);
    } finally {
      setBusy("");
    }
  };

  const previewAlbum = previewId ? albums.find((a) => a.id === previewId) : null;
  // 手动匹配弹窗：卡片上的匹配/重新匹配都走它，不直接自动匹配。
  const matchAlbum = matchId ? albums.find((a) => a.id === matchId) || null : null;

  return (
    <section className="pane">
      <header className="pane-head">
        <div>
          <h2>{title}</h2>
          <p className="muted">
            {__t(`${filtered.length} 张专辑 / 共 ${albums.length} 张`)}
            {__t(selCount ? ` · 已选 ${selCount} 张` : "")}
          </p>
        </div>
        <div className="pane-actions">
          {!viewer ? (
            <>
              <button className="btn ghost" disabled={!filtered.length} onClick={() => selectAll(true)}>
                {__t(`全选专辑（${filtered.length} 张）`)}
              </button>
              <button className="btn ghost" disabled={!selCount} onClick={() => selectAll(false)}>
                {__t("取消全选")}</button>
              <span className="sep" />
              <button
                className="btn ghost"
                disabled={!selCount || !!busy}
                onClick={() => void run("自动匹配所选", "/api/albums/resolve", {})}
                title={__t("按勾选的专辑批量自动检索平台并绑定，只建映射、不下载歌词")}
              >
                {__t("自动匹配所选")}</button>
              <button
                className="btn"
                disabled={!selCount || !!busy}
                onClick={() => void run("下载歌词", "/api/download", { mode: "missing" })}
              >
                {__t("下载歌词")}</button>
              <button
                className="btn ghost"
                disabled={!selCount || !!busy}
                onClick={() => void run("整理所选", "/api/auto", {})}
              >
                {__t("整理所选")}</button>
              <button
                className="btn ghost"
                disabled={!selCount || !!busy}
                onClick={() => void run("核对歌词", "/api/verify", {})}
              >
                {__t("核对歌词")}</button>
              <button
                className="btn ghost"
                disabled={!selCount || !!busy}
                onClick={() => void run("刮削标签", "/api/auto", tagBody)}
              >
                {__t("刮削标签")}</button>
              <span className="sep" />
              <button
                className="btn ghost"
                disabled={!!busy}
                onClick={() => void runLossless(false)}
                title={__t(selCount ? "只检测所选专辑里还没测过的曲目" : "整库按需检测：只测还没测过的")}
              >
                {selCount ? `${__t("无损检测所选")}（${selCount}）` : __t("无损检测")}</button>
              <button
                className="btn ghost"
                disabled={!!busy}
                onClick={() => void runLossless(true)}
                title={__t(selCount ? "强制重测所选专辑，已测过的也重来" : "整库强制重测，已测过的也重来")}
              >
                {selCount ? `${__t("重新检测所选")}（${selCount}）` : __t("重新检测")}</button>
            </>
          ) : null}
          <button className="btn ghost" onClick={() => void loadLibrary()}>
            {__t("刷新列表")}</button>
          {(artist || dir) ? (
            <button
              className="btn ghost"
              onClick={() => {
                const next = new URLSearchParams(params);
                next.delete("artist");
                next.delete("dir");
                next.delete("page");
                setParams(next);
              }}
            >
              {__t("清除筛选")}</button>
          ) : null}
        </div>
      </header>

      <div className="toolbar">
        <div className="chips">
          {FILTERS.map((f) => (
            <button key={f.key} className={`chip ${filter === f.key ? "active" : ""}`} onClick={() => setFilter(f.key)}>
              {__t(f.label)}
            </button>
          ))}
        </div>
        <input className="search" type="search" placeholder={__t("搜索专辑 / 歌手")} value={query} onChange={(e) => setQuery(e.target.value)} />
      </div>

      {error ? <p className="error">{__t(error)}</p> : null}
      {!error && !loading && !filtered.length ? (
        <Empty title={__t("没有符合条件的专辑")} hint={__t("换个筛选条件，或先点右上角「扫描音乐库」。")} />
      ) : null}

      <div className="album-grid">
        {shown.map((al) => {
          const matched = isMatched(al);
          const picked = sel.has(al.id);
          const cardBusy = busy.startsWith(`${al.id}:`);
          return (
            <div key={al.id} className={`album-card ${picked ? "picked" : ""}`}>
              <div className="cover">
                <button className="cover-btn" title={__t("打开专辑详情")} onClick={() => setOpenId(al.id)}>
                  <AlbumCover src={al.cover} alt={al.name} />
                </button>
                <label className="sel" title={__t("勾选这张专辑")}>
                  <input type="checkbox" checked={picked} onChange={() => toggle(al.id)} />
                </label>
              </div>
              <div className="album-meta">
                <strong className="ellipsis" title={al.name}>
                  {al.name}
                </strong>
                <span className="muted ellipsis">{al.artist}</span>
                <div className="album-badges">
                  {stateBadge(al)}
                  <span className="muted">{__t(`${al.stats?.tracks || 0} 首`)}</span>
                </div>
              </div>
              <div className="album-actions">
                <button
                  className="btn tiny span2"
                  disabled={cardBusy}
                  hidden={viewer}
                  title={__t("手动匹配这一张：可改专辑名/歌手/平台再查，只建立平台专辑映射，不下载歌词")}
                  onClick={() => setMatchId(al.id)}
                >
                  {__t(matched ? "重新匹配专辑" : "匹配专辑")}
                </button>
                <button className="btn tiny" onClick={() => setOpenId(al.id)}>
                  {__t("查看专辑")}</button>
                <button
                  className="btn tiny"
                  disabled={cardBusy || !matched}
                  hidden={viewer}
                  title={__t(matched ? "手动选择：打开歌词列表，勾选要写盘的曲目再下载" : "先点「匹配专辑」")}
                  onClick={() => {
                    setPreviewTitle("下载歌词");
                    setPreviewId(al.id);
                  }}
                >
                  {__t("下载歌词")}</button>
                {matched && !viewer ? (
                  <button
                    className="btn tiny ghost"
                    disabled={cardBusy}
                    onClick={() => void runOne(al, "核对歌词", "/api/verify", {})}
                  >
                    {__t("核对歌词")}</button>
                ) : null}
                <button
                  className="btn tiny ghost"
                  disabled={cardBusy || !matched}
                  hidden={viewer}
                  title={__t(matched ? "打开即逐首检索，本地与平台歌词无论差异大小都并排显示" : "先点「匹配专辑」")}
                  onClick={() => {
                    setPreviewTitle("歌词对比");
                    setPreviewId(al.id);
                  }}
                >
                  {__t("歌词对比")}</button>
                <button
                  className="btn tiny ghost span2"
                  disabled={cardBusy}
                  hidden={viewer}
                  onClick={() => void runOne(al, "刮削标签", "/api/auto", tagBody)}
                >
                  {__t("刮削标签")}</button>
              </div>
            </div>
          );
        })}
      </div>

      {pages > 1 ? (
        <nav className="pager">
          <button className="btn tiny" disabled={safePage === 0} onClick={() => setPage(Math.max(0, safePage - 1))}>
            {__t("上一页")}</button>
          <span className="muted">{__t(`第 ${safePage + 1} / ${pages} 页`)}</span>
          <button className="btn tiny" disabled={safePage >= pages - 1} onClick={() => setPage(Math.min(pages - 1, safePage + 1))}>
            {__t("下一页")}</button>
        </nav>
      ) : null}

      {activeId ? (
        <AlbumDetail
          id={activeId}
          onClose={() => {
            setOpenId(null);
            if (openParam) {
              const next = new URLSearchParams(params);
              next.delete("open");
              setParams(next);
            }
          }}
        />
      ) : null}

      {matchAlbum ? (
        <AlbumVersionPicker album={matchAlbum} onClose={() => setMatchId(null)} onDone={() => void loadLibrary()} />
      ) : null}
      {previewAlbum ? <AlbumPreviewModal album={previewAlbum} title={__t(previewTitle)} onClose={() => setPreviewId(null)} /> : null}
    </section>
  );
}


