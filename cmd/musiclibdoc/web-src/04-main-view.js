
function updateSelInfo() {
  const n = S.selAlbums.size, m = S.selTracks.size;
  const parts = [];
  if (n) parts.push(`${n} 张专辑`);
  if (m) parts.push(`${m} 首曲目`);
  $("#selInfo").textContent = parts.length ? "已选 " + parts.join(" / ") : "未选择";
  const dl = $("#btnAlbumDownload"), fx = $("#btnAlbumFix");
  if (dl) dl.textContent = n ? `匹配 ${n} 张专辑` : "整专辑匹配歌词";
}

/* 标记接口会立刻返回最新记录；先就地更新，避免 /api/library 缓存慢一拍导致“点了没反应” */
function patchLocalTrack(view) {
  if (!view || !view.id) return;
  const t = S.tracks[view.id];
  if (t) Object.assign(t, view);
  ((S.lib || {}).albums || []).forEach(a => {
    (a.tracks || []).forEach(x => { if (x.id === view.id) Object.assign(x, view); });
  });
}

async function flagTracks(ids, flag, value) {
  const label = { perfect: "标记已处理", instrumental: "标记纯音乐", notbilingual: "标记不是双语", clear: "取消标记" }[flag] || "标记";
  if (!ids.length) return toast("先勾选曲目", "err");
  try {
    // 批量标记必须跟单曲标记一样尊重「仅预检不写入」：后端 dry_run 缺省是实写，
    // 漏传时勾了预检也会真的写标记和占位歌词。
    const r = await api("/api/track/flag-batch", {
      method: "POST", body: JSON.stringify(withDryRun({ ids, flag, value }))
    });
    toast(r.message || (label + "完成"), r.skipped && r.skipped.length ? "err" : "ok");
    S.selTracks.clear();
    (r.tracks || []).forEach(patchLocalTrack);
    renderMain();
    refreshData();
  } catch (e) { toast(label + "失败：" + e.message, "err"); }
}

async function markAlbums(ids, flag, value) {
  if (!ids.length) return toast("先勾选专辑", "err");
  const tids = [];
  for (const al of (S.lib.albums || []).filter(a => ids.includes(a.id))) {
    await ensureAlbumTracks(al.id);
    (al.tracks || []).forEach(t => tids.push(t.id));
  }
  if (!tids.length) return toast("选中的专辑没有曲目", "err");
  await flagTracks(tids, flag, value);
}

function albumScopeIds() {
  if (S.selAlbums.size) return Array.from(S.selAlbums);
  if (S.currentAlbum) return [S.currentAlbum];
  return [];
}

function renderMain() {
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
      gs.placeholder = "搜索歌曲 / 演唱者";
      if (gs.value !== S.dirSearch) gs.value = S.dirSearch;
    } else {
      gs.placeholder = "在当前视图搜索专辑 / 歌手";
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
  if (S.view === "detail" && S.currentAlbum) return renderDetail();
  $("#mainView").onclick = null;
  return renderGrid();
}

/* 类目菜单：八个主类目，动作栏只显示当前类目的按钮 */
const MENU_TABS = [
  ["all", "全部专辑"], ["none", "未匹配"], ["review", "待确认"], ["matched", "已匹配"],
  ["missing", "缺少歌词"], ["bad", "严重问题"], ["warn", "警告提醒"], ["ok", "正常"]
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
      if (hasInfoIssue(t)) c.warn++;
      else c.ok++;
    }
  });
  return c;
}

function renderMenu() {
  // 目录模式是独立模式：顶部不显示专辑类目 chips（那些会切到专辑模式），
  // 只留目录专属动作栏，避免两个模式的入口混在一起。
  if (S.sideTab === "dir") {
    $("#filterChips").innerHTML = '<div class="menu-row"><span class="menu-empty">目录模式 · 从左侧选文件夹，可整夹修改标签</span></div>';
    renderToolActions();
    updateSelInfo();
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
    return `<button class="menu-tab ${active ? "active" : ""}" data-filter="${k}">${esc(label)}<span class="tab-n">${counts[k] || 0} ${albumTab ? "张" : "首"}</span></button>`;
  };
  const scopeTab = scopeArtist ? `<button class="menu-tab scope-tab ${S.artistFilter ? "active" : ""}" data-filter="scope" title="只统计 ${esc(scopeArtist.name)} 的专辑与曲目；点上面一行可回到全库">范围 · ${esc(scopeArtist.name)}<span class="tab-n">${scopeCounts.all} 张</span></button>` : "";
  // 「最近入库」不是专辑口径，是自动入库的待确认队列；放在主类目行末尾当入口，
  // 点进去是左侧列表 + 右侧内容的独立工作台。
  const intakeChip = `<button class="menu-tab intake-tab" data-intake-open="1" title="自动整理刚放进库、还没确认的曲目；不标记会一直留着">最近入库<span class="tab-n">${S.intakeCount || 0} 首</span></button>`;
  $("#filterChips").innerHTML = `<div class="menu-row">${MENU_TABS.map(tabHtml).join("")}${intakeChip}</div>${scopeTab ? `<div class="menu-row scope-row">${scopeTab}</div>` : ""}`;
  const intakeOpen = $("#filterChips [data-intake-open]");
  if (intakeOpen) intakeOpen.addEventListener("click", () => openToolPage("intake"));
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
      renderTree();
      try {
        renderMain();
        window.scrollTo({ top: 0, behavior: "smooth" });
      } catch (e) {
        toast("列表加载失败：" + e.message, "err");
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
    renderTree();
    try {
      renderMain();
      window.scrollTo({ top: 0, behavior: "smooth" });
    } catch (e) {
      toast("列表加载失败：" + e.message, "err");
    }
  }));
  renderToolActions();
  const activeTab = $("#filterChips .menu-tab.active");
  if (activeTab) activeTab.scrollIntoView({ block: "nearest", inline: "nearest" });
}

function menuBtn(act, label, opts) {
  const o = opts || {};
  return `<button class="btn small ${o.primary ? "primary-ghost" : "ghost"}${o.extra ? " extra" : ""}" data-mact="${act}"${o.disabled ? " disabled" : ""}${o.title ? ` title="${esc(o.title)}"` : ""}>${label}</button>`;
}

function selectedTrackIds() {
  return Array.from(S.selTracks);
}

/* 专辑状态统一口径：页面按钮只读这一处，避免卡片、列表、详情各算一套 */
function albumUiState(al) {
  const st = (al && al.state) || "";
  const stats = (al && al.stats) || {};
  const matched = !(st === "none" || st === "review");
  const missing = Number(stats.missing || 0);
  const issues = Number(stats.issues || 0);
  const tracks = Number(stats.tracks || 0);
  const tracksTotal = Number((al && al.tracks_total) || 0);
  const diff = !!(al && al.manual && tracksTotal > 0 && tracks !== tracksTotal);
  // 曲目明细是打开专辑时才拉的：没拉过时用 -1 表示「还没算」，卡片上改显示问题数，
  // 真正点「修复」时再补拉（见 fixAlbum）。
  const loaded = !!(al && Array.isArray(al.tracks));
  const fixable = loaded ? al.tracks.filter(t => localActionsFor(t).length).length : -1;
  return { matched, missing, issues, tracks, diff, fixable };
}

function albumCardActions(al) {
  const view = `<button data-act="view" data-album="${al.id}" title="打开专辑详情">查看专辑</button>`;
  if (!albumIsMatched(al)) {
    return view
      + `<button data-act="match" data-album="${al.id}" class="primary" title="只建立平台专辑映射，不下载歌词">匹配专辑</button>`
      + `<button data-act="dl" data-album="${al.id}" title="先选平台专辑（元数据），再进入歌词预览；确认后才写盘">下载歌词</button>`
      + `<button data-act="tag" data-album="${al.id}" title="写专辑/演唱者标签并嵌入封面；不改歌词">刮削标签</button>`;
  }
  return view
    + `<button data-act="dl" data-album="${al.id}" class="primary" title="按整张专辑生成补缺与差异预览，确认后才写盘">下载歌词</button>`
    + `<button data-act="verify" data-album="${al.id}" title="只读核对，不改歌词">核对</button>`
    + `<button data-act="tag" data-album="${al.id}" title="写专辑/演唱者标签并嵌入封面；不改歌词">刮削标签</button>`;
}

function selectedIssueCodes(kind) {
  const ids = selectedTrackIds();
  const out = new Set();
  ids.forEach(id => {
    const t = S.tracks[id];
    if (!t) return;
    (t.issues || []).forEach(i => {
      if (!i.code || i.code === "instrumental") return;
      // 纯提醒（无修复动作）不进批量修复候选，否则后端按 code 兜底会误改歌词抬头
      if (!i.fix || i.manual) return;
      // 缺歌词/无时间轴的修复动作是"下载歌词"，要走选平台+预览确认的下载流程，
      // 不能混进本地批量修复（本地修不了，提交过去只会报"没有对应动作"）。
      if (i.fix === "download_lyric") return;
      if (kind === "high" ? i.level === "high" : i.level !== "high") out.add(i.code);
    });
  });
  return Array.from(out);
}

// 选中曲目里"本地修不了、必须下载歌词"的：缺歌词(lyric_missing) / 有歌词但无时间轴(no_timeline)。
// 与 selectedIssueCodes 分开：那边的 codes 只给本地修复，这些交给下载任务。
function selectedDownloadTrackIds() {
  const out = new Set();
  selectedTrackIds().forEach(id => {
    const t = S.tracks[id];
    if (!t || t.instrumental) return;
    (t.issues || []).forEach(i => {
      if (i.fix === "download_lyric" && !i.manual) out.add(id);
    });
  });
  return Array.from(out);
}

// 修复按钮的"顺手下载"：只开 download，其余阶段全关；自动匹配平台专辑，
// 不弹选版本/预览确认。后端下载分支自带纯音乐/锁定歌词跳过 + 下载前二次确认，
// 不会覆盖已校对歌词。与本地修复任务互不互斥，两个任务条并行推进。
async function autoDownloadForFix(ids) {
  const body = withDryRun({
    ids,
    download: true,
    local_fix: false,
    tag_fix: false,
    instrumental: false,
    album_match: true,
    fill_meta: true,
    zh: S.zhMode || "off",
    bi: S.bi || "std",
    title: `补歌词（${ids.length} 首：缺歌词/无时间轴）`,
  });
  try {
    const job = await api("/api/auto", { method: "POST", body: JSON.stringify(body) });
    if (job && job.id) watchJob(job);
    return true;
  } catch (e) {
    // 已有下载任务在跑时后端返回 409：不算失败，提示用户稍后手动补。
    if (/已有.*任务|正在/.test(e.message || "")) {
      toast("已有下载任务在进行；这批缺歌词/无时间轴曲目请用「下载歌词」按钮补", "err");
    } else {
      toast("自动补歌词失败：" + (e.message || ""), "err");
    }
    return false;
  }
}

async function batchFixSelected(kind) {
  const codes = selectedIssueCodes(kind);
  const dlIds = kind === "high" ? selectedDownloadTrackIds() : []; // 缺歌词/无时间轴都是 high
  if (!codes.length && !dlIds.length) {
    return toast(kind === "high" ? "所选曲目没有可修复的问题" : "所选曲目没有可修复的警告问题", "err");
  }
  if (codes.length) {
    // 同一首既本地可修又需下载（如编码乱码+无时间轴）时排除出本地修复：
    // 下载任务会写整份带时间轴的 UTF-8 歌词，顺带解决编码问题；两个任务并行
    // 写同一 .lrc 时，本地的 ActConvertEncoding 读旧内容写回会覆盖掉新歌词。
    const localIds = dlIds.length ? selectedTrackIds().filter(id => !dlIds.includes(id)) : undefined;
    if (!localIds || localIds.length) await batchFixTracks(codes, localIds);
  }
  if (dlIds.length) await autoDownloadForFix(dlIds);
}

/* 多张专辑不复制详情页那排按钮：只生成一张逐张处理的计划 */
function openAlbumPlan(ids, overwrite, mode) {
  const wantDownload = mode === "download";
  const list = ids.map(albumById).filter(Boolean);
  if (!list.length) return toast("先勾选专辑", "err");
  if (list.length === 1) {
    const al = list[0];
    if (!albumIsMatched(al)) {
      // 从「下载歌词」进来：先选平台专辑（元数据），选完直接进歌词预览。
      // 从「整理所选」进来：只匹配，不下载。
      return openVersions(al.id, wantDownload ? {} : { matchOnly: true });
    }
    return previewAlbumDownload(al.id, { forceAll: !!overwrite });
  }
  const rows = list.map(al => {
    const ui = albumUiState(al);
    let act = "verify", label = "核对歌词", hint = "歌词完整，只读核对";
    if (!ui.matched) {
      act = wantDownload ? "download" : "match";
      label = wantDownload ? "下载歌词" : "匹配这张";
      hint = wantDownload ? "先选平台专辑（元数据），再进入歌词预览" : "只建立平台身份";
    } else if (ui.missing) {
      act = "preview"; label = wantDownload ? "下载歌词" : `预览补缺 ${ui.missing} 首`; hint = `缺 ${ui.missing} 首`;
    } else if (ui.fixable > 0 || (ui.fixable < 0 && ui.issues > 0)) {
      act = wantDownload ? "preview" : "fix";
      label = wantDownload ? "下载歌词" : (ui.fixable > 0 ? `修复 ${ui.fixable} 首` : `本地问题 ${ui.issues} 处`);
      hint = `${ui.issues} 处本地问题`;
    } else if (ui.diff) {
      act = "preview"; label = wantDownload ? "下载歌词" : "预览对比"; hint = "平台曲目数与本地不同";
    } else if (wantDownload) {
      act = "preview"; label = "下载歌词"; hint = "按整张专辑预览，已有且差异不大的歌词保留";
    }
    return `<div class="job-row" style="align-items:flex-start;gap:12px">
      <div style="flex:1;min-width:0">
        <div class="jr-title" style="white-space:normal;font-weight:600">${esc(al.name || al.dir_name || "未命名专辑")}</div>
        <div class="jr-stage" style="white-space:normal;color:var(--muted)">${esc(al.artist || "")} · ${ui.tracks} 首 · ${esc(hint)}</div>
      </div>
      <button class="btn small ghost" data-plan-act="${act}" data-plan-id="${al.id}">${label}</button>
    </div>`;
  }).join("");
  showModal(wantDownload ? "下载所选专辑歌词" : (overwrite ? "重新整理所选专辑" : "整理所选专辑"),
    wantDownload ? "逐张进入歌词预览；未匹配先选平台专辑，确认后才写盘" : "先看计划，再逐张处理；这里不会一次写盘", `
    <div class="hint" style="margin-bottom:10px">共 ${list.length} 张。点每张专辑的按钮进入对应的预览或修复；写盘仍然要再确认。</div>
    <div class="job-list" style="max-height:52vh;display:flex">${rows}</div>`);
  $$("#modalBody [data-plan-act]").forEach(b => b.addEventListener("click", () => {
    const id = b.getAttribute("data-plan-id");
    const act = b.getAttribute("data-plan-act");
    hideModal();
    if (act === "download") {
      const al = albumById(id);
      if (al && !albumIsMatched(al)) openVersions(id, {});
      else previewAlbumDownload(id, { forceAll: !!overwrite });
    }
    else if (act === "match") autoMatchAlbum(albumById(id));
    else if (act === "fix") fixAlbum(albumById(id));
    else if (act === "verify") verifyContent([id]);
    else previewAlbumDownload(id, { forceAll: !!overwrite });
  }));
}

function renderToolActions() {
  const box = $("#toolActions");
  if (!box) return;
  if (S.viewer) {
    box.innerHTML = '<span class="menu-empty">只读访客：可以浏览、搜索、试听和查看歌词；整理/修复/写入操作仅管理员可用</span>';
    return;
  }
  const body = box.closest(".menu-body");
  if (body) body.classList.remove("hidden");
  box.classList.remove("hidden");
  const nT = S.selTracks.size, nA = S.selAlbums.size;
  let html = "";
  if (S.sideTab === "dir") {
    // 目录模式固定显示目录专属工具，不随专辑模式的 view 变化。
    const rows = S.dirFilter ? tracksInDir(S.dirFilter).length : 0;
    // 快速修改标签只认右侧勾选的曲目，不再默认整夹全选。
    const chosen = S.dirFilter ? selectedTracksInDir(S.dirFilter).length : 0;
    html = menuBtn("dir_edittags", `快速修改标签${chosen ? `（选中 ${chosen} 首）` : "（先勾选曲目）"}`, { primary: true, disabled: !chosen, title: "只对右侧勾选的曲目写专辑名 / 专辑艺人 / 演唱者标签，可选统一替换专辑封面；不走专辑匹配分组" })
      + menuBtn("sel_all", `全选（${rows} 首）`, { disabled: !rows })
      + menuBtn("sel_none", "取消全选", { disabled: !rows || !nT });
    box.innerHTML = html;
    return;
  }
  if (S.view === "tracks" && S.statKind) {
    const kind = S.statKind;
    const rows = statRows(kind).length;
    const noneT = nT === 0;
    const tabName = { missing: "缺歌词", bad: "严重", warn: "警告", ok: "正常", info: "提醒" }[kind] || "曲目";
    if (kind === "missing") {
      html = menuBtn("track_download", `下载歌词${nT ? "（" + nT + " 首）" : ""}`, { primary: true, disabled: noneT, title: "按曲目所属专辑分组；未匹配先选平台专辑（元数据），已匹配按整张专辑生成补缺预览" });
    } else if (kind === "bad") {
      html = menuBtn("track_quick_severe", `修复所选（仅严重）${nT ? "（" + nT + " 首）" : ""}`, { primary: true, disabled: noneT, title: "本地可修的严重问题（编码乱码等）就地修；缺歌词/无时间轴自动联网补歌词（自动匹配专辑，不弹确认）" });
    } else if (kind === "warn") {
      html = menuBtn("track_quick_warn", `修复所选（仅警告）${nT ? "（" + nT + " 首）" : ""}`, { primary: true, disabled: noneT, title: "只修复警告类问题（双语未整理、抬头缺失、标签不符等），不碰严重类" })
        + menuBtn("track_mark", `跳过并锁定${nT ? "（" + nT + " 首）" : ""}`, { disabled: noneT, title: "歌词保持不变，之后不再反复处理这些曲目" });
    } else if (kind === "ok" || kind === "info") {
      html = menuBtn("track_verify", `核对所选${nT ? "（" + nT + " 首）" : ""}`, { primary: true, disabled: noneT, title: "只读核对：把本地歌词和平台歌词比一遍，不改文件" });
    }
    html += menuBtn("track_tag", `刮削标签${nT ? "（" + nT + " 首）" : ""}`, { disabled: noneT, title: "用平台专辑元数据写专辑/演唱者，并嵌入封面；不改歌词" })
      + menuBtn("sel_all", `全选${tabName}${rows ? "（" + rows + " 首）" : ""}`, { disabled: !rows })
      + menuBtn("sel_none", "取消全选", { disabled: !rows || noneT });
    box.innerHTML = html || '<span class="menu-empty">当前类目没有可用动作</span>';
    return;
  }

  if (S.view === "detail") {
    box.innerHTML = "";
    box.classList.add("hidden");
    if (body) body.classList.add("hidden");
    return;
  }

  const rowCount = viewAlbums().length;
  const noneA = nA === 0;
  const sub = S.filter || "all";
  if (sub === "none") {
    html = menuBtn("album_match", `匹配所选${nA ? "（" + nA + " 张）" : ""}`, { primary: true, disabled: noneA, title: "只建立平台专辑映射，不下载歌词；失败保持未匹配" })
      + menuBtn("album_download", `下载歌词${nA ? "（" + nA + " 张）" : ""}`, { disabled: noneA, title: "直接启动后台任务：先匹配平台专辑（元数据），再按整张专辑补歌词/补时间轴" })
      + menuBtn("sel_all", `全选未匹配${rowCount ? "（" + rowCount + " 张）" : ""}`, { disabled: !rowCount })
      + menuBtn("sel_none", "取消全选", { disabled: noneA });
  } else if (sub === "matched") {
    html = menuBtn("album_download", `下载歌词${nA ? "（" + nA + " 张）" : ""}`, { primary: true, disabled: noneA, title: "直接启动后台任务：按整张专辑补缺/补时间轴；已有且差异不大的歌词保留" })
      + menuBtn("album_verify", `核对歌词${nA ? "（" + nA + " 张）" : ""}`, { disabled: noneA, title: "只读核对，不改歌词" })
      + menuBtn("sel_all", `全选已匹配${rowCount ? "（" + rowCount + " 张）" : ""}`, { disabled: !rowCount })
      + menuBtn("sel_none", "取消全选", { disabled: noneA });
  } else {
    html = menuBtn("album_download", `下载歌词${nA ? "（" + nA + " 张）" : ""}`, { primary: true, disabled: noneA, title: "直接启动后台任务：未匹配先匹配平台专辑（元数据），已匹配按整张专辑补缺/补时间轴" })
      + menuBtn("album_plan", `整理所选${nA ? "（" + nA + " 张）" : ""}`, { disabled: noneA, title: "直接启动完整自动整理，不再逐张弹计划窗" })
      + menuBtn("album_verify", `核对歌词${nA ? "（" + nA + " 张）" : ""}`, { disabled: noneA, title: "只读核对，不改歌词" })
      + menuBtn("sel_all", `全选专辑${rowCount ? "（" + rowCount + " 张）" : ""}`, { disabled: !rowCount })
      + menuBtn("sel_none", "取消全选", { disabled: noneA });
  }
  html += menuBtn("album_tag", `刮削标签${nA ? "（" + nA + " 张）" : ""}`, { disabled: noneA, title: "用平台专辑元数据写专辑/演唱者标签并嵌入封面；不改歌词" });
  box.innerHTML = html;
}

/* 全选/取消全选只作用于当前列表，不再动全库 */
function selectCurrentList(on) {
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
  renderTree();
  renderMain();
}


function albumIssueTags(al) {
  const st = al.stats || {};
  const tags = [];
  if (st.instrumental) tags.push(`<span class="tag">纯音乐 ${st.instrumental}</span>`);
  if (st.missing) tags.push(`<span class="tag">缺歌词 ${st.missing}</span>`);
  if (st.encoding) tags.push(`<span class="tag">乱码 ${st.encoding}</span>`);
  if (st.no_timeline) tags.push(`<span class="tag">无轴 ${st.no_timeline}</span>`);
  if (st.timeline) tags.push(`<span class="tag warn">轴异常 ${st.timeline}</span>`);
  if (st.tag) tags.push(`<span class="tag warn">标签 ${st.tag}</span>`);
  if (st.verified) tags.push(`<span class="tag ${st.verify_bad ? "warn" : "ok"}">已核对 ${st.verified}/${st.tracks}${st.verify_bad ? " · 疑似 " + st.verify_bad : ""}</span>`);
  if (!tags.length) tags.push(`<span class="tag ok">歌词完好</span>`);
  return tags.join("");
}

function albumNameLine(al) {
  // 专辑名以平台查到的结果为准；与文件夹名不同时把文件夹名作为线索附注
  const norm = al.name_source && al.dir_name && al.dir_name !== al.name
    ? `<small class="muted" style="display:block;font-size:11px">文件夹名：${esc(al.dir_name)}${al.year ? " · " + al.year : ""}</small>`
    : "";
  return norm;
}

function albumStateTags(al) {
  // 专辑匹配状态徽标：自动/版本差异/待确认/未匹配 + 群星
  const out = [];
  const st = al.state || (al.name_source ? "auto" : "");
  if (al.manual) {
    out.push('<small class="tag ok" title="手动选定的版本">已选版本</small>');
    // 手动选过平台版本、且平台曲目数与本地确实不同，才提示差异
    if (al.tracks_total && al.stats && al.tracks_total !== al.stats.tracks) {
      out.push(`<small class="tag warn" title="平台曲目数与本地不同（缺或多）">版本差异 ${al.stats.tracks}/${al.tracks_total}</small>`);
    }
  } else if (st === "auto") {
    if (al.name_source) out.push(`<small class="tag ok" title="平台自动匹配">${esc(al.name_source)}</small>`);
  } else if (st === "auto_version") {
    // 扫描阶段不显示「版本差异」，避免整库一片黄；等用户在「选择版本」里确认后再提示
  } else if (st === "review") {
    const canConfirm = !!al.suggest && !!al.platform_id && !!al.name_source;
    const tip = canConfirm
      ? "有候选但还不放心：点「确认匹配」采用建议版本，或点「手动选版本」换一个"
      : "有候选但不放心，点「手动选版本」确认";
    out.push(`<small class="tag warn" title="${esc(tip)}">待确认${al.suggest ? "：" + esc(al.suggest) : ""}</small>`);
    // 一键确认只建立平台映射，不下载歌词；原始候选信息不全时仍走手动选版本。
    if (canConfirm) {
      out.push(`<button type="button" class="tag confirm" data-act="confirmalbum" data-album="${esc(al.id)}" title="采用建议版本「${esc(al.suggest)}」，只建立映射，不下载歌词">确认匹配</button>`);
    }
  } else {
    // 老数据可能只有平台映射、没有 state；有映射就按已匹配显示，别再打「未匹配」。
    if (al.name_source || al.platform_id) {
      out.push(`<small class="tag ok" title="已有平台映射">${esc(al.name_source || "已匹配")}</small>`);
    } else {
      out.push('<small class="tag warn" title="平台没有找到这张专辑，展示文件夹名">未匹配</small>');
    }
  }
  if (al.artist_kind === "various") {
    out.push('<small class="tag" title="专辑内艺人各不相同，统一归到「群星」">群星</small>');
  }
  return out.join("");
}
