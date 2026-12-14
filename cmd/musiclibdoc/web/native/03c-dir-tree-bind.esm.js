/* 原生 ES module 构建产物（源：web-src/03c-dir-tree-bind.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./03b-dir-tree-norm.esm.js";
import "./04b2-category-menu.esm.js";

/*
 * @export tree: bindDirTree, bindTree, tracksInDir
 * @import core: toast

 * @import dom: $, $$
 * @import i18n: tr
 * @import main: renderMenu

 * @import tree: dirKey
 * @import cmd: run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $, $$, toast } from "./01-core.esm.js";
import { dirKey } from "./03b-dir-tree-norm.esm.js";
import { renderMenu } from "./04b2-category-menu.esm.js";

const S = MLD.state;

export function bindDirTree() {
  const tree = $("#tree");
  $$(".dir-caret", tree).forEach(c => {
    c.addEventListener("click", e => {
      e.stopPropagation();
      const p = c.getAttribute("data-dir-toggle");
      // 语义反转：dirCollapsed 存「折叠」的节点，点一下切换折叠状态。
      if (S.dirCollapsed.has(p)) S.dirCollapsed.delete(p); else S.dirCollapsed.add(p);
      MLD.cmd.run("tree.renderDirTree");
    });
  });
  $$(".dir-node", tree).forEach(row => {
    row.addEventListener("click", e => {
      if (e.target.closest(".dir-caret")) return;
      const p = row.getAttribute("data-dir");
      S.dirFilter = p;
      S.dirCollapsed.delete(p);   // 点开目录时确保它是展开的
      S.view = "dirtracks";
      // 切目录会清空勾选（不同目录的曲目混在一起批量写标签会写错文件夹），
      // 但必须明确告诉用户，否则从别的目录切回来发现勾选全没了，像是界面丢状态。
      if (S.selTracks.size) toast(tr("已清空 {n} 首之前的勾选", { n: S.selTracks.size }), "ok");
      S.selTracks.clear();
      MLD.cmd.run("main.render");
      MLD.cmd.run("tree.renderTree");
      window.scrollTo({ top: 0, behavior: "smooth" });
    });
  });
}

// 目录视图：选中目录（含子目录）下的所有曲目，按真实路径取，不走 album_id 分组
export function tracksInDir(dir) {
  // 与 buildDirTree 用同一个 dirKey：以前这里另外 toLowerCase()，
  // NAS 上同时存在 Music/ABBA 与 Music/abba 时，点哪个都会把两个目录的曲目
  // 一起列出来，接着「全选 → 快速修改标签/统一封面」就会写进另一个文件夹。
  const normDir = dirKey(dir);
  return Object.values(S.tracks || {}).filter(t => {
    // 与 buildDirTree 同一套兜底：album_dir 为空的老曲目用 path 父目录，
    // 否则左栏树里可见（还带计数）、点进右侧却 0 首，勾选也无法命中。
    let raw = t.album_dir || "";
    if (!raw && t.path) raw = t.path.replace(/[\\/][^\\/]*$/, "");
    const ad = dirKey(raw);
    return ad === normDir || ad.startsWith(normDir + "/");
  });
}

export function bindTree() {
  const tree = $("#tree");
  $$(".artist-head", tree).forEach(head => {
    head.addEventListener("click", e => {
      if (e.target.matches("input")) return;
      const id = head.parentElement.getAttribute("data-artist");
      if (e.target.classList.contains("caret")) {
        if (S.openArtists.has(id)) S.openArtists.delete(id); else S.openArtists.add(id);
        MLD.cmd.run("tree.renderTree");
        return;
      }
      // 左树负责定位：点艺术家名 = 主视图列出该艺术家全部专辑；再点一次取消范围。
      S.artistFilter = S.artistFilter === id ? "" : id;
      if (S.artistFilter) S.lastScopeArtist = id;
      if (!S.artistFilter) S.lastScopeArtist = "";
      S.openArtists.add(id);
      S.view = "albums";
      S.currentAlbum = null;
      S.filter = "all";
      S.statKind = null;
      S.search = "";
      const gs = $("#gridSearch");
      if (gs) gs.value = "";
      S.selAlbums.clear();
      S.gridPage = 1;
      renderMenu();
      MLD.cmd.run("main.render");
      MLD.cmd.run("tree.renderTree");
    });
  });
  $$(".a-check", tree).forEach(cb => {
    cb.addEventListener("change", e => {
      e.stopPropagation();
      const artist = S.lib.artists.find(a => a.id === cb.getAttribute("data-artist"));
      if (!artist) return;
      (artist.albums || []).forEach(al => {
        if (cb.checked) S.selAlbums.add(al.id); else S.selAlbums.delete(al.id);
      });
      MLD.cmd.run("tree.renderTree"); MLD.cmd.run("main.render");
    });
  });
  $$(".al-check", tree).forEach(cb => {
    cb.addEventListener("change", e => {
      e.stopPropagation();
      const id = cb.getAttribute("data-album");
      if (cb.checked) S.selAlbums.add(id); else S.selAlbums.delete(id);
      MLD.cmd.run("tree.renderTree"); MLD.cmd.run("main.render");
    });
  });
  $$(".album-row", tree).forEach(row => {
    row.addEventListener("click", e => {
      if (e.target.matches("input")) return;
      MLD.cmd.run("detail.openAlbum", row.getAttribute("data-album"));
    });
  });
}

/* 目录树事件绑定与目录内曲目取数。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.tree = MLD.tree || {};
Object.assign(MLD.tree, { bindDirTree, bindTree, tracksInDir });
