/* 原生 ES module 构建产物（源：web-src/04d1-tool-actions.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02a-library-stats.esm.js";
import "./03c-dir-tree-bind.esm.js";
import "./04d1a-tool-views.esm.js";
import "./05a-album-grid.esm.js";

/*
 * @export main: renderToolActions, selectCurrentList
 * @import detail: viewAlbums
 * @import dom: $
 * @import i18n: tr
 * @import library: statRows
 * @import main: toolActionsAlbumsHtml, toolActionsDirHtml, toolActionsTracksHtml

 * @import tree: tracksInDir
 * @import cmd: on, run
 * @import cmd: on, run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $ } from "./01-core.esm.js";
import { statRows } from "./02a-library-stats.esm.js";
import { tracksInDir } from "./03c-dir-tree-bind.esm.js";
import { toolActionsAlbumsHtml, toolActionsDirHtml, toolActionsTracksHtml } from "./04d1a-tool-views.esm.js";
import { viewAlbums } from "./05a-album-grid.esm.js";

const S = MLD.state;
/* 工具动作栏分发与当前列表全选；三类视图的按钮文案在 04d1a-tool-views（加载晚于本段）。 */
export function renderToolActions() {
  const box = $("#toolActions");
  if (!box) return;
  if (S.viewer) {
    box.innerHTML = `<span class="menu-empty">${tr("只读访客：可以浏览、搜索、试听和查看歌词；整理/修复/写入操作仅管理员可用")}</span>`;
    return;
  }
  const body = box.closest(".menu-body");
  if (body) body.classList.remove("hidden");
  box.classList.remove("hidden");
  const nT = S.selTracks.size, nA = S.selAlbums.size;
  if (S.sideTab === "dir") {
    box.innerHTML = toolActionsDirHtml(nT);
    return;
  }
  if (S.view === "tracks" && S.statKind) {
    box.innerHTML = toolActionsTracksHtml(S.statKind, nT);
    return;
  }
  if (S.view === "detail") {
    box.innerHTML = "";
    box.classList.add("hidden");
    if (body) body.classList.add("hidden");
    return;
  }
  const rowCount = viewAlbums().length;
  box.innerHTML = toolActionsAlbumsHtml(S.filter || "all", nA, rowCount);
}

/* 全选/取消全选只作用于当前列表，不再动全库 */
export function selectCurrentList(on) {
  if (S.sideTab === "dir") {
    if (!S.dirFilter) return;
    const ids = tracksInDir(S.dirFilter).map(t => t.id);
    ids.forEach(id => on ? S.selTracks.add(id) : S.selTracks.delete(id));
  } else if (S.view === "tracks" && S.statKind) {
    const ids = statRows(S.statKind).map(r => r.t.id);
    ids.forEach(id => on ? S.selTracks.add(id) : S.selTracks.delete(id));
  } else {
    const ids = viewAlbums().map(al => al.id);
    ids.forEach(id => on ? S.selAlbums.add(id) : S.selAlbums.delete(id));
  }
  MLD.cmd.run("tree.renderTree");
  MLD.cmd.run("main.render");
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.main。 */

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("main.renderToolActions", renderToolActions);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { renderToolActions, selectCurrentList });
