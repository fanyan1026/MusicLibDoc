/* 原生 ES module 构建产物（源：web-src/04b-main-render.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02b1-library-track-stats.esm.js";
import "./02b2-library-dir-tracks.esm.js";
import "./04a-selection.esm.js";
import "./04b2-category-menu.esm.js";
import "./05a-album-grid.esm.js";

/*
 * @export main: menuBtn, renderMain
 * @import core: esc
 * @import detail: renderGrid

 * @import dom: $
 * @import i18n: tr
 * @import library: renderDirTracks, renderTrackResults
 * @import main: renderMenu, updateSelInfo
 * @import cmd: on, run
 * @import cmd: on, run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $, esc } from "./01-core.esm.js";
import { renderTrackResults } from "./02b1-library-track-stats.esm.js";
import { renderDirTracks } from "./02b2-library-dir-tracks.esm.js";
import { updateSelInfo } from "./04a-selection.esm.js";
import { renderMenu } from "./04b2-category-menu.esm.js";
import { renderGrid } from "./05a-album-grid.esm.js";

const S = MLD.state;

/* 主视图：根据当前模式选择目录网格 / 类目结果 / 专辑详情。
   类目菜单在 04b2 里，加载晚于本段，统一走 renderMenu 运行时取。 */
export function renderMain() {
  // 待整理工作台是独立页面：后台刷新（扫描/整理任务回调）不能把它顶回乐库视图。
  if (S.toolPage) return;
  renderMenu();
  updateSelInfo();
  // 目录模式也显示右侧搜索框：搜的是右侧曲目列表（歌曲/演唱者），与专辑模式共用同一个输入框。
  const showSearch = S.sideTab === "dir" || (!(S.view === "tracks" && S.statKind) && !(S.view === "detail" && S.currentAlbum));
  $("#mainSearch").classList.toggle("hidden", !showSearch);
  const gs = $("#gridSearch");
  if (showSearch && gs) {
    if (S.sideTab === "dir") {
      gs.placeholder = tr("搜索歌曲 / 演唱者");
      if (gs.value !== S.dirSearch) gs.value = S.dirSearch;
    } else {
      gs.placeholder = tr("在当前视图搜索专辑 / 歌手");
      if (gs.value !== S.search) gs.value = S.search;
    }
  }

  // 兜底：任何渲染路径都不能把进行中的任务条给藏掉。
  // 页面切换 / modal 开关 / 刷新后都确保 jobbar 状态与 S.jobId 对齐。
  if (S.jobId) {
    $("#jobbar").classList.remove("hidden");
    $("#jobbarSlot").classList.remove("hidden");
  }

  // 目录模式是独立模式：右侧永远是曲目列表（未选目录时 renderDirTracks 内部显示引导），
  // 绝不再掉到专辑网格。专辑模式才走下面的 tracks / detail / grid。
  if (S.sideTab === "dir") return renderDirTracks();
  if (S.view === "tracks" && S.statKind) return renderTrackResults();
  if (S.view === "detail" && S.currentAlbum) return MLD.cmd.run("detail.renderDetail");
  $("#mainView").onclick = null;
  return renderGrid();
}

export function menuBtn(act, label, opts) {
  const o = opts || {};
  return `<button class="btn small ${o.primary ? "primary-ghost" : "ghost"}${o.extra ? " extra" : ""}" data-mact="${act}"${o.disabled ? " disabled" : ""}${o.title ? ` title="${esc(o.title)}"` : ""}>${label}</button>`;
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.main。 */
// 被多个动作段当「刷新入口」调用，登记成命令，调用方只依赖 MLD.cmd。
MLD.cmd.on("main.render", renderMain);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { menuBtn, renderMain });
