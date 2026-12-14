/* 原生 ES module 构建产物（源：web-src/02b1-library-track-stats.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02a-library-stats.esm.js";
import "./02b-library-tracks.esm.js";
import "./02b3-library-tracks-load.esm.js";
import "./04a-selection.esm.js";
import "./05a1-album-pager.esm.js";

/*
 * @export library: renderTrackResults
 * @import core: STAT_PAGE_SIZE, esc
 * @import detail: pageMeta, pagerHtml, setPager
 * @import dom: $, $$
 * @import i18n: tr
 * @import library: handleTrackTool, statRowHtml, statRows, tracksPending
 * @import main: updateSelInfo
 * @import cmd: on, run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $, $$, esc, STAT_PAGE_SIZE } from "./01-core.esm.js";
import { statRows } from "./02a-library-stats.esm.js";
import { handleTrackTool, statRowHtml } from "./02b-library-tracks.esm.js";
import { updateSelInfo } from "./04a-selection.esm.js";
import { pageMeta, pagerHtml, setPager } from "./05a1-album-pager.esm.js";

const S = MLD.state;
// tracksPending 由 02b3 定义、加载晚于本段：运行时取，避免加载时拿到 undefined。
const tracksPending = (el, rerender) => MLD.library.tracksPending(el, rerender);

const STAT_LABEL = { all: tr("全部曲目"), missing: tr("缺少歌词"), bad: tr("严重问题"), warn: tr("警告提醒"), ok: tr("正常") };

export function renderTrackResults() {
  // 曲目全量按需加载：还没拉过就先画占位并触发一次请求，拉完重绘；
  // 失败时给“重试”，不要把空表当成真的“0 首”。
  if (tracksPending($("#mainView"), () => MLD.cmd.run("main.render"))) { setPager(""); return; }
  const kind = S.statKind || "warn";
  const label = STAT_LABEL[kind] || kind;
  const rows = statRows(kind);
  const pg = pageMeta(rows.length, S.statPage, STAT_PAGE_SIZE);
  S.statPage = pg.page;
  const shown = rows.slice(pg.start, pg.end);
  const hint = kind === "missing"
    ? tr("口径：没有 .lrc 且未标记纯音乐的曲目（纯音乐写占位歌词后不再算缺歌词）。勾选或全选后，用上方「下载歌词」按专辑进入匹配/预览。")
    : kind === "bad"
      ? tr("严重问题：编码乱码、无时间轴。勾选或全选后，用上方「修复所选（仅严重）」只处理这两类问题。")
      : kind === "warn"
        ? tr("警告提醒：双语未整理、歌词没有抬头，以及不影响播放的低级别问题。上方只修警告类；「跳过并锁定」只改状态，不改歌词。")
        : kind === "ok"
          ? tr("正常：当前没有检测到问题。每行主按钮是「试听核对」，其他操作收在「更多」里。")
          : tr("勾选曲目后可批量修复、核对或标记；点曲目名跳到专辑，每行主按钮是当前最该做的下一步。");
  const artist = S.artistFilter ? (S.lib.artists || []).find(a => a.id === S.artistFilter) : null;
  const scope = artist ? `<div class="artist-scope">
      <div><span class="hint">${tr("当前范围")}</span> <strong>${esc(artist.name)}</strong> <span class="hint">· ${tr("{n} 首{label}", { n: rows.length, label: esc(label) })}</span></div>
      <button class="btn small ghost" data-clear-artist>${tr("清除范围")}</button>
    </div>` : "";
  $("#mainView").innerHTML = `${scope}
    <div class="track-results">
      <div class="tr-head">
        <div class="tr-title">
          <h2>${esc(label)} <span class="tr-count">${tr("{n} 首", { n: rows.length })}</span></h2>
          <p class="hint muted">${hint}</p>
        </div>
        <div class="row-actions">
          <button class="btn small ghost" data-back>${tr("返回专辑")}</button>
        </div>
      </div>
      ${rows.length ? `<div class="stat-list" id="statList">${shown.map(r => statRowHtml(r.t, r.al)).join("")}</div>` : `<div class="empty">${tr("当前库里没有「{label}」的曲目", { label: esc(label) })}</div>`}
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
    const open = e.target.closest("[data-open]");
    if (open) {
      const id = open.getAttribute("data-open");
      if (id) MLD.cmd.run("detail.openAlbum", id);
      return;
    }
    if (e.target.closest("[data-clear-artist]")) {
      S.artistFilter = "";
      S.lastScopeArtist = "";
      S.statKind = null;
      S.filter = "all";
      S.view = "albums";
      S.currentAlbum = null;
      MLD.cmd.run("tree.renderTree");
      MLD.cmd.run("main.render");
      return;
    }
    if (e.target.closest("[data-back]")) {
      S.statKind = null; S.filter = "all"; S.view = "albums"; S.currentAlbum = null;
      MLD.cmd.run("main.render");
      return;
    }
    const tool = e.target.closest("[data-ttool]");
    if (tool) {
      const id = tool.closest("[data-tools-for]").getAttribute("data-tools-for");
      handleTrackTool(tool.getAttribute("data-ttool"), id, tool);
      return;
    }
    const only = e.target.closest("[data-only]");
    if (only) {
      // 这两批曲目所在的专辑，切到专辑列表，只保留命中类目的的专辑
      S.statKind = null;
      S.filter = only.getAttribute("data-only");
      S.view = "albums"; S.currentAlbum = null; S.gridPage = 1;
      MLD.cmd.run("main.render");
      window.scrollTo({ top: 0, behavior: "smooth" });
      return;
    }
  };
}

// 分页器翻页后要重绘这层列表；登记成命令，分页器就只依赖 MLD.cmd。
MLD.cmd.on("library.renderTrackResults", renderTrackResults);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.library = MLD.library || {};
Object.assign(MLD.library, { renderTrackResults });
