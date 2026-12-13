
function updateSelInfo() {
  const n = S.selAlbums.size, m = S.selTracks.size;
  const parts = [];
  if (n) parts.push(tr("{n} 张专辑", { n }));
  if (m) parts.push(tr("{n} 首曲目", { n: m }));
  $("#selInfo").textContent = parts.length ? tr("已选 {items}", { items: parts.join(" / ") }) : tr("未选择");
  const dl = $("#btnAlbumDownload"), fx = $("#btnAlbumFix");
  if (dl) dl.textContent = n ? tr("匹配 {n} 张专辑", { n }) : tr("整专辑匹配歌词");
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
  const label = { perfect: tr("标记已处理"), instrumental: tr("标记纯音乐"), notbilingual: tr("标记不是双语"), clear: tr("取消标记") }[flag] || tr("标记");
  if (!ids.length) return toast(tr("先勾选曲目"), "err");
  try {
    // 批量标记必须跟单曲标记一样尊重「仅预检不写入」：后端 dry_run 缺省是实写，
    // 漏传时勾了预检也会真的写标记和占位歌词。
    const r = await api("/api/track/flag-batch", {
      method: "POST", body: JSON.stringify(withDryRun({ ids, flag, value }))
    });
    const msg = r.message_code
      ? trApiItem({ error_code: r.message_code, error_params: r.message_params, error: r.message })
      : (trServer(r.message) || tr("{action}完成", { action: label }));
    toast(msg, r.skipped && r.skipped.length ? "err" : "ok");
    if (Array.isArray(r.skipped) && r.skipped.length) showFlagSkipped(label, r.skipped);
    S.selTracks.clear();
    (r.tracks || []).forEach(patchLocalTrack);
    renderMain();
    refreshData();
  } catch (e) { toast(tr("{action}失败：{error}", { action: label, error: e.message }), "err"); }
}

/* 批量标记里没写进去的曲目：逐条给出结构化原因，避免只看到一句「跳过 N 首」。 */
function showFlagSkipped(label, rows) {
  const body = rows.slice(0, 100).map(s => `<tr><td>${esc(s.name || s.id || "")}</td><td>${esc(trApiItem({
    error_code: s.reason_code, error_params: s.reason_params, error: s.reason
  }))}</td></tr>`).join("");
  // 表格只列前 100 条，超出时在副标题里说清楚还剩多少，不要静默截断。
  const sub = tr("{label} · {n} 首", { label, n: rows.length }) +
    (rows.length > 100 ? " · " + trId("ui.batch.skip.more", "其余 {n} 条未显示", { n: rows.length - 100 }) : "");
  showModal(tr("跳过"), sub, `
    <div class="hint">${trId("ui.batch.skip.hint", "这些曲目没有写入标记，修正后可以重新勾选再操作。")}</div>
    <table><thead><tr><th>${tr("曲目")}</th><th>${trId("ui.batch.skip.reason", "原因")}</th></tr></thead><tbody>${body}</tbody></table>`);
}

async function markAlbums(ids, flag, value) {
  if (!ids.length) return toast(tr("先勾选专辑"), "err");
  const tids = [];
  for (const al of (S.lib.albums || []).filter(a => ids.includes(a.id))) {
    await ensureAlbumTracks(al.id);
    (al.tracks || []).forEach(t => tids.push(t.id));
  }
  if (!tids.length) return toast(tr("选中的专辑没有曲目"), "err");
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
  if (S.view === "detail" && S.currentAlbum) return renderDetail();
  $("#mainView").onclick = null;
  return renderGrid();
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
    $("#filterChips").innerHTML = `<div class="menu-row"><span class="menu-empty">${tr("目录模式 · 从左侧选文件夹，可整夹修改标签")}</span></div>`;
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
      renderTree();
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
    renderTree();
    try {
      renderMain();
      window.scrollTo({ top: 0, behavior: "smooth" });
    } catch (e) {
      toast(tr("列表加载失败：{error}", { error: e.message }), "err");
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
  const view = `<button data-act="view" data-album="${al.id}" title="${tr("打开专辑详情")}">${tr("查看专辑")}</button>`;
  if (!albumIsMatched(al)) {
    return view
      + `<button data-act="match" data-album="${al.id}" class="primary" title="${tr("只建立平台专辑映射，不下载歌词")}">${tr("匹配专辑")}</button>`
      + `<button data-act="dl" data-album="${al.id}" title="${tr("先选平台专辑（元数据），再进入歌词预览；确认后才写盘")}">${tr("下载歌词")}</button>`
      + `<button data-act="tag" data-album="${al.id}" title="${tr("写专辑/演唱者标签并嵌入封面；不改歌词")}">${tr("刮削标签")}</button>`;
  }
  return view
    + `<button data-act="dl" data-album="${al.id}" class="primary" title="${tr("按整张专辑生成补缺与差异预览，确认后才写盘")}">${tr("下载歌词")}</button>`
    + `<button data-act="verify" data-album="${al.id}" title="${tr("只读核对，不改歌词")}">${tr("核对")}</button>`
    + `<button data-act="tag" data-album="${al.id}" title="${tr("写专辑/演唱者标签并嵌入封面；不改歌词")}">${tr("刮削标签")}</button>`;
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
    title: tr("补歌词（{n} 首：缺歌词/无时间轴）", { n: ids.length }),
  });
  try {
    const job = await api("/api/auto", { method: "POST", body: JSON.stringify(body) });
    if (job && job.id) watchJob(job);
    return true;
  } catch (e) {
    // 已有下载任务在跑时后端返回 409：不算失败，提示用户稍后手动补。
    if (/已有.*任务|正在/.test(e.message || "")) {
      toast(tr("已有下载任务在进行；这批缺歌词/无时间轴曲目请用「下载歌词」按钮补"), "err");
    } else {
      toast(tr("自动补歌词失败：{error}", { error: (e.message || "") }), "err");
    }
    return false;
  }
}

async function batchFixSelected(kind) {
  const codes = selectedIssueCodes(kind);
  const dlIds = kind === "high" ? selectedDownloadTrackIds() : []; // 缺歌词/无时间轴都是 high
  if (!codes.length && !dlIds.length) {
    return toast(kind === "high" ? tr("所选曲目没有可修复的问题") : tr("所选曲目没有可修复的警告问题"), "err");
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
  if (!list.length) return toast(tr("先勾选专辑"), "err");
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
    let act = "verify", label = tr("核对歌词"), hint = tr("歌词完整，只读核对");
    if (!ui.matched) {
      act = wantDownload ? "download" : "match";
      label = wantDownload ? tr("下载歌词") : tr("匹配这张");
      hint = wantDownload ? tr("先选平台专辑（元数据），再进入歌词预览") : tr("只建立平台身份");
    } else if (ui.missing) {
      act = "preview"; label = wantDownload ? tr("下载歌词") : tr("预览补缺 {n} 首", { n: ui.missing }); hint = tr("缺 {n} 首", { n: ui.missing });
    } else if (ui.fixable > 0 || (ui.fixable < 0 && ui.issues > 0)) {
      act = wantDownload ? "preview" : "fix";
      label = wantDownload ? tr("下载歌词") : (ui.fixable > 0 ? tr("修复 {n} 首", { n: ui.fixable }) : tr("本地问题 {n} 处", { n: ui.issues }));
      hint = tr("{n} 处本地问题", { n: ui.issues });
    } else if (ui.diff) {
      act = "preview"; label = wantDownload ? tr("下载歌词") : tr("预览对比"); hint = tr("平台曲目数与本地不同");
    } else if (wantDownload) {
      act = "preview"; label = tr("下载歌词"); hint = tr("按整张专辑预览，已有且差异不大的歌词保留");
    }
    return `<div class="job-row" style="align-items:flex-start;gap:12px">
      <div style="flex:1;min-width:0">
        <div class="jr-title" style="white-space:normal;font-weight:600">${esc(al.name || al.dir_name || tr("未命名专辑"))}</div>
        <div class="jr-stage" style="white-space:normal;color:var(--muted)">${esc(al.artist || "")} · ${tr("{n} 首", { n: ui.tracks })} · ${esc(hint)}</div>
      </div>
      <button class="btn small ghost" data-plan-act="${act}" data-plan-id="${al.id}">${label}</button>
    </div>`;
  }).join("");
  showModal(wantDownload ? tr("下载所选专辑歌词") : (overwrite ? tr("重新整理所选专辑") : tr("整理所选专辑")),
    wantDownload ? tr("逐张进入歌词预览；未匹配先选平台专辑，确认后才写盘") : tr("先看计划，再逐张处理；这里不会一次写盘"), `
    <div class="hint" style="margin-bottom:10px">${tr("共 {n} 张。点每张专辑的按钮进入对应的预览或修复；写盘仍然要再确认。", { n: list.length })}</div>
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
    box.innerHTML = `<span class="menu-empty">${tr("只读访客：可以浏览、搜索、试听和查看歌词；整理/修复/写入操作仅管理员可用")}</span>`;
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
    html = menuBtn("dir_edittags", tr("快速修改标签{state}", { state: chosen ? tr("（选中 {n} 首）", { n: chosen }) : tr("（先勾选曲目）") }), { primary: true, disabled: !chosen, title: tr("只对右侧勾选的曲目写专辑名 / 专辑艺人 / 演唱者标签，可选统一替换专辑封面；不走专辑匹配分组") })
      + menuBtn("sel_all", tr("全选（{n} 首）", { n: rows }), { disabled: !rows })
      + menuBtn("sel_none", tr("取消全选"), { disabled: !rows || !nT });
    box.innerHTML = html;
    return;
  }
  if (S.view === "tracks" && S.statKind) {
    const kind = S.statKind;
    const rows = statRows(kind).length;
    const noneT = nT === 0;
    const tabName = { missing: tr("缺歌词"), bad: tr("严重"), warn: tr("警告"), ok: tr("正常"), info: tr("提醒") }[kind] || tr("曲目");
    const sufT = nT ? tr("（{n} 首）", { n: nT }) : "";
    if (kind === "missing") {
      html = menuBtn("track_download", tr("下载歌词") + sufT, { primary: true, disabled: noneT, title: tr("按曲目所属专辑分组；未匹配先选平台专辑（元数据），已匹配按整张专辑生成补缺预览") });
    } else if (kind === "bad") {
      html = menuBtn("track_quick_severe", tr("修复所选（仅严重）") + sufT, { primary: true, disabled: noneT, title: tr("本地可修的严重问题（编码乱码等）就地修；缺歌词/无时间轴自动联网补歌词（自动匹配专辑，不弹确认）") });
    } else if (kind === "warn") {
      html = menuBtn("track_quick_warn", tr("修复所选（仅警告）") + sufT, { primary: true, disabled: noneT, title: tr("只修复警告类问题（双语未整理、抬头缺失、标签不符等），不碰严重类") })
        + menuBtn("track_mark", tr("跳过并锁定") + sufT, { disabled: noneT, title: tr("歌词保持不变，之后不再反复处理这些曲目") });
    } else if (kind === "ok" || kind === "info") {
      html = menuBtn("track_verify", tr("核对所选") + sufT, { primary: true, disabled: noneT, title: tr("只读核对：把本地歌词和平台歌词比一遍，不改文件") });
    }
    html += menuBtn("track_tag", tr("刮削标签") + sufT, { disabled: noneT, title: tr("用平台专辑元数据写专辑/演唱者，并嵌入封面；不改歌词") })
      + menuBtn("sel_all", tr("全选{tab}{n}", { tab: tabName, n: rows ? tr("（{n} 首）", { n: rows }) : "" }), { disabled: !rows })
      + menuBtn("sel_none", tr("取消全选"), { disabled: !rows || noneT });
    box.innerHTML = html || `<span class="menu-empty">${tr("当前类目没有可用动作")}</span>`;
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
  const sufA = nA ? tr("（{n} 张）", { n: nA }) : "";
  const sufRow = rowCount ? tr("（{n} 张）", { n: rowCount }) : "";
  if (sub === "none") {
    html = menuBtn("album_match", tr("匹配所选") + sufA, { primary: true, disabled: noneA, title: tr("只建立平台专辑映射，不下载歌词；失败保持未匹配") })
      + menuBtn("album_download", tr("下载歌词") + sufA, { disabled: noneA, title: tr("直接启动后台任务：先匹配平台专辑（元数据），再按整张专辑补歌词/补时间轴") })
      + menuBtn("sel_all", tr("全选未匹配") + sufRow, { disabled: !rowCount })
      + menuBtn("sel_none", tr("取消全选"), { disabled: noneA });
  } else if (sub === "matched") {
    html = menuBtn("album_download", tr("下载歌词") + sufA, { primary: true, disabled: noneA, title: tr("直接启动后台任务：按整张专辑补缺/补时间轴；已有且差异不大的歌词保留") })
      + menuBtn("album_verify", tr("核对歌词") + sufA, { disabled: noneA, title: tr("只读核对，不改歌词") })
      + menuBtn("sel_all", tr("全选已匹配") + sufRow, { disabled: !rowCount })
      + menuBtn("sel_none", tr("取消全选"), { disabled: noneA });
  } else {
    html = menuBtn("album_download", tr("下载歌词") + sufA, { primary: true, disabled: noneA, title: tr("直接启动后台任务：未匹配先匹配平台专辑（元数据），已匹配按整张专辑补缺/补时间轴") })
      + menuBtn("album_plan", tr("整理所选") + sufA, { disabled: noneA, title: tr("直接启动完整自动整理，不再逐张弹计划窗") })
      + menuBtn("album_verify", tr("核对歌词") + sufA, { disabled: noneA, title: tr("只读核对，不改歌词") })
      + menuBtn("sel_all", tr("全选专辑") + sufRow, { disabled: !rowCount })
      + menuBtn("sel_none", tr("取消全选"), { disabled: noneA });
  }
  html += menuBtn("album_tag", tr("刮削标签") + sufA, { disabled: noneA, title: tr("用平台专辑元数据写专辑/演唱者标签并嵌入封面；不改歌词") });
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
  if (st.instrumental) tags.push(`<span class="tag">${tr("纯音乐 {n}", { n: st.instrumental })}</span>`);
  if (st.missing) tags.push(`<span class="tag">${tr("缺歌词 {n}", { n: st.missing })}</span>`);
  if (st.encoding) tags.push(`<span class="tag">${tr("乱码 {n}", { n: st.encoding })}</span>`);
  if (st.no_timeline) tags.push(`<span class="tag">${tr("无轴 {n}", { n: st.no_timeline })}</span>`);
  if (st.timeline) tags.push(`<span class="tag warn">${tr("轴异常 {n}", { n: st.timeline })}</span>`);
  if (st.tag) tags.push(`<span class="tag warn">${tr("标签 {n}", { n: st.tag })}</span>`);
  if (st.verified) tags.push(`<span class="tag ${st.verify_bad ? "warn" : "ok"}">${tr("已核对 {done}/{total}", { done: st.verified, total: st.tracks })}${st.verify_bad ? tr(" · 疑似 {n}", { n: st.verify_bad }) : ""}</span>`);
  if (!tags.length) tags.push(`<span class="tag ok">${tr("歌词完好")}</span>`);
  return tags.join("");
}

function albumNameLine(al) {
  // 专辑名以平台查到的结果为准；与文件夹名不同时把文件夹名作为线索附注
  const norm = al.name_source && al.dir_name && al.dir_name !== al.name
    ? `<small class="muted" style="display:block;font-size:11px">${tr("文件夹名：{name}", { name: esc(al.dir_name) })}${al.year ? " · " + al.year : ""}</small>`
    : "";
  return norm;
}

function albumStateTags(al) {
  // 专辑匹配状态徽标：自动/版本差异/待确认/未匹配 + 群星
  const out = [];
  const st = al.state || (al.name_source ? "auto" : "");
  if (al.manual) {
    out.push(`<small class="tag ok" title="${tr("手动选定的版本")}">${tr("已选版本")}</small>`);
    // 手动选过平台版本、且平台曲目数与本地确实不同，才提示差异
    if (al.tracks_total && al.stats && al.tracks_total !== al.stats.tracks) {
      out.push(`<small class="tag warn" title="${tr("平台曲目数与本地不同（缺或多）")}">${tr("版本差异 {local}/{platform}", { local: al.stats.tracks, platform: al.tracks_total })}</small>`);
    }
  } else if (st === "auto") {
    if (al.name_source) out.push(`<small class="tag ok" title="${tr("平台自动匹配")}">${esc(al.name_source)}</small>`);
  } else if (st === "auto_version") {
    // 扫描阶段不显示「版本差异」，避免整库一片黄；等用户在「选择版本」里确认后再提示
  } else if (st === "review") {
    const canConfirm = !!al.suggest && !!al.platform_id && !!al.name_source;
    const tip = canConfirm
      ? tr("有候选但还不放心：点「确认匹配」采用建议版本，或点「手动选版本」换一个")
      : tr("有候选但不放心，点「手动选版本」确认");
    out.push(`<small class="tag warn" title="${esc(tip)}">${tr("待确认")}${al.suggest ? tr("：{name}", { name: esc(al.suggest) }) : ""}</small>`);
    // 一键确认只建立平台映射，不下载歌词；原始候选信息不全时仍走手动选版本。
    if (canConfirm) {
      out.push(`<button type="button" class="tag confirm" data-act="confirmalbum" data-album="${esc(al.id)}" title="${tr("采用建议版本「{name}」，只建立映射，不下载歌词", { name: esc(al.suggest) })}">${tr("确认匹配")}</button>`);
    }
  } else {
    // 老数据可能只有平台映射、没有 state；有映射就按已匹配显示，别再打「未匹配」。
    if (al.name_source || al.platform_id) {
      out.push(`<small class="tag ok" title="${tr("已有平台映射")}">${esc(al.name_source || tr("已匹配"))}</small>`);
    } else {
      out.push(`<small class="tag warn" title="${tr("平台没有找到这张专辑，展示文件夹名")}">${tr("未匹配")}</small>`);
    }
  }
  if (al.artist_kind === "various") {
    out.push(`<small class="tag" title="${tr("专辑内艺人各不相同，统一归到「群星」")}">${tr("群星")}</small>`);
  }
  return out.join("");
}
