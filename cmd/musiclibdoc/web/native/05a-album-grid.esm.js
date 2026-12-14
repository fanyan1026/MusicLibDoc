/* 原生 ES module 构建产物（源：web-src/05a-album-grid.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02b2-library-dir-tracks.esm.js";
import "./04a-selection.esm.js";
import "./04b2-category-menu.esm.js";
import "./04c-album-plan.esm.js";
import "./04d2-album-badges.esm.js";
import "./05a1-album-pager.esm.js";
import "./06b-download-fix.esm.js";
import "./06c-actions-album.esm.js";
import "./06d-actions-auto.esm.js";

/*
 * @export detail: bindGridSearch, refocusSearch, renderGrid, viewAlbums
 * @import actions: albumById, autoMatchAlbum, confirmAlbumSuggestion, scrapeAlbumTags, verifyContent
 * @import core: GRID_PAGE_SIZE, esc, mediaUrl
 * @import detail: pageMeta, pagerHtml, setPager
 * @import dom: $, $$
 * @import i18n: tr
 * @import library: renderDirTracks
 * @import main: albumCardActions, albumIssueTags, albumNameLine, albumStateTags, renderMenu, updateSelInfo
 * @import cmd: on, run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $, $$, esc, GRID_PAGE_SIZE, mediaUrl } from "./01-core.esm.js";
import { renderDirTracks } from "./02b2-library-dir-tracks.esm.js";
import { updateSelInfo } from "./04a-selection.esm.js";
import { renderMenu } from "./04b2-category-menu.esm.js";
import { albumCardActions } from "./04c-album-plan.esm.js";
import { albumIssueTags, albumNameLine, albumStateTags } from "./04d2-album-badges.esm.js";
import { pageMeta, pagerHtml, setPager } from "./05a1-album-pager.esm.js";
import { albumById, autoMatchAlbum } from "./06b-download-fix.esm.js";
import { verifyContent } from "./06c-actions-album.esm.js";
import { confirmAlbumSuggestion, scrapeAlbumTags } from "./06d-actions-auto.esm.js";

const S = MLD.state;

/* 当前筛选（含视图内搜索）命中的专辑 —— 「全选」和渲染网格共用同一份口径 */
export function viewAlbums() {
  const albums = (S.lib.albums || []).filter(al => {
    if (S.artistFilter && al.artist_id !== S.artistFilter) return false;
    const st = al.stats || {};
    const state = al.state || "";
    if (S.filter === "none") return state === "none";
    if (S.filter === "review") return state === "review";
    if (S.filter === "matched") return !(state === "none" || state === "review");
    if (S.filter === "missing") return (st.missing || 0) > 0;
    if (S.filter === "bad") return (st.bad || 0) > 0;
    if (S.filter === "warn") return (st.warn || 0) + (st.info || 0) > 0;
    if (S.filter === "ok") return (st.ok || 0) > 0;
    return true;
  });
  const kw = (S.search || "").trim().toLowerCase();
  return kw ? albums.filter(al =>
    ((al.name || "") + " " + (al.artist || "") + " " + (al.dir_name || "")).toLowerCase().includes(kw)) : albums;
}

export function renderGrid() {
  const matched = viewAlbums();
  const kw = (S.search || "").trim();
  const artist = S.artistFilter ? (S.lib.artists || []).find(a => a.id === S.artistFilter) : null;
  if (!matched.length) {
    $("#mainView").innerHTML = `<div class="empty">${kw ? tr("没有匹配的专辑") : (artist ? tr("该艺术家没有符合条件的专辑") : tr("没有符合条件的专辑，先扫描或换个筛选"))}</div>`;
    setPager("");
    return;
  }
  // 分页渲染：一页固定 24 张，几千张专辑也不会一次塞满 DOM
  const pg = pageMeta(matched.length, S.gridPage, GRID_PAGE_SIZE);
  S.gridPage = pg.page;
  const shown = matched.slice(pg.start, pg.end);
  $("#mainView").innerHTML = `
    <div class="grid">${shown.map(al => `
      <div class="card" data-album="${al.id}">
        <div class="cover">
          ${al.cover ? `<img src="${esc(mediaUrl(al.cover))}" loading="lazy" decoding="async" onerror="this.replaceWith('♪')">` : "♪"}
          <label class="sel"><input type="checkbox" class="card-check" data-album="${al.id}" ${S.selAlbums.has(al.id) ? "checked" : ""}></label>
        </div>
        <div class="card-body">
          <h3 title="${esc(al.name)}">${esc(al.name)} ${albumStateTags(al)}</h3>
          ${albumNameLine(al)}
          <p>${esc(al.artist)} · ${tr("{n} 首", { n: (al.stats || {}).tracks || 0 })}${(al.discs || 0) > 1 ? tr(" · {n} 碟", { n: al.discs }) : ""}</p>
          <div class="tags">${albumIssueTags(al)}</div>
          <div class="card-actions">
            ${albumCardActions(al)}
          </div>
        </div>
      </div>`).join("")}</div>`;
  setPager(pagerHtml(pg.page, pg.pages, matched.length, tr("张"), "gpage"));
  $$("#mainView .card-check").forEach(cb => cb.addEventListener("change", () => {
    const id = cb.getAttribute("data-album");
    if (cb.checked) S.selAlbums.add(id); else S.selAlbums.delete(id);
    MLD.cmd.run("tree.renderTree"); updateSelInfo(); MLD.cmd.run("main.renderToolActions");
  }));
  $$("#mainView [data-act]").forEach(btn => btn.addEventListener("click", async () => {
    const act = btn.getAttribute("data-act");
    const id = btn.getAttribute("data-album");
    if (act === "clearArtist") {
      S.artistFilter = "";
      S.gridPage = 1;
      S.selAlbums.clear();
      renderMenu();
      MLD.cmd.run("main.render");
      MLD.cmd.run("tree.renderTree");
      return;
    }
    if (act === "view") return MLD.cmd.run("detail.openAlbum", id);
    if (act === "match") return autoMatchAlbum(albumById(id));
    if (act === "confirmalbum") return confirmAlbumSuggestion(albumById(id));
    if (act === "verify") return verifyContent([id]);
    if (act === "dl") return MLD.cmd.run("main.openAlbumPlan", [id], false, "download");
    if (act === "tag") return scrapeAlbumTags([id]);
  }));
}

export function bindGridSearch() {
  const input = $("#gridSearch");
  if (!input) return;
  let timer = null;
  input.addEventListener("input", e => {
    // 目录模式：搜词存 S.dirSearch，刷新右侧曲目列表；专辑模式照旧存 S.search。
    // 回调触发时要核对模式仍是输入时的模式：180ms 内切了专辑/目录，旧模式
    // 的回调会把刚画好的新视图盖掉。
    const dirMode = S.sideTab === "dir";
    clearTimeout(timer);
    if (dirMode) {
      S.dirSearch = e.target.value;
      S.statPage = 1;
      timer = setTimeout(() => {
        if (S.sideTab !== "dir") return;
        renderDirTracks();
        refocusSearch(input);
      }, 180);
      return;
    }
    S.search = e.target.value;
    S.gridPage = 1;
    timer = setTimeout(() => {
      if (S.sideTab === "dir") return;
      renderGrid();
      refocusSearch(input);
    }, 180);
  });
}

// 搜索输入后重新聚焦并把光标放到末尾（渲染会重建 DOM，输入框本身不变但焦点可能丢）。
export function refocusSearch(input) {
  const again = input || $("#gridSearch");
  if (!again) return;
  again.focus();
  const v = again.value;
  again.setSelectionRange(v.length, v.length);
}

/* 专辑网格、分页与视图内搜索。 */
// 分页器与详情页都要重绘网格；登记成命令把「网格 → 分页器」这条边也反转掉。
MLD.cmd.on("detail.renderGrid", renderGrid);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.detail = MLD.detail || {};
Object.assign(MLD.detail, { bindGridSearch, refocusSearch, renderGrid, viewAlbums });
