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
import { t, trText, type MessageKey } from "../i18n";

const PAGE_SIZE = 24;
type Filter = "all" | "none" | "matched" | "missing" | "bad" | "warn" | "ok";

const FILTERS: Array<{ key: Filter; label: MessageKey }> = [
  { key: "all", label: "ui.albums.filter_all" },
  { key: "none", label: "ui.albums.filter_none" },
  { key: "matched", label: "ui.albums.filter_matched" },
  { key: "missing", label: "ui.albums.filter_missing" },
  { key: "bad", label: "ui.albums.filter_bad" },
  { key: "warn", label: "ui.albums.filter_warn" },
  { key: "ok", label: "ui.albums.filter_ok" },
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
  const [previewTitle, setPreviewTitle] = useState<MessageKey>("ui.common.lyrics_compare");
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
  const title = artist ? (matchedArtist || t("ui.common.artist")) : dir ? (dir.split("/").pop() || dir) : t("ui.albums.albums_2");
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
            {t("ui.albums.albums", { filtered: filtered.length, all: albums.length })}
            {selCount ? t("ui.albums.selected_albums", { n: selCount }) : null}
          </p>
        </div>
        <div className="pane-actions">
          {!viewer ? (
            <>
              <button className="btn ghost" disabled={!filtered.length} onClick={() => selectAll(true)}>
                {t("ui.albums.select_all_albums", { n: filtered.length })}
              </button>
              <button className="btn ghost" disabled={!selCount} onClick={() => selectAll(false)}>
                {t("ui.common.deselect_all")}</button>
              <span className="sep" />
              <button
                className="btn ghost"
                disabled={!selCount || !!busy}
                onClick={() => void run("自动匹配所选", "/api/albums/resolve", {})}
                title={t("ui.albums.search_platforms_and_bind_selected")}
              >
                {t("ui.common.auto_match_selected")}</button>
              <button
                className="btn"
                disabled={!selCount || !!busy}
                onClick={() => void run("下载歌词", "/api/download", { mode: "missing" })}
              >
                {t("ui.common.download_lyrics")}</button>
              <button
                className="btn ghost"
                disabled={!selCount || !!busy}
                onClick={() => void run("整理所选", "/api/auto", {})}
              >
                {t("ui.albums.organize_selected")}</button>
              <button
                className="btn ghost"
                disabled={!selCount || !!busy}
                onClick={() => void run("核对歌词", "/api/verify", {})}
              >
                {t("ui.common.verify_lyrics")}</button>
              <button
                className="btn ghost"
                disabled={!selCount || !!busy}
                onClick={() => void run("刮削标签", "/api/auto", tagBody)}
              >
                {t("ui.common.scrape_tags")}</button>
              <span className="sep" />
              <button
                className="btn ghost"
                disabled={!!busy}
                onClick={() => void runLossless(false)}
                title={t(selCount ? "ui.albums.only_check_untested_tracks_in" : "ui.albums.whole_library_on_demand_only")}
              >
                {selCount ? `${t("ui.common.check_selected")}（${selCount}）` : t("ui.common.lossless_check")}</button>
              <button
                className="btn ghost"
                disabled={!!busy}
                onClick={() => void runLossless(true)}
                title={t(selCount ? "ui.albums.force_re_check_selected_albums" : "ui.albums.force_re_test_whole_library")}
              >
                {selCount ? `${t("ui.common.re_check_selected")}（${selCount}）` : t("ui.common.re_check")}</button>
            </>
          ) : null}
          <button className="btn ghost" onClick={() => void loadLibrary()}>
            {t("ui.common.refresh_list")}</button>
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
              {t("ui.common.clear_filters")}</button>
          ) : null}
        </div>
      </header>

      <div className="toolbar">
        <div className="chips">
          {FILTERS.map((f) => (
            <button key={f.key} className={`chip ${filter === f.key ? "active" : ""}`} onClick={() => setFilter(f.key)}>
              {t(f.label)}
            </button>
          ))}
        </div>
        <input className="search" type="search" placeholder={t("ui.common.search_album_artist")} value={query} onChange={(e) => setQuery(e.target.value)} />
      </div>

      {error ? <p className="error">{trText(error)}</p> : null}
      {!error && !loading && !filtered.length ? (
        <Empty title={t("ui.common.no_matching_albums")} hint={t("ui.albums.change_filters_or_click_scan")} />
      ) : null}

      <div className="album-grid">
        {shown.map((al) => {
          const matched = isMatched(al);
          const picked = sel.has(al.id);
          const cardBusy = busy.startsWith(`${al.id}:`);
          return (
            <div key={al.id} className={`album-card ${picked ? "picked" : ""}`}>
              <div className="cover">
                <button className="cover-btn" title={t("ui.albums.open_album_details")} onClick={() => setOpenId(al.id)}>
                  <AlbumCover src={al.cover} alt={al.name} />
                </button>
                <label className="sel" title={t("ui.albums.select_this_album")}>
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
                  <span className="muted">{t("ui.common.tracks", { n: al.stats?.tracks || 0 })}</span>
                </div>
              </div>
              <div className="album-actions">
                <button
                  className="btn tiny span2"
                  disabled={cardBusy}
                  hidden={viewer}
                  title={t("ui.albums.match_this_album_manually_edit")}
                  onClick={() => setMatchId(al.id)}
                >
                  {t(matched ? "ui.common.rematch_album" : "ui.common.match_album")}
                </button>
                <button className="btn tiny" onClick={() => setOpenId(al.id)}>
                  {t("ui.common.view_album")}</button>
                <button
                  className="btn tiny"
                  disabled={cardBusy || !matched}
                  hidden={viewer}
                  title={t(matched ? "ui.albums.manual_open_lyrics_list_tick" : "ui.albums.click_match_album_first")}
                  onClick={() => {
                    setPreviewTitle("ui.common.download_lyrics");
                    setPreviewId(al.id);
                  }}
                >
                  {t("ui.common.download_lyrics")}</button>
                {matched && !viewer ? (
                  <button
                    className="btn tiny ghost"
                    disabled={cardBusy}
                    onClick={() => void runOne(al, "核对歌词", "/api/verify", {})}
                  >
                    {t("ui.common.verify_lyrics")}</button>
                ) : null}
                <button
                  className="btn tiny ghost"
                  disabled={cardBusy || !matched}
                  hidden={viewer}
                  title={t(matched ? "ui.albums.search_track_by_track_on" : "ui.albums.click_match_album_first")}
                  onClick={() => {
                    setPreviewTitle("ui.common.lyrics_compare");
                    setPreviewId(al.id);
                  }}
                >
                  {t("ui.common.lyrics_compare")}</button>
                <button
                  className="btn tiny ghost span2"
                  disabled={cardBusy}
                  hidden={viewer}
                  onClick={() => void runOne(al, "刮削标签", "/api/auto", tagBody)}
                >
                  {t("ui.common.scrape_tags")}</button>
              </div>
            </div>
          );
        })}
      </div>

      {pages > 1 ? (
        <nav className="pager">
          <button className="btn tiny" disabled={safePage === 0} onClick={() => setPage(Math.max(0, safePage - 1))}>
            {t("ui.common.previous")}</button>
          <span className="muted">{t("ui.common.page", { page: safePage + 1, pages: pages })}</span>
          <button className="btn tiny" disabled={safePage >= pages - 1} onClick={() => setPage(Math.min(pages - 1, safePage + 1))}>
            {t("ui.common.next")}</button>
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
      {previewAlbum ? <AlbumPreviewModal album={previewAlbum} title={t(previewTitle)} onClose={() => setPreviewId(null)} /> : null}
    </section>
  );
}


