(function (MLD) {
const S = MLD.state;
const { $$, $ } = MLD.dom;
const { esc, mediaUrl, GRID_PAGE_SIZE } = MLD.core;
const { tr } = MLD.i18n;
const { openAlbum } = MLD.detail;

/* 当前筛选（含视图内搜索）命中的专辑 —— 「全选」和渲染网格共用同一份口径 */
function viewAlbums() {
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

function pageMeta(total, page, size) {
  const pages = Math.max(1, Math.ceil(total / size));
  const cur = Math.min(Math.max(1, Number(page) || 1), pages);
  return { page: cur, pages, start: (cur - 1) * size, end: Math.min(total, cur * size) };
}

function pageNumbers(cur, pages) {
  const out = [];
  const add = n => { if (!out.includes(n)) out.push(n); };
  add(1);
  const from = Math.max(2, cur - 2), to = Math.min(pages - 1, cur + 2);
  if (from > 2) out.push("...");
  for (let n = from; n <= to; n++) add(n);
  if (to < pages - 1) out.push("...");
  add(pages);
  return out;
}

// attr：grid 用 gpage，曲目清单用 spage，避免两套分页按钮互相抢事件
function pagerHtml(page, pages, total, unit, attr) {
  if (!total) return "";
  if (pages <= 1) return `<div class="pager"><span class="pager-info">${tr("共 {total} {unit}", { total, unit })}</span></div>`;
  const nums = pageNumbers(page, pages).map(n => n === "..."
    ? '<span class="pager-gap">…</span>'
    : `<button class="mini page-btn ${n === page ? "active" : ""}" data-${attr}="${n}"${n === page ? ' aria-current="page"' : ""}>${n}</button>`).join("");
  return `<div class="pager">
    <button class="mini page-btn" data-${attr}="${page - 1}"${page <= 1 ? " disabled" : ""}>${tr("上一页")}</button>
    ${nums}
    <button class="mini page-btn" data-${attr}="${page + 1}"${page >= pages ? " disabled" : ""}>${tr("下一页")}</button>
    <span class="pager-info">${tr("第 {page}/{pages} 页 · 共 {total} {unit}", { page, pages, total, unit })}</span>
  </div>`;
}

function setPager(html) {
  const el = $("#pageFoot");
  if (!el) return;
  el.innerHTML = html || "";
  el.classList.toggle("hidden", !html);
  if (!el.dataset.bound) {
    el.dataset.bound = "1";
    el.addEventListener("click", e => {
      const btn = e.target.closest("[data-gpage],[data-spage]");
      if (!btn || btn.disabled) return;
      const p = Number(btn.getAttribute("data-gpage") || btn.getAttribute("data-spage"));
      if (!Number.isFinite(p)) return;
      if (btn.hasAttribute("data-gpage")) {
        S.gridPage = p;
        renderGrid();
      } else {
        S.statPage = p;
        // 目录模式下分页必须重绘目录曲目列表；之前固定调 MLD.library.renderTrackResults()
        // 会在 statKind 为空时回退成「全库警告列表」，把主视图换掉。
        if (S.sideTab === "dir") MLD.library.renderDirTracks();
        else MLD.library.renderTrackResults();
      }
      window.scrollTo({ top: 0, behavior: "smooth" });
    });
  }
}

function renderGrid() {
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
          <h3 title="${esc(al.name)}">${esc(al.name)} ${MLD.main.albumStateTags(al)}</h3>
          ${MLD.main.albumNameLine(al)}
          <p>${esc(al.artist)} · ${tr("{n} 首", { n: (al.stats || {}).tracks || 0 })}${(al.discs || 0) > 1 ? tr(" · {n} 碟", { n: al.discs }) : ""}</p>
          <div class="tags">${MLD.main.albumIssueTags(al)}</div>
          <div class="card-actions">
            ${MLD.main.albumCardActions(al)}
          </div>
        </div>
      </div>`).join("")}</div>`;
  setPager(pagerHtml(pg.page, pg.pages, matched.length, tr("张"), "gpage"));
  $$("#mainView .card-check").forEach(cb => cb.addEventListener("change", () => {
    const id = cb.getAttribute("data-album");
    if (cb.checked) S.selAlbums.add(id); else S.selAlbums.delete(id);
    MLD.tree.renderTree(); MLD.main.updateSelInfo(); MLD.main.renderToolActions();
  }));
  $$("#mainView [data-act]").forEach(btn => btn.addEventListener("click", async () => {
    const act = btn.getAttribute("data-act");
    const id = btn.getAttribute("data-album");
    if (act === "clearArtist") {
      S.artistFilter = "";
      S.gridPage = 1;
      S.selAlbums.clear();
      MLD.main.renderMenu();
      MLD.main.renderMain();
      MLD.tree.renderTree();
      return;
    }
    if (act === "view") return openAlbum(id);
    if (act === "match") return MLD.actions.autoMatchAlbum(MLD.actions.albumById(id));
    if (act === "confirmalbum") return MLD.actions.confirmAlbumSuggestion(MLD.actions.albumById(id));
    if (act === "verify") return MLD.actions.verifyContent([id]);
    if (act === "dl") return MLD.main.openAlbumPlan([id], false, "download");
    if (act === "tag") return MLD.actions.scrapeAlbumTags([id]);
  }));
}

function bindGridSearch() {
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
        MLD.library.renderDirTracks();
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
function refocusSearch(input) {
  const again = input || $("#gridSearch");
  if (!again) return;
  again.focus();
  const v = again.value;
  again.setSelectionRange(v.length, v.length);
}

/* 专辑网格、分页与视图内搜索。 */
Object.assign(MLD.detail, {
  viewAlbums, pageMeta, pageNumbers, pagerHtml, setPager, renderGrid,
  bindGridSearch, refocusSearch,
});
})(window.MLD = window.MLD || {});
