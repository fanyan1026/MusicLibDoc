(function (MLD) {
const S = MLD.state;
const { $$, $ } = MLD.dom;
const { esc, toast } = MLD.core;
const { tr } = MLD.i18n;
/* 主视图与类目菜单：renderMain、类目统计、菜单按钮 */
function renderMain() {
  // 待整理工作台是独立页面：后台刷新（扫描/整理任务回调）不能把它顶回乐库视图。
  if (S.toolPage) return;
  MLD.main.renderMenu();
  MLD.main.updateSelInfo();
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
  if (S.sideTab === "dir") return MLD.library.renderDirTracks();
  if (S.view === "tracks" && S.statKind) return MLD.library.renderTrackResults();
  if (S.view === "detail" && S.currentAlbum) return MLD.detail.renderDetail();
  $("#mainView").onclick = null;
  return MLD.detail.renderGrid();
}

/* 类目菜单：八个主类目，动作栏只显示当前类目的按钮 */
const MENU_TABS = [
  ["all", tr("全部专辑")], ["none", tr("未匹配")], ["review", tr("待确认")], ["matched", tr("已匹配")],
  ["missing", tr("缺少歌词")], ["bad", tr("严重问题")], ["warn", tr("警告提醒")], ["ok", tr("正常")]
];

function categoryCounts(scopeId = S.artistFilter) {
  const all = S.lib.albums || [];
  const albums = scopeId ? all.filter(al => al.artist_id === scopeId) : all;
  const albumIDs = new Set(albums.map(al => al.id));
  const c = { all: albums.length, none: 0, review: 0, matched: 0, missing: 0, bad: 0, warn: 0, ok: 0 };
  albums.forEach(al => {
    const state = al.state || "";
    if (state === "none") c.none++;
    else if (state === "review") c.review++;
    else c.matched++;
  });
  // 曲目全量还没按需加载（首屏只看专辑网格）时用专辑自带统计汇总：
  // 后端的 ok/bad/warn/missing/info 与这里逐首计的口径相同，不必为此先拉全部曲目。
  if (!S.tracksReady) {
    albums.forEach(al => {
      const st = al.stats || {};
      c.missing += Number(st.missing) || 0;
      c.bad += Number(st.bad) || 0;
      c.warn += (Number(st.warn) || 0) + (Number(st.info) || 0);
      c.ok += Number(st.ok) || 0;
    });
    return c;
  }
  Object.values(S.tracks || {}).forEach(t => {
    if (scopeId && !albumIDs.has(t.album_id)) return;
    const inst = !!t.instrumental || !!(t.manual && t.manual.instrumental);
    const st = t.status || "ok";
    if (!t.lrc_path && !inst) c.missing++;
    if (st === "bad") c.bad++;
    else if (st === "warn") c.warn++;
    else if (st === "ok") {
      if (MLD.library.hasInfoIssue(t)) c.warn++;
      else c.ok++;
    }
  });
  return c;
}

function renderMenu() {
  // 目录模式是独立模式：顶部不显示专辑类目 chips（那些会切到专辑模式），
  // 只留目录专属动作栏，避免两个模式的入口混在一起。
  if (S.sideTab === "dir") {
    $("#filterChips").innerHTML = `<div class="menu-row"><span class="menu-empty">${tr("目录模式 · 从左侧选文件夹，可整夹修改标签")}</span></div>`;
    MLD.main.renderToolActions();
    MLD.main.updateSelInfo();
    return;
  }
  // 第一行永远是全库口径的八个主类目；只有选中艺术家时，第二行才出现「范围 · 艺术家」。
  const counts = categoryCounts("");
  // 范围行只在“真的处于某个歌手范围”时出现；点顶部八类目回全库后不再残留，
  // 避免和左侧树、顶部计数同时显示同一个范围。
  const scopeArtist = S.artistFilter
    ? (S.lib.artists || []).find(a => a.id === S.artistFilter)
    : null;
  const scopeCounts = scopeArtist ? categoryCounts(scopeArtist.id) : null;
  const cur = S.view === "detail" ? "all" : S.filter;
  const tabHtml = ([k, label]) => {
    const albumTab = k === "all" || k === "none" || k === "review" || k === "matched";
    const active = !S.artistFilter && cur === k;
    return `<button class="menu-tab ${active ? "active" : ""}" data-filter="${k}">${esc(label)}<span class="tab-n">${counts[k] || 0} ${albumTab ? tr("张") : tr("首")}</span></button>`;
  };
  const scopeTab = scopeArtist ? `<button class="menu-tab scope-tab ${S.artistFilter ? "active" : ""}" data-filter="scope" title="${tr("只统计 {name} 的专辑与曲目；点上面一行可回到全库", { name: esc(scopeArtist.name) })}">${tr("范围 · {name}", { name: esc(scopeArtist.name) })}<span class="tab-n">${tr("{n} 张", { n: scopeCounts.all })}</span></button>` : "";
  // 「最近入库」不是专辑口径，是自动入库的待确认队列；放在主类目行末尾当入口，
  // 点进去是左侧列表 + 右侧内容的独立工作台。
  // 「最近入库」不是专辑口径，不挤进这一排类目；它的入口在左侧「乐库」组、
  // 「目录」旁边，点进去是左侧列表 + 右侧内容的工作台。
  $("#filterChips").innerHTML = `<div class="menu-row">${MENU_TABS.map(tabHtml).join("")}</div>${scopeTab ? `<div class="menu-row scope-row">${scopeTab}</div>` : ""}`;
  const intakeN = $("#sideIntakeN");
  if (intakeN) intakeN.textContent = tr("{n} 首", { n: S.intakeCount || 0 });
  $$("#filterChips .menu-tab[data-filter]").forEach(b => b.addEventListener("click", () => {
    const k = b.getAttribute("data-filter");
    S.search = "";
    const gs = $("#gridSearch");
    if (gs) gs.value = "";
    S.currentAlbum = null;
    if (k === "scope") {
      // 切回范围行：沿用最近一次选中的艺术家，不再从全库重新挑。
      S.artistFilter = S.lastScopeArtist;
      S.selAlbums.clear();
      S.selTracks.clear();
      S.filter = "all";
      S.view = "albums";
      S.statKind = null;
      S.gridPage = 1;
      MLD.tree.renderTree();
      try {
        renderMain();
        window.scrollTo({ top: 0, behavior: "smooth" });
      } catch (e) {
        toast(tr("列表加载失败：{error}", { error: e.message }), "err");
      }
      return;
    }
    // 点第一行任意类目 = 回到全库口径，范围行隐藏；要再进范围，点左侧树。
    S.artistFilter = "";
    const albumTab = k === "all" || k === "none" || k === "review" || k === "matched";
    if (albumTab) {
      if (S.filter !== k) S.selAlbums.clear();
      S.selTracks.clear();
      S.view = "albums";
      S.statKind = null;
      S.filter = k;
      S.gridPage = 1;
    } else {
      if (S.statKind !== k) S.selTracks.clear();
      S.statKind = k;
      S.view = "tracks";
      S.filter = k;
      S.statPage = 1;
    }
    MLD.tree.renderTree();
    try {
      renderMain();
      window.scrollTo({ top: 0, behavior: "smooth" });
    } catch (e) {
      toast(tr("列表加载失败：{error}", { error: e.message }), "err");
    }
  }));
  MLD.main.renderToolActions();
  const activeTab = $("#filterChips .menu-tab.active");
  if (activeTab) activeTab.scrollIntoView({ block: "nearest", inline: "nearest" });
}

function menuBtn(act, label, opts) {
  const o = opts || {};
  return `<button class="btn small ${o.primary ? "primary-ghost" : "ghost"}${o.extra ? " extra" : ""}" data-mact="${act}"${o.disabled ? " disabled" : ""}${o.title ? ` title="${esc(o.title)}"` : ""}>${label}</button>`;
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.main。 */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { renderMain, categoryCounts, renderMenu, menuBtn });
})(window.MLD = window.MLD || {});
