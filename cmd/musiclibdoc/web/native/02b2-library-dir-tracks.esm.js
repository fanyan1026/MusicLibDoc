/* 原生 ES module 构建产物（源：web-src/02b2-library-dir-tracks.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02b-library-tracks.esm.js";
import "./02b3-library-tracks-load.esm.js";
import "./03-dir-tree.esm.js";
import "./03b-dir-tree-norm.esm.js";
import "./03c-dir-tree-bind.esm.js";
import "./04a-selection.esm.js";
import "./05a1-album-pager.esm.js";

/*
 * @export library: renderDirTracks
 * @import core: STAT_PAGE_SIZE, esc
 * @import detail: pageMeta, pagerHtml, setPager
 * @import dom: $, $$
 * @import i18n: tr
 * @import library: handleTrackTool, statRowHtml, tracksPending
 * @import main: updateSelInfo
 * @import tree: albumOfTrack, coreNormPath, tracksInDir
 * @import cmd: on, run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $, $$, esc, STAT_PAGE_SIZE } from "./01-core.esm.js";
import { handleTrackTool, statRowHtml } from "./02b-library-tracks.esm.js";
import { albumOfTrack } from "./03-dir-tree.esm.js";
import { coreNormPath } from "./03b-dir-tree-norm.esm.js";
import { tracksInDir } from "./03c-dir-tree-bind.esm.js";
import { updateSelInfo } from "./04a-selection.esm.js";
import { pageMeta, pagerHtml, setPager } from "./05a1-album-pager.esm.js";

const S = MLD.state;
// tracksPending 由 02b3 定义、加载晚于本段：运行时取。
const tracksPending = (el, rerender) => MLD.library.tracksPending(el, rerender);

/* 目录视图的主视图：列出该目录（含子目录）下的曲目，共享 statRowHtml 的逐首操作 */
export function renderDirTracks() {
  const dir = S.dirFilter;
  // 目录模式未选目录：显示引导，保持曲目列表视图，绝不回落到专辑网格。
  if (!dir) {
    $("#mainView").innerHTML = `<div class="empty" style="padding:48px 20px">
      <div style="font-size:16px;margin-bottom:8px">${tr("目录浏览模式")}</div>
      <div style="font-size:12.5px;line-height:1.8">${tr("从左侧目录树点一个文件夹，这里就会列出该文件夹（含子目录）的所有曲目。")}<br>${tr("此模式按文件真实路径取歌，不受专辑匹配分组影响。")}</div>
    </div>`;
    setPager("");
    return;
  }
  // 目录树的曲目来自 /api/tracks，同样按需加载：占位期间不显示“这个目录下没有曲目”。
  if (tracksPending($("#mainView"), () => MLD.cmd.run("main.render"))) { setPager(""); return; }
  const kwDir = S.dirSearch.trim().toLowerCase();
  const allDirRows = tracksInDir(dir);
  // 右侧搜索框：按歌名 / 演唱者过滤当前目录（含子目录）的曲目，不影响左侧树和勾选。
  const rows = !kwDir ? allDirRows : allDirRows.filter(t =>
    (t.name || "").toLowerCase().includes(kwDir)
    || (t.title || "").toLowerCase().includes(kwDir)
    || (t.artist || "").toLowerCase().includes(kwDir)
    || (t.artist_main || "").toLowerCase().includes(kwDir));
  const pg = pageMeta(rows.length, S.statPage, STAT_PAGE_SIZE);
  S.statPage = pg.page;
  const shown = rows.slice(pg.start, pg.end);
  const folderName = coreNormPath(dir).split("/").filter(Boolean).pop() || dir;
  const countLabel = kwDir
    ? tr("{show} / {total} 首", { show: rows.length, total: allDirRows.length })
    : tr("{n} 首", { n: allDirRows.length });
  $("#mainView").innerHTML = `
    <div class="track-results">
      <div class="tr-head">
        <div class="tr-title">
          <h2>${esc(folderName)} <span class="tr-count">${countLabel}</span></h2>
          <p class="hint muted">${tr("按文件夹真实路径取曲目（含子目录），不受专辑匹配分组影响。勾选曲目后可用右上角「快速修改标签」只改所选曲目。")}</p>
        </div>
        <div class="row-actions"><button class="btn small ghost" data-dir-back>${tr("返回目录树")}</button></div>
      </div>
      ${rows.length ? `<div class="stat-list" id="statList">${shown.map(t => statRowHtml(t, albumOfTrack(t), { link: false })).join("")}</div>` : `<div class="empty">${kwDir ? tr("没有匹配的歌名 / 演唱者") : tr("这个目录下没有曲目")}</div>`}
    </div>`;
  setPager(rows.length ? pagerHtml(pg.page, pg.pages, rows.length, tr("首"), "spage") : "");
  $$("#mainView [data-tk]").forEach(box => box.addEventListener("change", () => {
    const tid = box.getAttribute("data-tk");
    if (box.checked) S.selTracks.add(tid); else S.selTracks.delete(tid);
    updateSelInfo();
    MLD.cmd.run("main.renderToolActions");
  }));
  const view = $("#mainView");
  view.onclick = e => {
    if (e.target.closest("[data-dir-back]")) {
      // 返回目录树引导页，仍留在目录模式（不跨到专辑模式）。
      S.dirFilter = "";
      MLD.cmd.run("main.render");
      return;
    }
    const tool = e.target.closest("[data-ttool]");
    if (tool) {
      const id = tool.closest("[data-tools-for]").getAttribute("data-tools-for");
      handleTrackTool(tool.getAttribute("data-ttool"), id, tool);
      return;
    }
  };
}

// 分页器翻页后要重绘目录曲目；登记成命令，分页器就只依赖 MLD.cmd。
MLD.cmd.on("library.renderDirTracks", renderDirTracks);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.library = MLD.library || {};
Object.assign(MLD.library, { renderDirTracks });
