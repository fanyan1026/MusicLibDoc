/**
 * 乐库目录：左栏给目录树，右侧给这一层目录下的曲目清单。
 *
 * 目录树由专辑的 dir 现算（buildDirTree）；曲目列表走 /api/tracks/page 服务端分页，
 * 按目录前缀与搜索词在 SQLite 索引上筛选，不再下载整库曲目。
 *
 * 每首曲目行有「智能匹配 / 编辑 / 编辑标签 / 频谱 / 查看专辑」，
 * 顶部对勾选的曲目做批量（下载歌词、修复所选、刮削标签、核对所选），全选只作用于当前筛选结果。
 */
import { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { useLibrary } from "../stores/library";
import { ActionStrip, Badge, Empty, Modal, MoreMenu, SpectrumModal, TrackAudition } from "../components";
import { get, post } from "../api/client";
import { useUi } from "../stores/ui";
import { useStatus } from "../stores/status";
import { useCanWrite } from "../stores/auth";
import { flagBatch, trackMenuItems } from "../trackActions";
import { CandidatePicker } from "./album/CandidatePicker";
import { LyricEditor } from "./album/LyricEditor";
import { LyricsListModal } from "./album/LyricsListModal";
import { TagEditor } from "./album/TagEditor";
import { LyricPreviewModal } from "./AlbumExtra";
import { partialTagMessage, s } from "./album/common";
import type { Job, Track } from "../api/types";
import { trIssue } from "../i18n";
import { t, trText, type MessageKey } from "../i18n";

const PAGE_SIZE = 100;

/** 目录与曲目路径统一成「无首尾斜杠、正斜杠」，方便前缀比较。 */
const norm = (p?: string) => (p || "").replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");

const fmtDur = (d?: number) => {
  if (!d || d < 0) return "-";
  const sec = Math.round(d);
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = sec % 60;
  return h ? `${h}:${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}` : `${m}:${String(s).padStart(2, "0")}`;
};

export default function DirsView() {
  // 只读访客/权限未知时按只读渲染：所有写入口隐藏（后端 RequireWrite 仍兜底）。
  const canWrite = useCanWrite();
  const albums = useLibrary((s) => s.albums);
  const libRev = useLibrary((s) => s.revision);
  const [params, setParams] = useSearchParams();
  const navigate = useNavigate();
  const dir = norm(params.get("dir") || "");
  const q = params.get("q") || "";
  const page = Math.max(0, (Number.parseInt(params.get("page") || "1", 10) || 1) - 1);
  /** 搜索词与页码写进 URL（replace），刷新/切页返回不丢。 */
  const updateParams = (patch: Record<string, string | null>) => {
    const next = new URLSearchParams(params);
    for (const [k, v] of Object.entries(patch)) {
      if (v === null || v === "") next.delete(k);
      else next.set(k, v);
    }
    setParams(next, { replace: true });
  };
  const setQ = (value: string) => updateParams({ q: value, page: null });
  const setPage = (next: number) => updateParams({ page: next > 0 ? String(next + 1) : null });
  const [items, setItems] = useState<Track[]>([]);
  const [total, setTotal] = useState(0);
  // 当前页因坏行被跳过的记录数：总数仍含这些行，不提示会让用户以为曲目丢了。
  const [skipped, setSkipped] = useState(0);
  // 只有本次列表请求成功返回后才按返回的 total 校正越界页码；
  // 首屏/请求中的 total=0 是占位值，直接校正会把 URL 里的越界页码提前抹掉。
  const [listLoaded, setListLoaded] = useState(false);
  const [known, setKnown] = useState<Record<string, Track>>({});
  const [reload, setReload] = useState(0);
  const [loading, setLoading] = useState(false);
  // 列表请求失败不能当「目录为空」：留错误态与重试入口，否则用户会以为曲目丢了。
  const [loadErr, setLoadErr] = useState("");
  // 专辑页用绝对路径（al.dir）比较，所以跳转时要带曲目记录里的原始绝对目录，
  // 不能直接传这里去掉前导斜杠的相对目录。
  const absDir = useMemo(() => {
    if (!dir) return "";
    const hit = albums.find((al) => norm(al.dir) === dir || norm(al.dir).startsWith(dir + "/"));
    if (hit?.dir) return hit.dir;
    const tr = items.find((t) => norm(t.album_dir) === dir || norm(t.album_dir).startsWith(dir + "/"));
    return tr?.album_dir || dir;
  }, [dir, albums, items]);
  const [sel, setSel] = useState<Set<string>>(new Set());
  const [busy, setBusy] = useState("");
  const [editTrack, setEditTrack] = useState<Track | null>(null);
  const [candTrack, setCandTrack] = useState<Track | null>(null);
  const [tagTrack, setTagTrack] = useState<Track | null>(null);
  const [specTrack, setSpecTrack] = useState<Track | null>(null);
  const [playing, setPlaying] = useState<string | null>(null);
  const [batchTag, setBatchTag] = useState(false);
  const [previewTrack, setPreviewTrack] = useState<Track | null>(null);
  const [lyricsOpen, setLyricsOpen] = useState(false);

  const dirRef = useRef(dir);
  const selectSeq = useRef(0);
  const selectAbort = useRef<AbortController | null>(null);
  const mounted = useRef(true);
  const scopeKey = `${dir}\u0000${q.trim()}`;
  const scopeRef = useRef(scopeKey);
  scopeRef.current = scopeKey;
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      selectSeq.current += 1;
      selectAbort.current?.abort();
    };
  }, []);
  useEffect(() => {
    if (dirRef.current !== dir) {
      dirRef.current = dir;
      if (params.get("page")) updateParams({ page: null });
    }
    // 切换目录/搜索词后，之前“全选”请求的结果不再属于当前列表，必须作废。
    selectSeq.current += 1;
    selectAbort.current?.abort();
    selectAbort.current = null;
    setBusy((b) => (b === "select" ? "" : b));
    setSel(new Set());
    setKnown({});
  }, [dir, q]);

  useEffect(() => {
    let alive = true;
    setListLoaded(false);
    const timer = window.setTimeout(() => {
      setLoading(true);
      const qs = new URLSearchParams({ page: String(page + 1), page_size: String(PAGE_SIZE) });
      if (dir) qs.set("dir", dir);
      if (q.trim()) qs.set("q", q.trim());
      get<{ tracks?: Track[]; total?: number; skipped?: number }>(`/api/tracks/page?${qs.toString()}`)
        .then((res) => {
          if (!alive) return;
          const list = res.tracks || [];
          setLoadErr("");
          setItems(list);
          setTotal(Number(res.total) || 0);
          setSkipped(Number(res.skipped) || 0);
          setListLoaded(true);
        })
        .catch((e) => {
          if (!alive) return;
          setLoadErr((e as Error)?.message || "load failed");
          setItems([]);
          setTotal(0);
          setSkipped(0);
          setListLoaded(false);
        })
        .finally(() => {
          if (alive) setLoading(false);
        });
    }, 180);
    return () => {
      alive = false;
      window.clearTimeout(timer);
    };
  }, [dir, q, page, libRev, reload]);

  const pages = Math.max(1, Math.ceil(total / PAGE_SIZE));
  const shown = items;
  const albumCount = dir ? albums.filter((al) => norm(al.dir) === dir || norm(al.dir).startsWith(dir + "/")).length : albums.length;
  const selCount = sel.size;

  useEffect(() => {
    if (listLoaded && page >= pages) updateParams({ page: pages > 1 ? String(pages) : null });
  }, [listLoaded, total, pages, page]);

  const toggle = (id: string) => {
    const checked = sel.has(id);
    setSel((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
    if (checked) {
      setKnown((prev) => {
        if (!(id in prev)) return prev;
        const next = { ...prev };
        delete next[id];
        return next;
      });
    } else {
      const track = items.find((t) => t.id === id);
      if (track) setKnown((prev) => ({ ...prev, [id]: track }));
    }
  };

  const selectAll = async (on: boolean) => {
    if (!on) {
      selectSeq.current += 1;
      selectAbort.current?.abort();
      selectAbort.current = null;
      setBusy((b) => (b === "select" ? "" : b));
      setSel(new Set());
      setKnown({});
      return;
    }
    if (!total) return;
    const req = ++selectSeq.current;
    selectAbort.current?.abort();
    const ctrl = new AbortController();
    selectAbort.current = ctrl;
    const startedScope = scopeKey;
    setBusy("select");
    try {
      const qs = new URLSearchParams({ ids_only: "1" });
      if (dir) qs.set("dir", dir);
      if (q.trim()) qs.set("q", q.trim());
      const res = await get<{ tracks?: Track[] }>(`/api/tracks/page?${qs.toString()}`, ctrl.signal);
      // 旧响应的请求序号/目录/搜索词/卸载任一不匹配都丢弃，避免把旧范围的全选结果
      // 盖到当前列表上（批量操作会作用到错误曲目）。
      if (!mounted.current || req !== selectSeq.current || scopeRef.current !== startedScope) return;
      const list = res.tracks || [];
      // known 只保留已勾选曲目，不再把所有翻过的页永久攒在内存里。
      setKnown(Object.fromEntries(list.map((t) => [t.id, t])));
      setSel(new Set(list.map((t) => t.id)));
    } catch (e) {
      if (!mounted.current || req !== selectSeq.current || scopeRef.current !== startedScope) return;
      useUi.getState().toastErr((e as Error).message);
    } finally {
      if (req === selectSeq.current) {
        selectAbort.current = null;
        setBusy((b) => (b === "select" ? "" : b));
      }
    }
  };

  /** 批量动作：把当前勾选的曲目 ID 交给后端任务。 */
  const run = async (label: string, path: string, body: Record<string, unknown>) => {
    const ids = Array.from(sel);
    if (!ids.length) {
      useUi.getState().toastWarn("先勾选曲目，或用「全选」");
      return;
    }
    setBusy(label);
    try {
      await post<Job>(path, { ...body, ids });
      useUi.getState().toastOk(`${label}：已提交 ${ids.length} 首`);
      void useStatus.getState().refresh();
    } catch (e) {
      useUi.getState().toastErr(`${label}失败：${(e as Error).message}`);
    } finally {
      setBusy("");
    }
  };

  const tagBody = { local_fix: false, download: false, tag_fix: true, album_match: true, instrumental: false, fill_meta: true };

  return (
    <section className="pane">
      <header className="pane-head">
        <div>
          <h2 className="ellipsis" title={dir ? `/${dir}` : ""}>
            {dir ? `/${dir}` : t("ui.common.all_tracks")}
          </h2>
          <p className="muted">
            {t("ui.dirs.tracks_albums", { n: total, albums: albumCount })}
            {selCount ? t("ui.dirs.selected", { n: selCount }) : null}
            {skipped > 0 ? ` · ${t("ui.common.corrupted_records_were_skipped", { n: skipped })}` : ""}
          </p>
        </div>
        <div className="pane-actions">
          {canWrite ? (
            <>
              <button className="btn ghost" disabled={!total || !!busy} onClick={() => void selectAll(true)}>
                {t("ui.dirs.select_all_tracks", { n: total })}
              </button>
              <button className="btn ghost" disabled={!selCount} onClick={() => selectAll(false)}>
                {t("ui.common.deselect_all")}</button>
              <span className="sep" />
              <button className="btn ghost" disabled={!selCount || !!busy} onClick={() => setBatchTag(true)}>
                {selCount ? t("ui.dirs.quick_edit_tags_tracks", { n: selCount }) : t("ui.common.quick_tag_edit")}
              </button>
              <button className="btn" disabled={!selCount || !!busy} onClick={() => setLyricsOpen(true)} title={t("ui.dirs.search_local_and_platform_lyrics")}>
                {t("ui.common.download_lyrics")}</button>
              <button className="btn ghost" disabled={!selCount || !!busy} onClick={() => void run("修复所选", "/api/fix/quick", {})}>
                {t("ui.common.fix_selected")}</button>
              <button className="btn ghost" disabled={!selCount || !!busy} onClick={() => void run("刮削标签", "/api/auto", tagBody)}>
                {t("ui.common.scrape_tags")}</button>
              <button className="btn ghost" disabled={!selCount || !!busy} onClick={() => void run("核对所选", "/api/verify", {})}>
                {t("ui.dirs.verify_selected")}</button>
              {/* 批量人工标记：勾多首时一次提交 */}
              <MoreMenu
                label={t("ui.dirs.batch_mark")}
                items={[
                  { label: "标为已处理", onSelect: () => void flagBatch(Array.from(sel), "perfect", true), hint: "歌词已人工核对，不再自动处理" },
                  { label: "取消已处理标记", onSelect: () => void flagBatch(Array.from(sel), "perfect", false) },
                  { label: "标为纯音乐", onSelect: () => void flagBatch(Array.from(sel), "instrumental", true) },
                  { label: "取消纯音乐标记", onSelect: () => void flagBatch(Array.from(sel), "instrumental", false) },
                  { label: "标为非双语", onSelect: () => void flagBatch(Array.from(sel), "notbilingual", true), hint: "中英同行但不是译文" },
                  { label: "取消非双语标记", onSelect: () => void flagBatch(Array.from(sel), "notbilingual", false) },
                ]}
              />
            </>
          ) : null}
          <button className="btn ghost" onClick={() => setReload((n) => n + 1)}>
            {t("ui.common.refresh_list")}</button>
          {dir ? (
            <button
              className="btn ghost"
              onClick={() => {
                const next = new URLSearchParams(params);
                next.delete("dir");
                next.delete("page");
                setParams(next);
              }}
            >
              {t("ui.common.back_to_all")}</button>
          ) : null}
          {dir ? (
            <button className="btn ghost" onClick={() => navigate(`/albums?dir=${encodeURIComponent(absDir)}`)}>
              {t("ui.dirs.view_on_album_page")}</button>
          ) : null}
        </div>
      </header>

      <div className="toolbar">
        <input className="search" type="search" placeholder={t("ui.common.search_track_album_artist_filename")} value={q} onChange={(e) => setQ(e.target.value)} />
        <span className="spacer" />
        <span className="muted">{t("ui.common.page", { page: page + 1, pages: pages })}</span>
      </div>

      {!albums.length ? <Empty title={t("ui.dirs.library_is_empty")} hint={t("ui.dirs.set_music_library_path_in")} /> : null}
      {albums.length && !items.length && !loading && !loadErr ? <Empty title={t("ui.common.no_matching_tracks_in_this")} hint={t(dir ? "ui.dirs.choose_another_directory_or_clear" : "ui.dirs.try_clearing_search_term")} /> : null}
      {loadErr ? (
        <p className="muted" title={loadErr}>
          {t("ui.common.read_failed_reopen_this_page")}{" "}
          <button className="btn tiny ghost" onClick={() => setReload((n) => n + 1)}>
            {t("ui.common.retry_query")}
          </button>
        </p>
      ) : null}

      {shown.length ? (
        <table className="table tracks">
          <thead>
            <tr>
              <th />
              <th>{t("ui.common.track")}</th>
              <th>{t("ui.dirs.album_artist")}</th>
              <th className="num">{t("ui.dirs.duration")}</th>
              <th>{t("ui.dirs.lyrics")}</th>
              <th>{t("ui.dirs.issues")}</th>
            </tr>
          </thead>
          {shown.map((track) => {
              const issues = track.issues || [];
              const hasLrc = (track.lrc_lines || 0) > 0 || !!track.lrc_path || !!track.lrc_name;
              return (
                <tbody className="track-block" key={track.id}>
                  <tr className="track-info">
                    <td className="check">
                      {canWrite ? (
                        <input type="checkbox" checked={sel.has(track.id)} onChange={() => toggle(track.id)} aria-label={t("ui.common.select", { name: track.title || track.name || "" })} />
                      ) : null}
                    </td>
                    <td>
                      <span className="ellipsis" title={track.path || track.title}>
                        {track.title || track.name || "-"}
                      </span>
                    </td>
                    <td className="muted" data-label={t("ui.common.album")}>
                      <span className="ellipsis" title={`${track.album_name || ""} · ${track.artist || ""}`}>
                        {track.album_name || "-"}{" · "}{track.artist || "-"}
                      </span>
                    </td>
                    <td className="num muted" data-label={t("ui.dirs.duration")}>{fmtDur(track.duration)}</td>
                    <td className="muted" data-label={t("ui.dirs.lyrics")}>{t(track.instrumental ? "ui.common.instrumental" : hasLrc ? "ui.dirs.yes" : "ui.dirs.no")}</td>
                    <td data-label={t("ui.dirs.issues")}>
                      {issues.slice(0, 2).map((i, idx) => (
                        <Badge key={`${i.code || "issue"}-${idx}`} kind={i.level === "high" ? "bad" : "warn"}>
                          {trIssue(i)}
                        </Badge>
                      ))}
                      {issues.length > 2 ? <span className="muted">{`+${issues.length - 2}`}</span> : null}
                    </td>
                  </tr>
                  <tr className="track-actions">
                    <td colSpan={6}>
                      <ActionStrip
                        items={[
                          ...(canWrite
                            ? [
                                {
                                  label: "智能匹配",
                                  onSelect: () => setCandTrack(track),
                                  hint: "多源检索并评估歌词，命中后写入",
                                },
                                {
                                  label: playing === track.id ? "停止试听" : "试听核对",
                                  onSelect: () => setPlaying(playing === track.id ? null : track.id),
                                  hint: "边听边核对歌词时间轴",
                                },
                              ]
                            : [
                                {
                                  label: playing === track.id ? "停止试听" : "试听核对",
                                  onSelect: () => setPlaying(playing === track.id ? null : track.id),
                                  hint: "边听边核对歌词时间轴",
                                },
                              ]),
                          ...(canWrite
                            ? [
                                { label: t("ui.dirs.edit_lyrics"), onSelect: () => setEditTrack(track), hint: "编辑这首歌的 .lrc 并保存" },
                                { label: "编辑标签", onSelect: () => setTagTrack(track), hint: "只改这一首的标题/演唱者/专辑/轨号" },
                                { label: "频谱", onSelect: () => setSpecTrack(track), hint: "查看频谱，判断真假无损；只读" },
                              ]
                            : []),
                          ...trackMenuItems(track, {
                            after: () => setReload((n) => n + 1),
                            onPreviewLyric: () => setPreviewTrack(track),
                            onOpenAlbum: track.album_id
                              ? () => navigate(`/albums?open=${encodeURIComponent(track.album_id as string)}`)
                              : undefined,
                          }),
                        ]}
                      />
                    </td>
                  </tr>
                  {playing === track.id ? (
                    <tr className="audio-row">
                      <td colSpan={6}>
                        <TrackAudition trackId={track.id} />
                      </td>
                    </tr>
                  ) : null}
                </tbody>
              );
            })}
        </table>
      ) : null}

      {pages > 1 ? (
        <nav className="pager">
          <button className="btn tiny" disabled={page === 0} onClick={() => setPage(Math.max(0, page - 1))}>
            {t("ui.common.previous")}</button>
          <span className="muted">{t("ui.common.page", { page: page + 1, pages: pages })}</span>
          <button className="btn tiny" disabled={page >= pages - 1} onClick={() => setPage(Math.min(pages - 1, page + 1))}>
            {t("ui.common.next")}</button>
        </nav>
      ) : null}

      {canWrite && editTrack ? <LyricEditor track={editTrack} onClose={() => setEditTrack(null)} onSaved={() => setReload((n) => n + 1)} /> : null}
      {canWrite && candTrack ? <CandidatePicker track={candTrack} onClose={() => setCandTrack(null)} onSaved={() => setReload((n) => n + 1)} /> : null}
      {canWrite && tagTrack ? (
        <TagEditor
          track={tagTrack}
          dir={tagTrack.album_dir || dir}
          onClose={() => setTagTrack(null)}
          onSaved={() => setReload((n) => n + 1)}
        />
      ) : null}
      {canWrite && specTrack ? (
        <SpectrumModal trackId={specTrack.id} title={specTrack.title || specTrack.name || ""} onClose={() => setSpecTrack(null)} />
      ) : null}
      {previewTrack ? <LyricPreviewModal track={previewTrack} onClose={() => setPreviewTrack(null)} /> : null}
      {canWrite && lyricsOpen ? (
        <LyricsListModal
          tracks={Array.from(sel).map((id) => known[id]).filter(Boolean) as Track[]}
          onClose={() => setLyricsOpen(false)}
          onDone={() => setReload((n) => n + 1)}
        />
      ) : null}
      {canWrite && batchTag ? (
        <BatchTagEditor
          ids={Array.from(sel)}
          trackMap={known}
          onClose={() => setBatchTag(false)}
          onSaved={() => {
            setSel(new Set());
            setReload((n) => n + 1);
          }}
        />
      ) : null}
    </section>
  );
}

/**
 * 批量改标签：对勾选的曲目统一改专辑名 / 专辑艺人 / 演唱者。
 *
 * 接口按目录校验 ids（dir 与曲目必须同目录），所以这里先按 album_dir 分组，
 * 一组一次请求，跨目录勾选也能一次改完。
 */
function BatchTagEditor({ ids, trackMap, onClose, onSaved }: { ids: string[]; trackMap: Record<string, Track>; onClose: () => void; onSaved: () => void }) {
  const [form, setForm] = useState({ album_name: "", album_artist: "", artist: "" });
  const [preview, setPreview] = useState("");
  const [busy, setBusy] = useState("");
  const [done, setDone] = useState("");

  const groups = useMemo(() => {
    const map = new Map<string, string[]>();
    ids.forEach((id) => {
      const t = trackMap[id];
      // 接口按 dir 精确校验，这里必须用曲目记录里的原始目录（保留前导斜杠）。
      const d = (t?.album_dir || "").replace(/\\/g, "/").replace(/\/+$/, "");
      if (!d) return;
      const arr = map.get(d) || [];
      arr.push(id);
      map.set(d, arr);
    });
    return map;
  }, [ids, trackMap]);

  const save = async (dry: boolean) => {
    const dirs = Array.from(groups.keys());
    if (!dirs.length) {
      useUi.getState().toastErr("勾选的曲目没有目录信息，无法批量改标签");
      return;
    }
    const body = {
      album_name: form.album_name.trim(),
      album_artist: form.album_artist.trim(),
      artist: form.artist.trim(),
    };
    if (!body.album_name && !body.album_artist && !body.artist) {
      useUi.getState().toastErr("专辑名、专辑艺人、演唱者至少填一个");
      return;
    }
    setBusy(dry ? "dry" : "save");
    try {
      let changed = 0;
      let failed = 0;
      let failedDirs = 0;
      let partialDirs = 0;
      const errs: string[] = [];
      // 逐目录串行请求；单个目录失败不能丢掉前面已经成功的写入，也不能
      // 直接跳出导致后面目录完全不执行。失败目录单独计数并刷新列表。
      for (const d of dirs) {
        let res: Record<string, unknown>;
        try {
          res = await post<Record<string, unknown>>("/api/tracks/tags/edit", { dir: d, ids: groups.get(d), ...body, dry_run: dry });
        } catch (e) {
          failedDirs++;
          if (errs.length < 3) errs.push(`${d}：${(e as Error).message}`);
          continue;
        }
        const dirChanged = Number(res.changed) || 0;
        const dirFailed = Array.isArray(res.failed) ? (res.failed as unknown[]).map((x) => s(x)) : [];
        changed += dirChanged;
        failed += dirFailed.length;
        if (res.partial) {
          partialDirs++;
          if (errs.length < 3) errs.push(`${d}：${trText(partialTagMessage(dirChanged, dirFailed))}`);
          continue;
        }
        const items = (res.error_items as Array<Record<string, unknown>>) || [];
        items.forEach((x) => {
          const msg = String(x.error || x.reason || "");
          if (msg && errs.length < 3) errs.push(msg);
        });
      }
      const dirTail = failedDirs ? t("ui.dirs.directory_requests_failed", { n: failedDirs }) : "";
      const partialTail = partialDirs ? t("ui.dirs.directories_have_unsynced_index", { n: partialDirs }) : "";
      const tail = errs.length ? `（${errs.join("；")}）` : "";
      const batchTail = dirTail + partialTail;
      if (dry) {
        if (failed > 0 || failedDirs > 0 || partialDirs > 0) {
          setPreview(t("ui.dirs.tracks_will_change_expected_to", { changed, failed, tail: batchTail + tail }));
        } else if (changed > 0) setPreview(t("ui.common.tags_of_tracks_will_change", { changed, dirs: dirs.length }));
        else setPreview(t("ui.dirs.no_changes_selected_tracks_already"));
        return;
      }
      if (failed > 0 || failedDirs > 0 || partialDirs > 0) {
        setPreview(t("ui.dirs.wrote_tracks_failed", { changed, failed, tail: batchTail + tail }));
        useUi.getState().toastErr(t("ui.dirs.batch_tag_edit_succeeded_failed", { changed, failed, tail: batchTail }));
        if (changed > 0 || failedDirs > 0 || partialDirs > 0) onSaved();
        return;
      }
      if (changed === 0) {
        setPreview("字段没有变化，没有写入任何曲目");
        useUi.getState().toastWarn("所选曲目的字段没有变化");
        return;
      }
      setDone(`已写入 ${changed} 首（${dirs.length} 个目录）`);
      useUi.getState().toastOk(`标签已写入 ${changed} 首`);
      onSaved();
      onClose();
    } catch (e) {
      useUi.getState().toastErr(`批量改标签失败：${(e as Error).message}`);
    } finally {
      setBusy("");
    }
  };

  const field = (key: keyof typeof form, label: MessageKey, hint?: MessageKey) => (
    <label className="field">
      <span className="field-label">{t(label)}</span>
      <input className="input" value={form[key]} onChange={(e) => setForm({ ...form, [key]: e.target.value })} />
      {hint ? <span className="field-hint">{t(hint)}</span> : null}
    </label>
  );

  return (
    <Modal
      title={t("ui.common.quick_tag_edit")}
      subtitle={t("ui.dirs.tracks_selected_across_directories", { ids: ids.length, dirs: groups.size })}
      onClose={onClose}
      footer={
        <>
          <button className="btn ghost" disabled={busy === "dry"} onClick={() => void save(true)}>
            {t("ui.common.precheck")}</button>
          <button className="btn primary" disabled={busy === "save"} onClick={() => void save(false)}>
            {t("ui.common.write_tags_2")}</button>
        </>
      }
    >
      {preview ? <p className="muted">{trText(preview)}</p> : null}
      {done ? <p className="muted">{trText(done)}</p> : null}
      {field("album_name", "ui.album_extra.album_title", "ui.dirs.album_name_hint")}
      {field("album_artist", "ui.shared_tag_editor_modal.album_artist")}
      {field("artist", "ui.dirs.track_artist")}
      <p className="muted">{t("ui.dirs.edits_tags_only_not_filenames")}</p>
    </Modal>
  );
}
