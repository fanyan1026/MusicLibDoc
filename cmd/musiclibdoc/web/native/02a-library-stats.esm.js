/* 原生 ES module 构建产物（源：web-src/02a-library-stats.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";

/*
 * @export library: hasInfoIssue, openStatTracks, renderStats, statRows
 * @import dom: $
 * @import i18n: tr

 * @import cmd: run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { $ } from "./01-core.esm.js";
const { tr } = MLD.i18n;const S = MLD.state;

export function renderStats() {
  const st = S.stats || {};
  const items = [
    ["all", tr("曲目"), st.tracks || 0],
    ["missing", tr("缺少歌词"), st.missing || 0],
    ["bad", tr("严重问题"), st.bad || 0],
    ["warn", tr("警告提醒"), (st.warn || 0) + (st.info || 0)],
    ["ok", tr("正常"), st.ok || 0],
  ];
  $("#stats").innerHTML = items.map(([k, label, v]) =>
    `<button type="button" class="stat clickable" data-stat="${k}">${label}<b>${v}</b></button>`).join("") +
    (st.updated ? `<div class="stat">${tr("上次扫描")}<b>${new Date(st.updated * 1000).toLocaleString()}</b></div>` : "");
}

/* 顶栏统计数字直达：列出该状态的全部曲目，可点进专辑。
   数据取 /api/tracks 的原始曲目（带 lrc_path / instrumental），口径与后端 computeStats 一致；
   之前用专辑视图里的精简字段，和顶部数字会对不上（缺歌词把纯音乐算进去、严重/警告为空）。
   2.0.13：类目统一在主页内显示列表，不再一部分弹窗、一部分直接切专辑列表。 */

export function hasInfoIssue(t) {
  return (t.issues || []).some(i => i.level === "info");
}

/* 曲目 id → 专辑 的映射：要遍历所有专辑的 track_ids，翻页时会重复构建。
   按「库版本 + 艺术家范围」缓存这份映射，翻页只重跑过滤，不再每次重建。
   （info 只是后端的低级别提醒，顶栏早已并入“警告提醒”，这里不再单列一类。） */
let _statAlbumCache = null;

function statAlbumIndex() {
  const key = (S.libVersion || 0) + "|" + (S.artistFilter || "");
  if (_statAlbumCache && _statAlbumCache.key === key) return _statAlbumCache;
  const albums = S.artistFilter
    ? (S.lib.albums || []).filter(al => al.artist_id === S.artistFilter)
    : (S.lib.albums || []);
  const albumIDs = new Set(albums.map(al => al.id));
  const albumOf = {};
  albums.forEach(al => (al.track_ids || []).forEach(tid => { albumOf[tid] = al; }));
  _statAlbumCache = { key, albumIDs, albumOf };
  return _statAlbumCache;
}

export function statRows(kind) {
  const idx = statAlbumIndex();
  const all = Object.values(S.tracks || {});
  return all.filter(t => {
    if (S.artistFilter && !idx.albumIDs.has(t.album_id)) return false;
    const inst = !!t.instrumental || !!(t.manual && t.manual.instrumental);
    if (kind === "missing") return !t.lrc_path && !inst;
    if (kind === "warn") {
      const st = t.status || "";
      return st === "warn" || (st === "ok" && hasInfoIssue(t));
    }
    if (kind === "ok") return (t.status || "") === "ok" && !hasInfoIssue(t);
    return (t.status || "") === kind;
  }).map(t => ({ t, al: idx.albumOf[t.id] || null }));
}

export async function openStatTracks(kind) {
  // info 是后端的低级别提醒，顶栏早已并入“警告提醒”；旧入口若还传 info 统一归到 warn，
  // 否则 S.filter 会落到 renderMain 里没有对应分支的取值。
  if (kind === "info") kind = "warn";
  // 扫描/修复刚结束时可能正有一轮数据在拉取，等它完成再取快照，避免点开是 0 首
  if (MLD.shared.refreshPromise) { try { await MLD.shared.refreshPromise; } catch (e) {} }
  if (kind === "all") {
    S.filter = "all"; S.view = "albums"; S.currentAlbum = null; S.statKind = null;
    S.selTracks.clear();
    MLD.cmd.run("main.render");
    return;
  }
  if (S.statKind !== kind) S.selTracks.clear();
  S.statKind = kind;
  S.filter = kind;
  S.view = "tracks";       // 统一入口：所有状态类目都在主页里显示曲目列表
  S.currentAlbum = null;
  S.statPage = 1;          // 警告/提醒合并后可能很多，分页渲染，避免一次卡死
  MLD.cmd.run("main.render");
  window.scrollTo({ top: 0, behavior: "smooth" });
}

/* 顶栏统计、类目口径与统计页入口。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.library = MLD.library || {};
Object.assign(MLD.library, { hasInfoIssue, openStatTracks, renderStats, statRows });
