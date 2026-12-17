/**
 * 乐库目录：左栏给目录树，右侧给这一层目录下的曲目清单。
 *
 * 目录树由专辑的 dir 现算（buildDirTree）；曲目来自 store 里的 tracks 映射，
 * 只按 album_dir 前缀筛选，不再逐张专辑打接口。
 *
 * 按钮口径对齐旧版：每首曲目行有「智能匹配 / 编辑 / 编辑标签 / 频谱 / 查看专辑」，
 * 顶部对勾选的曲目做批量（下载歌词、修复所选、刮削标签、核对所选），全选只作用于当前列表。
 */
import { useEffect, useMemo, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { useLibrary } from "../stores/library";
import { ActionStrip, Badge, Empty, Modal, MoreMenu, SpectrumModal, TrackAudition } from "../components";
import { post } from "../api/client";
import { useUi } from "../stores/ui";
import { useStatus } from "../stores/status";
import { flagBatch, trackMenuItems } from "../trackActions";
import { CandidatePicker } from "./album/CandidatePicker";
import { LyricEditor } from "./album/LyricEditor";
import { LyricsListModal } from "./album/LyricsListModal";
import { TagEditor } from "./album/TagEditor";
import { LyricPreviewModal } from "./AlbumExtra";
import type { Job, Track } from "../api/types";
import { trIssue } from "../i18n";
import { t as __t } from "../i18n";

const PAGE_SIZE = 200;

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
  const albums = useLibrary((s) => s.albums);
  const tracks = useLibrary((s) => s.tracks);
  const loadTracks = useLibrary((s) => s.loadTracks);
  const [params, setParams] = useSearchParams();
  const navigate = useNavigate();
  const dir = norm(params.get("dir") || "");
  // 专辑页用绝对路径（al.dir）比较，所以跳转时要带曲目记录里的原始绝对目录，
  // 不能直接传这里去掉前导斜杠的相对目录。
  const absDir = useMemo(() => {
    if (!dir) return "";
    const hit = albums.find((al) => norm(al.dir) === dir || norm(al.dir).startsWith(dir + "/"));
    if (hit?.dir) return hit.dir;
    const tr = Object.values(tracks).find((t) => norm(t.album_dir) === dir || norm(t.album_dir).startsWith(dir + "/"));
    return tr?.album_dir || dir;
  }, [dir, albums, tracks]);
  const [q, setQ] = useState("");
  const [page, setPage] = useState(0);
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

  useEffect(() => {
    if (!Object.keys(tracks).length) void loadTracks();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => setPage(0), [dir, q]);

  const listing = useMemo(() => {
    const needle = q.trim().toLowerCase();
    const items: Track[] = [];
    for (const t of Object.values(tracks)) {
      const tdir = norm(t.album_dir);
      if (dir && !(tdir === dir || tdir.startsWith(dir + "/"))) continue;
      if (needle && !`${t.title || t.name || ""} ${t.album_name || ""} ${t.artist || ""} ${t.path || ""}`.toLowerCase().includes(needle)) continue;
      items.push(t);
    }
    // 同一目录里先按专辑，再按碟号、轨道号（数字比较，避免 10 排在 2 前面）。
    items.sort((a, b) => {
      const ad = `${norm(a.album_dir)}|${a.album_name || ""}`;
      const bd = `${norm(b.album_dir)}|${b.album_name || ""}`;
      if (ad !== bd) return ad.localeCompare(bd, "zh-CN");
      const disc = Number(a.disc || 0) - Number(b.disc || 0);
      if (disc) return disc;
      const no = Number(a.track_no || 0) - Number(b.track_no || 0);
      if (no) return no;
      return (a.title || a.name || "").localeCompare(b.title || b.name || "", "zh-CN");
    });
    return items;
  }, [tracks, dir, q]);

  // 列表（目录 / 搜索词）变了就把选择收回当前结果里。
  useEffect(() => {
    const alive = new Set(listing.map((t) => t.id));
    setSel((prev) => {
      const next = new Set(Array.from(prev).filter((id) => alive.has(id)));
      return next.size === prev.size ? prev : next;
    });
  }, [listing]);

  const pages = Math.max(1, Math.ceil(listing.length / PAGE_SIZE));
  const shown = listing.slice(page * PAGE_SIZE, page * PAGE_SIZE + PAGE_SIZE);
  const albumCount = dir ? albums.filter((al) => norm(al.dir) === dir || norm(al.dir).startsWith(dir + "/")).length : albums.length;
  const selCount = sel.size;

  const toggle = (id: string) => {
    setSel((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const selectAll = (on: boolean) => setSel(on ? new Set(listing.map((t) => t.id)) : new Set());

  /** 批量动作：下载歌词按曲目所属专辑去重后走 /api/download，其余直接按 ids。 */
  const run = async (label: string, path: string, body: Record<string, unknown>) => {
    const ids = Array.from(sel);
    if (!ids.length) {
      useUi.getState().toastWarn("先勾选曲目，或用「全选」");
      return;
    }
    setBusy(label);
    try {
      if (path === "/api/download") {
        const albumIds: string[] = [];
        ids.forEach((id) => {
          const t = tracks[id];
          const al = t && t.album_id;
          if (al && !albumIds.includes(al)) albumIds.push(al);
        });
        if (!albumIds.length) {
          useUi.getState().toastErr("这些曲目没有所属专辑信息，无法按专辑下载歌词");
          return;
        }
        await post<Job>(path, { ...body, album_ids: albumIds });
        useUi.getState().toastOk(`${label}：已提交 ${albumIds.length} 张专辑`);
      } else {
        await post<Job>(path, { ...body, ids });
        useUi.getState().toastOk(`${label}：已提交 ${ids.length} 首`);
      }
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
          <h2 className="ellipsis" title={__t(dir ? `/${dir}` : "")}>
            {__t(dir ? `/${dir}` : "全部曲目")}
          </h2>
          <p className="muted">
            {__t(`${listing.length} 首曲目 · ${albumCount} 张专辑`)}
            {__t(selCount ? ` · 已选 ${selCount} 首` : "")}
          </p>
        </div>
        <div className="pane-actions">
          <button className="btn ghost" disabled={!listing.length} onClick={() => selectAll(true)}>
            {__t(`全选（${listing.length} 首）`)}
          </button>
          <button className="btn ghost" disabled={!selCount} onClick={() => selectAll(false)}>
            {__t("取消全选")}</button>
          <span className="sep" />
          <button className="btn ghost" disabled={!selCount || !!busy} onClick={() => setBatchTag(true)}>
            {__t(selCount ? `快速修改标签（${selCount} 首）` : "快速修改标签")}
          </button>
          <button className="btn" disabled={!selCount || !!busy} onClick={() => setLyricsOpen(true)} title={__t("先检索所选曲目的本地与平台歌词，弹窗里勾选后再写盘")}>
            {__t("下载歌词")}</button>
          <button className="btn ghost" disabled={!selCount || !!busy} onClick={() => void run("修复所选", "/api/fix/quick", {})}>
            {__t("修复所选")}</button>
          <button className="btn ghost" disabled={!selCount || !!busy} onClick={() => void run("刮削标签", "/api/auto", tagBody)}>
            {__t("刮削标签")}</button>
          <button className="btn ghost" disabled={!selCount || !!busy} onClick={() => void run("核对所选", "/api/verify", {})}>
            {__t("核对所选")}</button>
          {/* 批量人工标记：勾多首时一次提交，对应旧 UI 的 flag-batch 入口 */}
          <MoreMenu
            label={__t("批量标记")}
            items={[
              { label: "标为已处理", onSelect: () => void flagBatch(Array.from(sel), "perfect", true), hint: "歌词已人工核对，不再自动处理" },
              { label: "取消已处理标记", onSelect: () => void flagBatch(Array.from(sel), "perfect", false) },
              { label: "标为纯音乐", onSelect: () => void flagBatch(Array.from(sel), "instrumental", true) },
              { label: "取消纯音乐标记", onSelect: () => void flagBatch(Array.from(sel), "instrumental", false) },
              { label: "标为非双语", onSelect: () => void flagBatch(Array.from(sel), "notbilingual", true), hint: "中英同行但不是译文" },
              { label: "取消非双语标记", onSelect: () => void flagBatch(Array.from(sel), "notbilingual", false) },
            ]}
          />
          <button className="btn ghost" onClick={() => void loadTracks()}>
            {__t("刷新列表")}</button>
          {dir ? (
            <button
              className="btn ghost"
              onClick={() => {
                params.delete("dir");
                setParams(params);
              }}
            >
              {__t("回到全部")}</button>
          ) : null}
          {dir ? (
            <button className="btn ghost" onClick={() => navigate(`/albums?dir=${encodeURIComponent(absDir)}`)}>
              {__t("在专辑页查看")}</button>
          ) : null}
        </div>
      </header>

      <div className="toolbar">
        <input className="search" type="search" placeholder={__t("搜索曲目 / 专辑 / 歌手 / 文件名")} value={q} onChange={(e) => setQ(e.target.value)} />
        <span className="spacer" />
        <span className="muted">{__t(`第 ${page + 1} / ${pages} 页`)}</span>
      </div>

      {!albums.length ? <Empty title={__t("曲库还是空的")} hint={__t("先在「设置面板」填音乐库路径，再点「扫描音乐库」。")} /> : null}
      {albums.length && !listing.length ? <Empty title={__t("这个目录下没有匹配的曲目")} hint={__t(dir ? "换一个目录，或清空搜索词。" : "清空搜索词试试。")} /> : null}

      {shown.length ? (
        <table className="table tracks">
          <thead>
            <tr>
              <th />
              <th>{__t("曲目")}</th>
              <th>{__t("专辑 / 歌手")}</th>
              <th className="num">{__t("时长")}</th>
              <th>{__t("歌词")}</th>
              <th>{__t("问题")}</th>
            </tr>
          </thead>
          {shown.map((t) => {
              const issues = t.issues || [];
              const hasLrc = (t.lrc_lines || 0) > 0 || !!t.lrc_path || !!t.lrc_name;
              return (
                <tbody className="track-block" key={t.id}>
                  <tr className="track-info">
                    <td className="check">
                      <input type="checkbox" checked={sel.has(t.id)} onChange={() => toggle(t.id)} aria-label={__t(`选择 ${t.title || t.name || ""}`)} />
                    </td>
                    <td>
                      <span className="ellipsis" title={__t(t.path || t.title)}>
                        {__t(t.title || t.name || "-")}
                      </span>
                    </td>
                    <td className="muted" data-label={__t("专辑")}>
                      <span className="ellipsis" title={__t(`${t.album_name || ""} · ${t.artist || ""}`)}>
                        {__t(`${t.album_name || "-"} · ${t.artist || "-"}`)}
                      </span>
                    </td>
                    <td className="num muted" data-label={__t("时长")}>{__t(fmtDur(t.duration))}</td>
                    <td className="muted" data-label={__t("歌词")}>{__t(t.instrumental ? "纯音乐" : hasLrc ? "有" : "无")}</td>
                    <td data-label={__t("问题")}>
                      {issues.slice(0, 2).map((i) => (
                        <Badge key={i.code} kind={i.level === "high" ? "bad" : "warn"}>
                          {__t(trIssue(i))}
                        </Badge>
                      ))}
                      {issues.length > 2 ? <span className="muted">{__t(`+${issues.length - 2}`)}</span> : null}
                    </td>
                  </tr>
                  <tr className="track-actions">
                    <td colSpan={6}>
                      <ActionStrip
                        items={[
                          {
                            label: "智能匹配",
                            onSelect: () => setCandTrack(t),
                            hint: "多源检索并评估歌词，命中后写入",
                          },
                          {
                            label: playing === t.id ? "停止试听" : "试听核对",
                            onSelect: () => setPlaying(playing === t.id ? null : t.id),
                            hint: "边听边核对歌词时间轴",
                          },
                          { label: "编辑歌词", onSelect: () => setEditTrack(t), hint: "编辑这首歌的 .lrc 并保存" },
                          { label: "编辑标签", onSelect: () => setTagTrack(t), hint: "只改这一首的标题/演唱者/专辑/轨号" },
                          { label: "频谱", onSelect: () => setSpecTrack(t), hint: "查看频谱，判断真假无损；只读" },
                          ...trackMenuItems(t, {
                            after: () => void loadTracks(),
                            onPreviewLyric: () => setPreviewTrack(t),
                            onOpenAlbum: t.album_id
                              ? () => navigate(`/albums?open=${encodeURIComponent(t.album_id as string)}`)
                              : undefined,
                          }),
                        ]}
                      />
                    </td>
                  </tr>
                  {playing === t.id ? (
                    <tr className="audio-row">
                      <td colSpan={6}>
                        <TrackAudition trackId={t.id} />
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
          <button className="btn tiny" disabled={page === 0} onClick={() => setPage((p) => Math.max(0, p - 1))}>
            {__t("上一页")}</button>
          <span className="muted">{__t(`第 ${page + 1} / ${pages} 页`)}</span>
          <button className="btn tiny" disabled={page >= pages - 1} onClick={() => setPage((p) => Math.min(pages - 1, p + 1))}>
            {__t("下一页")}</button>
        </nav>
      ) : null}

      {editTrack ? <LyricEditor track={editTrack} onClose={() => setEditTrack(null)} onSaved={() => void loadTracks()} /> : null}
      {candTrack ? <CandidatePicker track={candTrack} onClose={() => setCandTrack(null)} onSaved={() => void loadTracks()} /> : null}
      {tagTrack ? (
        <TagEditor
          track={tagTrack}
          dir={tagTrack.album_dir || dir}
          onClose={() => setTagTrack(null)}
          onSaved={() => void loadTracks()}
        />
      ) : null}
      {specTrack ? (
        <SpectrumModal trackId={specTrack.id} title={__t(specTrack.title || specTrack.name || "")} onClose={() => setSpecTrack(null)} />
      ) : null}
      {previewTrack ? <LyricPreviewModal track={previewTrack} onClose={() => setPreviewTrack(null)} /> : null}
      {lyricsOpen ? (
        <LyricsListModal
          tracks={Array.from(sel).map((id) => tracks[id]).filter(Boolean) as Track[]}
          onClose={() => setLyricsOpen(false)}
          onDone={() => void loadTracks()}
        />
      ) : null}
      {batchTag ? (
        <BatchTagEditor
          ids={Array.from(sel)}
          onClose={() => setBatchTag(false)}
          onSaved={() => {
            setSel(new Set());
            void loadTracks();
          }}
        />
      ) : null}
    </section>
  );
}

/**
 * 批量改标签（旧版「快速修改标签」）：对勾选的曲目统一改专辑名 / 专辑艺人 / 演唱者。
 *
 * 接口按目录校验 ids（dir 与曲目必须同目录），所以这里先按 album_dir 分组，
 * 一组一次请求，跨目录勾选也能一次改完。
 */
function BatchTagEditor({ ids, onClose, onSaved }: { ids: string[]; onClose: () => void; onSaved: () => void }) {
  const tracks = useLibrary((s) => s.tracks);
  const [form, setForm] = useState({ album_name: "", album_artist: "", artist: "" });
  const [preview, setPreview] = useState("");
  const [busy, setBusy] = useState("");
  const [done, setDone] = useState("");

  const groups = useMemo(() => {
    const map = new Map<string, string[]>();
    ids.forEach((id) => {
      const t = tracks[id];
      // 接口按 dir 精确校验，这里必须用曲目记录里的原始目录（保留前导斜杠）。
      const d = (t?.album_dir || "").replace(/\\/g, "/").replace(/\/+$/, "");
      if (!d) return;
      const arr = map.get(d) || [];
      arr.push(id);
      map.set(d, arr);
    });
    return map;
  }, [ids, tracks]);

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
      const errs: string[] = [];
      for (const d of dirs) {
        const res = await post<Record<string, unknown>>("/api/tracks/tags/edit", { dir: d, ids: groups.get(d), ...body, dry_run: dry });
        changed += Number(res.changed) || 0;
        failed += Number(res.failed) || 0;
        const items = (res.error_items as Array<Record<string, unknown>>) || [];
        items.forEach((x) => {
          const msg = String(x.error || x.reason || "");
          if (msg && errs.length < 3) errs.push(msg);
        });
      }
      const tail = errs.length ? `（${errs.join("；")}）` : "";
      if (dry) {
        if (failed > 0) setPreview(`将改 ${changed} 首，${failed} 首预计失败${tail}`);
        else if (changed > 0) setPreview(`将改 ${changed} 首的标签（${dirs.length} 个目录）`);
        else setPreview("字段没有变化：所选曲目已经是这些值");
        return;
      }
      if (failed > 0) {
        setPreview(`已写入 ${changed} 首，${failed} 首失败${tail}`);
        useUi.getState().toastErr(`批量改标签：${changed} 首成功，${failed} 首失败`);
        onSaved();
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

  const field = (key: keyof typeof form, label: string, hint?: string) => (
    <label className="field">
      <span className="field-label">{__t(label)}</span>
      <input className="input" value={form[key]} onChange={(e) => setForm({ ...form, [key]: e.target.value })} />
      {hint ? <span className="field-hint">{__t(hint)}</span> : null}
    </label>
  );

  return (
    <Modal
      title={__t("快速修改标签")}
      subtitle={__t(`已勾选 ${ids.length} 首 · 涉及 ${groups.size} 个目录`)}
      onClose={onClose}
      footer={
        <>
          <button className="btn ghost" disabled={busy === "dry"} onClick={() => void save(true)}>
            {__t("预检")}</button>
          <button className="btn primary" disabled={busy === "save"} onClick={() => void save(false)}>
            {__t("写入标签")}</button>
        </>
      }
    >
      {preview ? <p className="muted">{__t(preview)}</p> : null}
      {done ? <p className="muted">{__t(done)}</p> : null}
      {__t(field("album_name", "专辑名", "留空表示不改这个字段；会同时写文件标签与库记录"))}
      {__t(field("album_artist", "专辑艺人"))}
      {__t(field("artist", "曲目演唱者"))}
      <p className="muted">{__t("只改标签，不改文件名；关闭「允许写回标签」时只改库记录。")}</p>
    </Modal>
  );
}
