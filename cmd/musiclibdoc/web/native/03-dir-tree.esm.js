/* 原生 ES module 构建产物（源：web-src/03-dir-tree.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02b3-library-tracks-load.esm.js";
import "./03c-dir-tree-bind.esm.js";
import "./04a-selection.esm.js";

/*
 * @export tree: albumOfTrack, renderAlbumTree, renderTree, selectedTracksInDir
 * @import core: esc
 * @import dom: $, $$
 * @import i18n: tr
 * @import library: tracksPending
 * @import main: updateSelInfo
 * @import tree: bindTree, tracksInDir
 * @import cmd: on, run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $, $$, esc } from "./01-core.esm.js";
import { tracksPending } from "./02b3-library-tracks-load.esm.js";
import { bindTree, tracksInDir } from "./03c-dir-tree-bind.esm.js";
import { updateSelInfo } from "./04a-selection.esm.js";

const S = MLD.state;

export function albumOfTrack(t) {
  if (!t) return null;
  return (S.lib.albums || []).find(a => a.id === t.album_id) || null;
}

/* 目录视图专属：只改右侧勾选的曲目（必须在当前目录内），写 album / album_artist 标签。
   预填文件夹名作专辑名、所选第一首的专辑艺人作艺人，用户确认后走后端按 id 精确写。
   2.3.14 起：支持可选统一修改专辑封面（选一张图片，写入所有勾选曲目的内嵌封面）。 */

export function selectedTracksInDir(dir) {
  const inDir = new Set(tracksInDir(dir).map(t => t.id));
  return Array.from(S.selTracks).map(id => S.tracks[id]).filter(t => t && inDir.has(t.id));
}

/* ---------------- 音乐库树（左栏两个视图：歌手/专辑、目录） ---------------- */
export function renderTree() {
  if (S.sideTab === "dir") return MLD.cmd.run("tree.renderDirTree");
  return renderAlbumTree();
}

export function renderAlbumTree() {
  const kw = S.treeSearch.trim().toLowerCase();
  const tree = $("#tree");
  const artists = S.lib.artists || [];
  if (!artists.length) {
    tree.innerHTML = `<div class="empty">${tr("还没有曲目数据，点右上角「扫描音乐库」")}</div>`;
    updateSelInfo();
    return;
  }
  // 专辑列表不再带曲目明细，按歌名搜索改用 /api/tracks 的全量曲目：
  // 先算出命中的专辑 id，树里再按 id 匹配，否则「搜歌名」会一条都搜不到。
  const trackHit = new Set();
  if (kw && !S.tracksReady) {
    // 按歌名搜索依赖曲目全量：还没拉到就先显示“正在加载”，
    // 不要先用空表算一遍“没有匹配的歌手/专辑”再跳变。
    if (tracksPending(tree, () => { if (S.treeSearch.trim()) renderTree(); })) {
      updateSelInfo();
      return;
    }
  }
  if (kw) {
    Object.values(S.tracks || {}).forEach(t => {
      const n = ((t.name || "") + " " + (t.title || "")).toLowerCase();
      if (n.includes(kw)) trackHit.add(t.album_id);
    });
  }
  let html = "";
  let shown = 0;
  artists.forEach(a => {
    const all = (a.albums || []).filter(al =>
      !kw || a.name.toLowerCase().includes(kw) ||
      al.name.toLowerCase().includes(kw) ||
      trackHit.has(al.id)
    );
    if (!all.length) return;
    const albums = all.filter(al => !al.single);
    const singles = all.filter(al => al.single);
    shown++;
    const open = S.openArtists.has(a.id) || kw;
    const allIds = all.map(al => al.id);
    const selCount = allIds.filter(id => S.selAlbums.has(id)).length;
    const missCount = all.reduce((n, al) => n + (al.stats.missing || 0), 0);
    const albumRows = albums.map(al => `
          <div class="album-row" data-album="${al.id}">
            <input type="checkbox" class="al-check" data-album="${al.id}" ${S.selAlbums.has(al.id) ? "checked" : ""}>
            <span class="nm" title="${esc(al.name)}">${esc(al.name)}</span>
            <span class="cnt">${al.stats.tracks}</span>
          </div>`).join("");
    const singleRows = singles.map(al => `
          <div class="album-row single" data-album="${al.id}">
            <input type="checkbox" class="al-check" data-album="${al.id}" ${S.selAlbums.has(al.id) ? "checked" : ""}>
            <span class="nm" title="${esc(al.name)}">${esc(al.name)}</span>
          </div>`).join("");
    html += `<div class="artist" data-artist="${a.id}">
      <div class="artist-head${S.artistFilter === a.id ? " active" : ""}">
        <span class="caret ${open ? "open" : ""}">▶</span>
        <input type="checkbox" class="a-check" data-artist="${a.id}"
          ${selCount === allIds.length ? "checked" : ""} ${selCount && selCount < allIds.length ? "data-indet=1" : ""}>
        <span class="artist-name" title="${esc(a.name)}">${esc(a.name)}</span>
        ${missCount ? `<span class="badge miss">${tr("缺{n}", { n: missCount })}</span>` : ""}
        <span class="badge">${all.length}</span>
      </div>
      <div class="albums ${open ? "open" : ""}">
        ${albumRows}
        ${singles.length ? `<div class="single-group">
          <div class="single-head"><span>${tr("单曲")}</span><span class="badge">${singles.length}</span></div>
          ${singleRows}
        </div>` : ""}
      </div>
    </div>`;
  });
  tree.innerHTML = shown ? html : `<div class="empty">${tr("没有匹配的歌手 / 专辑")}</div>`;
  $$(".a-check", tree).forEach(cb => { if (cb.getAttribute("data-indet")) cb.indeterminate = true; });
  updateSelInfo();
  bindTree();
}

/* ---------------- 目录视图：按真实路径逐级展开 ---------------- */
// 从曲目 album_dir 拼出目录树，绕开 album_id 归并（同一 album_id 的不同文件夹会分开）。
// 每个节点携带 dir 路径、直接曲目数、子树曲目数。
/* 目录树缓存：建树要遍历全部曲目，折叠/展开一次也整树重算的话，万级库会明显卡。
   只有曲目版本（每次重拉 /api/tracks +1）或音乐根配置变化才重建。 */

/* 目录树基础：专辑归属、目录勾选、两套树的总入口。 */

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("tree.renderTree", renderTree);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.tree = MLD.tree || {};
Object.assign(MLD.tree, { albumOfTrack, renderAlbumTree, renderTree, selectedTracksInDir });
