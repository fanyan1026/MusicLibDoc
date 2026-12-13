(function (MLD) {
const S = MLD.state;
const { $$, $ } = MLD.dom;
const { esc, api, STAT_PAGE_SIZE } = MLD.core;
const { tr } = MLD.i18n;

/* ---------------- 数据加载 ---------------- */
async function loadConfig() {
  S.config = await MLD.net.api("/api/config");
}


async function loadStatus() {
  const d = await MLD.net.api("/api/status");
  S.stats = d.stats || {};
  // 状态接口不再返回 config；需要配置时显式读 /api/config（loadConfig）。
  renderStats();
  MLD.jobs.renderJobList(d.running, d.queued);
  // 刷新页面后要从 status 快照里恢复进行中的任务：d.job 只是当前选中项，
  // 真正跑着的任务在 d.running 列表里，漏掉它会导致进度条不再自动跟进。
  // 去重后逐个恢复：刷新时可能有多个任务并发（扫描 + 候选检索等），
  // 以前只跟随一个，其余任务虽在后台正常完成，但进度条和完成提示都看不到。
  const seen = new Set();
  const live = [d.job, ...(d.running || []), ...(d.queued || [])]
    .filter(j => {
      if (!j || !j.id || !["running", "cancelling", "queued"].includes(j.status)) return false;
      if (seen.has(j.id)) return false;   // d.job 可能与 running 里的项重复
      seen.add(j.id);
      return true;
    });
  if (live.length) {
    $("#jobbar").classList.remove("hidden");
    $("#jobbarSlot").classList.remove("hidden");
    // 优先展示正在运行的那个；watchJob 内部用 S.jobWatchers 支持多个并存。
    // 显式算排序权重：正在跑（running/cancelling）排前面，排队任务排后面。
    // 以前用两个布尔表达式相减，结果对但读起来像笔误。
    const rank = j => (["running", "cancelling"].includes(j.status) ? 0 : 1);
    const ordered = [...live].sort((a, b) => rank(a) - rank(b));
    ordered.forEach(j => MLD.jobs.watchJob(j, true));
  }
}

async function loadLibrary() {
  // 首屏只要专辑清单（skeleton=1）：曲目明细等统计页/目录树真正需要时再按需拉一次。
  // 以前这里先 await loadTracks() 再拉骨架，万级曲库首屏等于传两份全量 JSON，
  // skeleton 省下的那部分又在 /api/tracks 上传了一遍。
  const d = await MLD.net.api("/api/library?skeleton=1");
  S.lib = d;
  S.libVersion = (S.libVersion || 0) + 1;
  // 骨架换了 = 库里的数据变了：把曲目全量标记为过期，下一次需要时重新拉。
  // 故意保留 S.tracks 里的旧数据，避免正读它的视图瞬间拿到空表显示“0 首”。
  S.tracksReady = false;
  S.tracksError = "";
  if (S.artistFilter && !(S.lib.artists || []).some(a => a.id === S.artistFilter)) {
    S.artistFilter = "";
  }
  if (S.lastScopeArtist && !(S.lib.artists || []).some(a => a.id === S.lastScopeArtist)) {
    S.lastScopeArtist = "";
  }
  MLD.tree.renderTree();
  MLD.main.renderMain();
}

/* 曲目明细按需补拉。
   首屏的专辑骨架不带 tracks，打开专辑/批量操作时按 id 补这一张；
   已经拉过的直接返回，避免来回请求。 */
async function ensureAlbumTracks(id) {
  const al = (S.lib.albums || []).find(a => a.id === id);
  if (!al) return null;
  if (Array.isArray(al.tracks)) return al;
  try {
    const r = await MLD.net.api("/api/library/album?id=" + encodeURIComponent(id));
    if (r && r.album) {
      al.tracks = r.album.tracks || [];
      if (r.album.stats) al.stats = r.album.stats;
      if (r.album.track_ids) al.track_ids = r.album.track_ids;
    }
  } catch (e) {
    // 不要写成空数组：Array.isArray 为真会让这张专辑永远显示 0 首、不再重试。
    al.tracks = undefined;
    al.tracksError = e && e.message ? e.message : tr("读取曲目失败");
  }
  return al;
}

/* ---------------- 曲目全量（/api/tracks）按需加载 ----------------
   /api/tracks 在万级曲库下是 MB 级响应（每首带 issues/extra/路径）。首屏只拉专辑骨架，
   真正要用的时候再拉：统计/警告列表、目录树、按歌名搜索；专辑详情走 ensureAlbumTracks
   的单张补拉，不需要它。并发调用共用同一次请求，拉完统一通知等着的视图重绘。 */
let _tracksPromise = null;
const _tracksWaiters = [];

function onTracksReady(fn) { _tracksWaiters.push(fn); }

function notifyTracksReady() {
  const waiters = _tracksWaiters.splice(0);
  waiters.forEach(fn => { try { fn(); } catch (e) { console.error(e); } });
}

function ensureTracks() {
  if (S.tracksReady) return Promise.resolve(S.tracks);
  if (_tracksPromise) return _tracksPromise;
  _tracksPromise = MLD.net.api("/api/tracks").then(d => {
    const map = {};
    (d.tracks || []).forEach(t => { map[t.id] = t; });
    // 整表替换而不是先清空：扫描/修复刚结束时页面若正在读 S.tracks，清空窗口会得到“0 首”
    S.tracks = map;
    S.tracksReady = true;
    S.tracksError = "";
    S.tracksVersion = (S.tracksVersion || 0) + 1;   // 目录树等按曲目版本做的缓存据此失效
    return S.tracks;
  }).catch(e => {
    S.tracksError = (e && e.message) || tr("读取曲目失败");
    throw e;
  }).finally(() => {
    _tracksPromise = null;
    notifyTracksReady();
  });
  return _tracksPromise;
}

/* 视图先画好占位再调用；返回 true 表示占位已经接管这块区域，调用方直接 return。 */
function tracksPending(el, rerender) {
  if (S.tracksReady) return false;
  if (S.tracksError && !_tracksPromise) {
    el.innerHTML = `<div class="empty" style="padding:40px 20px">${tr("读取曲目失败：{why}", { why: esc(S.tracksError) })}<br><button class="btn small ghost" data-tracks-retry>${tr("重试")}</button></div>`;
    el.onclick = e => { if (e.target.closest("[data-tracks-retry]")) { S.tracksError = ""; rerender(); } };
    return true;
  }
  el.innerHTML = `<div class="empty" style="padding:40px 20px">${tr("正在加载曲目数据…")}<br><span class="hint muted" style="font-size:12px">${tr("首屏只加载专辑清单，曲目明细按需加载")}</span></div>`;
  onTracksReady(rerender);
  ensureTracks().catch(() => {});
  return true;
}

async function loadTracks() {
  // 强制重拉（保留给需要“一定拿到最新”的调用点）
  S.tracksReady = false;
  S.tracksError = "";
  return ensureTracks();
}

/* ---------------- 顶栏 ---------------- */
function renderStats() {
  const st = S.stats || {};
  const items = [
    ["all", tr("曲目"), st.tracks || 0],
    ["missing", tr("缺少歌词"), st.missing || 0],
    ["bad", tr("严重问题"), st.bad || 0],
    ["warn", tr("警告提醒"), (st.warn || 0) + (st.info || 0)],
    ["ok", tr("正常"), st.ok || 0],
  ];
  $("#stats").innerHTML = items.map(([k, label, v]) =>
    `<button type="button" class="stat clickable" data-stat="${k}">${label}<b>${v}</b></button>`).join("") +
    (st.updated ? `<div class="stat">${tr("上次扫描")}<b>${new Date(st.updated * 1000).toLocaleString()}</b></div>` : "");
}

/* 顶栏统计数字直达：列出该状态的全部曲目，可点进专辑。
   数据取 /api/tracks 的原始曲目（带 lrc_path / instrumental），口径与后端 computeStats 一致；
   之前用专辑视图里的精简字段，和顶部数字会对不上（缺歌词把纯音乐算进去、严重/警告为空）。
   2.0.13：类目统一在主页内显示列表，不再一部分弹窗、一部分直接切专辑列表。 */
const STAT_LABEL = { all: tr("全部曲目"), missing: tr("缺少歌词"), bad: tr("严重问题"), warn: tr("警告提醒"), ok: tr("正常") };

function hasInfoIssue(t) {
  return (t.issues || []).some(i => i.level === "info");
}

/* 曲目 id → 专辑 的映射：要遍历所有专辑的 track_ids，翻页时会重复构建。
   按「库版本 + 艺术家范围」缓存这份映射，翻页只重跑过滤，不再每次重建。
   （info 只是后端的低级别提醒，顶栏早已并入“警告提醒”，这里不再单列一类。） */
let _statAlbumCache = null;

function statAlbumIndex() {
  const key = (S.libVersion || 0) + "|" + (S.artistFilter || "");
  if (_statAlbumCache && _statAlbumCache.key === key) return _statAlbumCache;
  const albums = S.artistFilter
    ? (S.lib.albums || []).filter(al => al.artist_id === S.artistFilter)
    : (S.lib.albums || []);
  const albumIDs = new Set(albums.map(al => al.id));
  const albumOf = {};
  albums.forEach(al => (al.track_ids || []).forEach(tid => { albumOf[tid] = al; }));
  _statAlbumCache = { key, albumIDs, albumOf };
  return _statAlbumCache;
}

function statRows(kind) {
  const idx = statAlbumIndex();
  const all = Object.values(S.tracks || {});
  return all.filter(t => {
    if (S.artistFilter && !idx.albumIDs.has(t.album_id)) return false;
    const inst = !!t.instrumental || !!(t.manual && t.manual.instrumental);
    if (kind === "missing") return !t.lrc_path && !inst;
    if (kind === "warn") {
      const st = t.status || "";
      return st === "warn" || (st === "ok" && hasInfoIssue(t));
    }
    if (kind === "ok") return (t.status || "") === "ok" && !hasInfoIssue(t);
    return (t.status || "") === kind;
  }).map(t => ({ t, al: idx.albumOf[t.id] || null }));
}

async function openStatTracks(kind) {
  // info 是后端的低级别提醒，顶栏早已并入“警告提醒”；旧入口若还传 info 统一归到 warn，
  // 否则 S.filter 会落到 renderMain 里没有对应分支的取值。
  if (kind === "info") kind = "warn";
  // 扫描/修复刚结束时可能正有一轮数据在拉取，等它完成再取快照，避免点开是 0 首
  if (MLD.shared.refreshPromise) { try { await MLD.shared.refreshPromise; } catch (e) {} }
  if (kind === "all") {
    S.filter = "all"; S.view = "albums"; S.currentAlbum = null; S.statKind = null;
    S.selTracks.clear();
    MLD.main.renderMain();
    return;
  }
  if (S.statKind !== kind) S.selTracks.clear();
  S.statKind = kind;
  S.filter = kind;
  S.view = "tracks";       // 统一入口：所有状态类目都在主页里显示曲目列表
  S.currentAlbum = null;
  S.statPage = 1;          // 警告/提醒合并后可能很多，分页渲染，避免一次卡死
  MLD.main.renderMain();
  window.scrollTo({ top: 0, behavior: "smooth" });
}

function statRowHtml(t, al, opts) {
  // 没归入专辑的曲目名做成普通文本：以前是 data-open="" 的空链接，点了没反应像坏链接。
  // 目录模式下也一律不可点（跳到专辑要切浏览模式，容易把用户甩出当前视图）。
  const linkable = !(opts && opts.link === false) && !!(al && al.id);
  const st = ({ bad: tr("严重问题"), warn: tr("警告"), ok: hasInfoIssue(t) ? tr("提醒") : tr("正常") })[t.status] || (t.status || "");
  const iss = (t.issues || []).filter((i, idx, arr) => {
    const key = (i.label || i.code || "");
    return arr.findIndex(x => (x.label || x.code || "") === key) === idx;
  });
  return `<div class="stat-row">
    <div class="sr-check"><input type="checkbox" data-tk="${esc(t.id)}" ${S.selTracks.has(t.id) ? "checked" : ""} aria-label="${tr("选择 {name}", { name: esc(t.name) })}"></div>
    <div class="sr-main">
      ${linkable ? `<a href="javascript:void(0)" data-open="${esc(al.id)}" class="sr-name">${esc(t.name)}</a>`
        : `<span class="sr-name">${esc(t.name)}</span>`}
      <div class="sr-sub">${t.duration ? Number(t.duration).toFixed(0) + "s · " : ""}${esc(t.title || "")}</div>
      <div class="sr-sub">${al ? esc(al.name) + " · " + esc(al.artist || "") : tr("未归入专辑")}${t.perfect ? ` · <span style="color:var(--lime)">${tr("已处理")}</span>` : ""}${t.instrumental ? tr(" · 纯音乐") : ""}${t.lyric_review ? ` · <span style="color:var(--amber)" title="${esc(t.lyric_review)}">${tr("待确认")}</span>` : ""}</div>
    </div>
    <div class="sr-mid">
      <span class="sr-status"><span class="status-dot ${esc(t.status)}"></span>${esc(st)}</span>
      <div class="sr-issues">${iss.length ? iss.map(i =>
        `<span class="issue sr-issue ${i.level === "high" ? "bad" : ""}" title="${esc(i.detail)}">${esc(i.label || i.code)}</span>`).join("") :
        '<span class="muted" style="font-size:12px">—</span>'}</div>
    </div>
    <div class="sr-tools" data-tools-for="${esc(t.id)}">${trackToolsHtml(t)}</div>
  </div>`;
}

function trackToolsHtml(t) {
  return MLD.detail.trackActionButtons(t, "data-ttool", { showAlbum: true });
}

/* 曲目行的动作按钮分发：统计页和目录页共用一份。
   以前两处各写一遍 14 个分支，新增动作只改一处就会在另一个视图里静默失效。 */
function handleTrackTool(act, id, el) {
  const t = S.tracks[id];
  if (act === "cand") return MLD.ui.openCandidates(id);
  if (act === "fix") return MLD.actions.fixTrackCode(id, el.getAttribute("data-code"));
  if (act === "renaudio") return MLD.actions.renameAudioTrack(id);
  if (act === "inst") return MLD.actions.flagTrack(id, "instrumental", !(t && t.manual && t.manual.instrumental));
  if (act === "perf") return MLD.actions.flagTrack(id, "perfect", !(t && t.perfect));
  if (act === "tag") return MLD.actions.scrapeTrackTags(id);
  if (act === "meta") return MLD.ui.openTrackMetaEditor(t || MLD.actions.trackById(id), null);
  if (act === "nb") return MLD.actions.flagTrack(id, "notbilingual", true);
  if (act === "unnb") return MLD.actions.flagTrack(id, "notbilingual", false);
  if (act === "inwrite") return MLD.actions.inlineWrite(id);
  if (act === "inexport") return MLD.actions.inlineExport(id);
  if (act === "preview") return MLD.ui.previewTrack(id);
  if (act === "edit") return MLD.ui.openEditor(id);
  if (act === "play") return MLD.ui.playTrack(id);
  if (act === "album" && t && t.album_id) return MLD.detail.openAlbum(t.album_id);
  return undefined;
}

function renderTrackResults() {
  // 曲目全量按需加载：还没拉过就先画占位并触发一次请求，拉完重绘；
  // 失败时给“重试”，不要把空表当成真的“0 首”。
  if (tracksPending($("#mainView"), () => MLD.main.renderMain())) { MLD.detail.setPager(""); return; }
  const kind = S.statKind || "warn";
  const label = STAT_LABEL[kind] || kind;
  const rows = statRows(kind);
  const pg = MLD.detail.pageMeta(rows.length, S.statPage, STAT_PAGE_SIZE);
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
  MLD.detail.setPager(rows.length ? MLD.detail.pagerHtml(pg.page, pg.pages, rows.length, tr("首"), "spage") : "");
  $$("#mainView [data-tk]").forEach(box => box.addEventListener("change", () => {
    const tid = box.getAttribute("data-tk");
    if (box.checked) S.selTracks.add(tid); else S.selTracks.delete(tid);
    MLD.main.updateSelInfo();
    MLD.main.renderToolActions();
  }));
  const view = $("#mainView");
  view.onclick = e => {
    const open = e.target.closest("[data-open]");
    if (open) {
      const id = open.getAttribute("data-open");
      if (id) MLD.detail.openAlbum(id);
      return;
    }
    if (e.target.closest("[data-clear-artist]")) {
      S.artistFilter = "";
      S.lastScopeArtist = "";
      S.statKind = null;
      S.filter = "all";
      S.view = "albums";
      S.currentAlbum = null;
      MLD.tree.renderTree();
      MLD.main.renderMain();
      return;
    }
    if (e.target.closest("[data-back]")) {
      S.statKind = null; S.filter = "all"; S.view = "albums"; S.currentAlbum = null;
      MLD.main.renderMain();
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
      MLD.main.renderMain();
      window.scrollTo({ top: 0, behavior: "smooth" });
      return;
    }
  };
}

/* 目录视图的主视图：列出该目录（含子目录）下的曲目，共享 statRowHtml 的逐首操作 */
function renderDirTracks() {
  const dir = S.dirFilter;
  // 目录模式未选目录：显示引导，保持曲目列表视图，绝不回落到专辑网格。
  if (!dir) {
    $("#mainView").innerHTML = `<div class="empty" style="padding:48px 20px">
      <div style="font-size:16px;margin-bottom:8px">${tr("目录浏览模式")}</div>
      <div style="font-size:12.5px;line-height:1.8">${tr("从左侧目录树点一个文件夹，这里就会列出该文件夹（含子目录）的所有曲目。")}<br>${tr("此模式按文件真实路径取歌，不受专辑匹配分组影响。")}</div>
    </div>`;
    MLD.detail.setPager("");
    return;
  }
  // 目录树的曲目来自 /api/tracks，同样按需加载：占位期间不显示“这个目录下没有曲目”。
  if (tracksPending($("#mainView"), () => MLD.main.renderMain())) { MLD.detail.setPager(""); return; }
  const kwDir = S.dirSearch.trim().toLowerCase();
  const allDirRows = MLD.tree.tracksInDir(dir);
  // 右侧搜索框：按歌名 / 演唱者过滤当前目录（含子目录）的曲目，不影响左侧树和勾选。
  const rows = !kwDir ? allDirRows : allDirRows.filter(t =>
    (t.name || "").toLowerCase().includes(kwDir)
    || (t.title || "").toLowerCase().includes(kwDir)
    || (t.artist || "").toLowerCase().includes(kwDir)
    || (t.artist_main || "").toLowerCase().includes(kwDir));
  const pg = MLD.detail.pageMeta(rows.length, S.statPage, STAT_PAGE_SIZE);
  S.statPage = pg.page;
  const shown = rows.slice(pg.start, pg.end);
  const folderName = MLD.tree.coreNormPath(dir).split("/").filter(Boolean).pop() || dir;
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
      ${rows.length ? `<div class="stat-list" id="statList">${shown.map(t => statRowHtml(t, MLD.tree.albumOfTrack(t), { link: false })).join("")}</div>` : `<div class="empty">${kwDir ? tr("没有匹配的歌名 / 演唱者") : tr("这个目录下没有曲目")}</div>`}
    </div>`;
  MLD.detail.setPager(rows.length ? MLD.detail.pagerHtml(pg.page, pg.pages, rows.length, tr("首"), "spage") : "");
  $$("#mainView [data-tk]").forEach(box => box.addEventListener("change", () => {
    const tid = box.getAttribute("data-tk");
    if (box.checked) S.selTracks.add(tid); else S.selTracks.delete(tid);
    MLD.main.updateSelInfo();
    MLD.main.renderToolActions();
  }));
  const view = $("#mainView");
  view.onclick = e => {
    if (e.target.closest("[data-dir-back]")) {
      // 返回目录树引导页，仍留在目录模式（不跨到专辑模式）。
      S.dirFilter = "";
      MLD.main.renderMain();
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

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.library。 */
MLD.library = MLD.library || {};
Object.assign(MLD.library, {
  loadConfig, loadStatus, loadLibrary, ensureAlbumTracks,
  onTracksReady, notifyTracksReady, ensureTracks, loadTracks,
  renderStats, openStatTracks, renderTrackResults, renderDirTracks,
  hasInfoIssue, statRows,
  handleTrackTool,
});
})(window.MLD = window.MLD || {});
