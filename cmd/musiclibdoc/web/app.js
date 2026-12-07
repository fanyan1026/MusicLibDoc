/* 乐库医生 MusicLibDoc 前端 */
const $ = (s, r) => (r || document).querySelector(s);
const $$ = (s, r) => Array.from((r || document).querySelectorAll(s));

const S = {
  config: { music_dirs: [], providers: {}, min_match_score: 65 },
  lib: { artists: [], albums: [], orphan_count: 0 },
  tracks: {},
  jobId: null,
  jobKind: "",
  job: null,
  jobDetailOpen: false,
  pollTimer: null,
  jobWatchers: [],   // 支持多个任务同时被跟随，避免后来提交的任务把前一个弹窗的回调顶掉
  player: null,
  selAlbums: new Set(),
  selArtists: new Set(),
  selTracks: new Set(),
  openArtists: new Set(),
  sideTab: "album",          // album | dir，两种互不干扰的浏览模式
  // 每种模式各自保存一套完整状态：切换时 saveMode 快照、restoreMode 还原，互不干扰。
  // 之前所有模式共用 S 顶层字段、切 tab 硬重置一堆字段，导致串台（切回专辑还是曲目视图）。
  modes: {
    album: null,             // 首次进入时用 defaultsForMode 初始化
    dir: null,
  },
  dirCollapsed: new Set(),   // 目录视图里「用户手动折叠」的节点；默认全展开，扫描出新节点也展开
  dirFilter: "",             // 目录视图选中的目录路径，主视图只列这个目录（含子目录）的曲目
  view: "albums",          // albums | detail | tracks | dirtracks
  currentAlbum: null,
  filter: "all",           // all / none / review / matched / missing / bad / warn
  artistFilter: "",        // 左树点「专辑艺术家」后，主视图只列该艺术家的专辑
  lastScopeArtist: "",     // 最近一次选中的艺术家；仅内部记忆，不再用于残留「范围」行
  statKind: null,
  statPage: 1,
  search: "",
  treeSearch: "",
  dirSearch: "",          // 目录模式右侧搜索框：只过滤右侧曲目列表，与专辑模式 S.search 互不影响
  gridPage: 1,             // 专辑卡片分页：一页 24 张，避免几千张专辑拖垮页面
  stats: {},
  viewer: false,           // 飞牛网关普通用户：只读访客，隐藏写操作
};

/* ---------------- 浏览模式：专辑模式 / 目录模式各自独立，切换互不干扰 ----------------
 * 需要隔离的状态：主视图(mode/view)、选中项、展开项、筛选、分页、搜索词。
 * saveMode 把当前这些字段打包进 S.modes[tab]；restoreMode 从目标模式还原。
 * 这样在目录模式选了目录/勾了歌，切到专辑模式做别的事，再切回来原样恢复。
 */
const MODE_STATE_KEYS = [
  "view", "dirFilter", "currentAlbum", "statKind", "filter", "artistFilter",
  "lastScopeArtist", "gridPage", "statPage", "search", "treeSearch", "dirSearch",
];
const MODE_SET_KEYS = ["selTracks", "selAlbums", "selArtists", "openArtists", "dirCollapsed"];

function defaultsForMode(tab) {
  const base = {
    view: tab === "dir" ? "dirtracks" : "albums",
    dirFilter: "", currentAlbum: null, statKind: null, filter: "all",
    artistFilter: "", lastScopeArtist: "", gridPage: 1, statPage: 1,
    search: "", treeSearch: "", dirSearch: "",
    selTracks: new Set(), selAlbums: new Set(), selArtists: new Set(),
    openArtists: new Set(), dirCollapsed: new Set(),
  };
  return base;
}

function saveMode(tab) {
  const snap = {};
  MODE_STATE_KEYS.forEach(k => { snap[k] = S[k]; });
  MODE_SET_KEYS.forEach(k => { snap[k] = new Set(S[k]); });
  S.modes[tab] = snap;
}

function restoreMode(tab) {
  const snap = S.modes[tab] || defaultsForMode(tab);
  MODE_STATE_KEYS.forEach(k => { S[k] = snap[k]; });
  MODE_SET_KEYS.forEach(k => { S[k] = new Set(snap[k]); });
  S.sideTab = tab;
  // 目录模式永远是曲目列表视图；专辑模式若残留 dirtracks 则归位到专辑网格。
  if (tab === "dir") S.view = "dirtracks";
  else if (S.view === "dirtracks") S.view = "albums";
}

const GRID_PAGE_SIZE = 24;
const STAT_PAGE_SIZE = 30;

/* ---------------- 液态玻璃外观：自动 / 跟随系统 / 浅色 / 深色 ---------------- */
const THEME_KEY = "ld_theme";
const THEME_CHOICES = { auto: "自动", system: "跟随系统", light: "浅色", dark: "深色" };
let themeTimer = null;

function markEmbedded() {
  try {
    if (window.self !== window.top) document.documentElement.classList.add("in-iframe");
  } catch (e) { /* 跨域父页面拿不到 top 时按普通页面处理 */ }
}

function timeIsDark(now) {
  const h = (now || new Date()).getHours();
  return h < 7 || h >= 19;
}

function systemIsDark() {
  try {
    return !!(window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches);
  } catch (e) { return false; }
}

function currentThemePref() {
  try {
    const p = localStorage.getItem(THEME_KEY) || "auto";
    return THEME_CHOICES[p] ? p : "auto";
  } catch (e) { return "auto"; }
}

function resolveTheme(pref) {
  if (pref === "light") return "light";
  if (pref === "dark") return "dark";
  if (pref === "system") return systemIsDark() ? "dark" : "light";
  return timeIsDark() ? "dark" : "light";
}

function applyTheme() {
  const pref = currentThemePref();
  const resolved = resolveTheme(pref);
  const root = document.documentElement;
  root.dataset.theme = resolved;
  root.dataset.themePref = pref;
  root.style.colorScheme = resolved;
  const label = $("#themeLabel");
  if (label) label.textContent = "外观 · " + THEME_CHOICES[pref] + (pref === "auto" || pref === "system" ? (resolved === "dark" ? "·夜" : "·日") : "");
  const now = $("#themeNow");
  if (now) now.textContent = resolved === "dark" ? "深色玻璃" : "浅色玻璃";
  $$("#themeGrid .theme-card").forEach(b => {
    const on = b.getAttribute("data-theme-choice") === pref;
    b.classList.toggle("active", on);
    b.setAttribute("aria-pressed", on ? "true" : "false");
  });
  const btn = $("#btnTheme");
  if (btn) btn.title = "当前外观：" + THEME_CHOICES[pref] + "（" + (resolved === "dark" ? "深色" : "浅色") + "）";
  scheduleThemeTimer(pref);
}

function scheduleThemeTimer(pref) {
  if (themeTimer) { clearInterval(themeTimer); themeTimer = null; }
  // 自动模式按分钟检查，跨过 7:00 / 19:00 会自己切换。
  if (pref === "auto") themeTimer = setInterval(applyTheme, 60 * 1000);
}

function setThemePref(pref) {
  if (!THEME_CHOICES[pref]) pref = "auto";
  try { localStorage.setItem(THEME_KEY, pref); } catch (e) {}
  applyTheme();
}

function initTheme() {
  applyTheme();
  $$("#themeGrid .theme-card").forEach(b => {
    b.addEventListener("click", () => setThemePref(b.getAttribute("data-theme-choice")));
  });
  try {
    const mq = window.matchMedia("(prefers-color-scheme: dark)");
    const onChange = () => { if (currentThemePref() === "system") applyTheme(); };
    if (mq.addEventListener) mq.addEventListener("change", onChange);
    else if (mq.addListener) mq.addListener(onChange);
  } catch (e) { /* 老浏览器没有系统深浅色查询，忽略 */ }
}


function esc(s) {
  return String(s == null ? "" : s).replace(/[&<>"']/g, c => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;"
  }[c]));
}

// 登录态走会话 Cookie（ld_sess），URL 里不需要也不支持 token 参数。
// 反向代理/远程访问前缀：页面可能挂在 /app/MusicLibDoc/ 下面，
// 所有接口都要带上这段前缀，否则请求会打到代理根目录、404。
const API_BASE = (() => {
  try {
    let p = location.pathname || "/";
    // 挂在反代子目录：/app/MusicLibDoc/ 或 /MusicLibDoc/
    if (p.endsWith("/")) return p.replace(/\/+$/, "");
    // 只有真正的静态文件名才剥掉最后一段，避免把应用前缀误当文件路径。
    if (!/\.(?:html?|css|js|mjs|json|txt|png|jpg|jpeg|webp|gif|svg|ico)$/i.test(p)) return p.replace(/\/+$/, "");
    return p.replace(/[^/]*$/, "").replace(/\/+$/, "");
  } catch (e) { return ""; }
})();

function apiUrl(path) {
  return API_BASE + path;
}

async function api(path, opts) {
  const headers = { "Content-Type": "application/json" };
  const url = apiUrl(path);
  let res;
  try {
    res = await fetch(url, Object.assign({ headers }, opts || {}));
  } catch (e) {
    throw new Error("连不上服务：" + url + "\n当前页面：" + location.href + "\n" +
      "常见原因：①端口没放行/没映射；②协议不对（页面是 https 而服务是 http，或反过来）；" +
      "③经过反向代理时没转发子路径；④域名没解析到这台 NAS / 主机。\n原始错误：" + e.message);
  }
  let data = {};
  try { data = await res.json(); } catch (e) { data = { error: "响应解析失败（HTTP " + res.status + "）" }; }
  if (res.status === 401) {
    // 会话过期 / 改了密码：直接回登录页（前缀与 API_BASE 一致，反代下也能命中）
    location.replace((API_BASE || "") + "/login.html");
    throw new Error(data.error || "未登录");
  }
  if (!res.ok || data.error) throw new Error(data.error || ("HTTP " + res.status));
  return data;
}

function mediaUrl(url) {
  // 媒体地址统一处理：后端返回的是 /api/... 相对路径，走飞牛网关或反代子目录时
  // 必须补上 API_BASE，否则封面请求会打到站点根路径而 404（直连 8899 时才碰巧正常）。
  // audio 处已显式拼过 apiUrl()，这里判断前缀避免重复拼接。
  let u = url == null ? "" : String(url);
  if (API_BASE && u.startsWith("/") && !u.startsWith(API_BASE + "/")) u = API_BASE + u;
  // 所有媒体地址最终都拼进 HTML 属性，统一转义，避免封面/回调地址里的引号造成属性注入。
  return esc(u);
}

let NOTICE = { msg: "", kind: "ok", time: "" };
function openNotice(msg, kind, time) {
  NOTICE = { msg: String(msg == null ? "" : msg), kind: kind || "ok", time: time || new Date().toLocaleString() };
  const title = kind === "err" ? "错误详情" : kind === "warn" ? "警告详情" : "提示详情";
  $("#noticeTitle").textContent = title;
  $("#noticeTime").textContent = NOTICE.time;
  $("#noticeText").textContent = NOTICE.msg;
  $("#noticeModal").classList.remove("hidden");
}

function closeNotice() { $("#noticeModal").classList.add("hidden"); }

function toast(msg, kind) {
  kind = kind || "ok";
  const box = $("#toasts");
  if (!box) return;
  const item = document.createElement("div");
  item.className = "toast" + (kind === "err" ? " err" : kind === "warn" ? " warn" : "");
  const label = kind === "err" ? "错误" : kind === "warn" ? "警告" : "提示";
  const when = new Date().toLocaleTimeString();
  const long = String(msg || "").length > 52;
  item.innerHTML = `<div class="toast-head"><span>${label}</span><span class="t">${when}</span></div>` +
    `<div class="toast-body">${esc(msg)}</div>` +
    (long ? `<div class="toast-more">内容较长，点击查看全文 ›</div>` : "");
  const dismiss = () => item.remove();
  item.addEventListener("click", () => { openNotice(msg, kind, when); dismiss(); });
  box.appendChild(item);
  while (box.children.length > 4) box.firstElementChild.remove();
  let timer = setTimeout(dismiss, kind === "err" ? 9000 : kind === "warn" ? 7000 : 3600);
  item.addEventListener("mouseenter", () => clearTimeout(timer));
  item.addEventListener("mouseleave", () => { timer = setTimeout(dismiss, 2000); });
}

/* ---------------- 数据加载 ---------------- */
async function loadConfig() {
  S.config = await api("/api/config");
}


async function loadStatus() {
  const d = await api("/api/status");
  S.stats = d.stats || {};
  // 状态接口不再返回 config；需要配置时显式读 /api/config（loadConfig）。
  renderStats();
  renderJobList(d.running, d.queued);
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
    const ordered = [...live].sort((a, b) =>
      (["running", "cancelling"].includes(b.status) ? 1 : 0) -
      (["running", "cancelling"].includes(a.status) ? 1 : 0));
    ordered.forEach(j => watchJob(j, true));
  }
}

async function loadLibrary() {
  // 专辑列表和状态计数共用同一份曲目数据；只刷专辑、不刷曲目会让页签计数落后。
  await loadTracks().catch(() => {});
  const d = await api("/api/library");
  S.lib = d;
  if (S.artistFilter && !(S.lib.artists || []).some(a => a.id === S.artistFilter)) {
    S.artistFilter = "";
  }
  if (S.lastScopeArtist && !(S.lib.artists || []).some(a => a.id === S.lastScopeArtist)) {
    S.lastScopeArtist = "";
  }
  renderTree();
  renderMain();
}

async function loadTracks() {
  const d = await api("/api/tracks");
  const map = {};
  d.tracks.forEach(t => { map[t.id] = t; });
  // 整表替换而不是先清空：扫描/修复刚结束时页面若正在读 S.tracks，清空窗口会得到“0 首”
  S.tracks = map;
}

/* ---------------- 顶栏 ---------------- */
function renderStats() {
  const st = S.stats || {};
  const items = [
    ["all", "曲目", st.tracks || 0],
    ["missing", "缺少歌词", st.missing || 0],
    ["bad", "严重问题", st.bad || 0],
    ["warn", "警告提醒", (st.warn || 0) + (st.info || 0)],
    ["ok", "正常", st.ok || 0],
  ];
  $("#stats").innerHTML = items.map(([k, label, v]) =>
    `<button type="button" class="stat clickable" data-stat="${k}">${label}<b>${v}</b></button>`).join("") +
    (st.updated ? `<div class="stat">上次扫描<b>${new Date(st.updated * 1000).toLocaleString()}</b></div>` : "");
}

/* 顶栏统计数字直达：列出该状态的全部曲目，可点进专辑。
   数据取 /api/tracks 的原始曲目（带 lrc_path / instrumental），口径与后端 computeStats 一致；
   之前用专辑视图里的精简字段，和顶部数字会对不上（缺歌词把纯音乐算进去、严重/警告为空）。
   2.0.13：类目统一在主页内显示列表，不再一部分弹窗、一部分直接切专辑列表。 */
const STAT_LABEL = { all: "全部曲目", missing: "缺少歌词", bad: "严重问题", warn: "警告提醒", info: "提醒", ok: "正常" };

function hasInfoIssue(t) {
  return (t.issues || []).some(i => i.level === "info");
}

function statRows(kind) {
  const albumOf = {};
  const albums = S.artistFilter
    ? (S.lib.albums || []).filter(al => al.artist_id === S.artistFilter)
    : (S.lib.albums || []);
  const albumIDs = new Set(albums.map(al => al.id));
  albums.forEach(al => (al.tracks || []).forEach(t => { albumOf[t.id] = al; }));
  const all = Object.values(S.tracks || {});
  return all.filter(t => {
    if (S.artistFilter && !albumIDs.has(t.album_id)) return false;
    const inst = !!t.instrumental || !!(t.manual && t.manual.instrumental);
    if (kind === "missing") return !t.lrc_path && !inst;
    if (kind === "warn") {
      const st = t.status || "";
      return st === "warn" || (st === "ok" && hasInfoIssue(t));
    }
    if (kind === "info") return (t.status || "") === "ok" && hasInfoIssue(t);
    if (kind === "ok") return (t.status || "") === "ok" && !hasInfoIssue(t);
    return (t.status || "") === kind;
  }).map(t => ({ t, al: albumOf[t.id] || null }));
}

async function openStatTracks(kind) {
  // 扫描/修复刚结束时可能正有一轮数据在拉取，等它完成再取快照，避免点开是 0 首
  if (_refreshPromise) { try { await _refreshPromise; } catch (e) {} }
  if (kind === "all") {
    S.filter = "all"; S.view = "albums"; S.currentAlbum = null; S.statKind = null;
    S.selTracks.clear();
    renderMain();
    return;
  }
  if (S.statKind !== kind) S.selTracks.clear();
  S.statKind = kind;
  S.filter = kind;
  S.view = "tracks";       // 统一入口：所有状态类目都在主页里显示曲目列表
  S.currentAlbum = null;
  S.statPage = 1;          // 警告/提醒合并后可能很多，分页渲染，避免一次卡死
  renderMain();
  window.scrollTo({ top: 0, behavior: "smooth" });
}

function statRowHtml(t, al) {
  const st = ({ bad: "严重问题", warn: "警告", ok: hasInfoIssue(t) ? "提醒" : "正常" })[t.status] || (t.status || "");
  const iss = (t.issues || []).filter((i, idx, arr) => {
    const key = (i.label || i.code || "");
    return arr.findIndex(x => (x.label || x.code || "") === key) === idx;
  });
  return `<div class="stat-row">
    <div class="sr-check"><input type="checkbox" data-tk="${esc(t.id)}" ${S.selTracks.has(t.id) ? "checked" : ""} aria-label="选择 ${esc(t.name)}"></div>
    <div class="sr-main">
      <a href="javascript:void(0)" data-open="${esc(al ? al.id : "")}" class="sr-name">${esc(t.name)}</a>
      <div class="sr-sub">${t.duration ? Number(t.duration).toFixed(0) + "s · " : ""}${esc(t.title || "")}</div>
      <div class="sr-sub">${al ? esc(al.name) + " · " + esc(al.artist || "") : "未归入专辑"}${t.perfect ? ' · <span style="color:var(--lime)">已处理</span>' : ""}${t.instrumental ? " · 纯音乐" : ""}${t.lyric_review ? ` · <span style="color:var(--amber)" title="${esc(t.lyric_review)}">待确认</span>` : ""}</div>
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
  return trackActionButtons(t, "data-ttool", { showAlbum: true });
}

function renderTrackResults() {
  const kind = S.statKind || "warn";
  const label = STAT_LABEL[kind] || kind;
  const rows = statRows(kind);
  const pg = pageMeta(rows.length, S.statPage, STAT_PAGE_SIZE);
  S.statPage = pg.page;
  const shown = rows.slice(pg.start, pg.end);
  const hint = kind === "missing"
    ? "口径：没有 .lrc 且未标记纯音乐的曲目（纯音乐写占位歌词后不再算缺歌词）。勾选或全选后，用上方「下载歌词」按专辑进入匹配/预览。"
    : kind === "bad"
      ? "严重问题：编码乱码、无时间轴。勾选或全选后，用上方「修复所选（仅严重）」只处理这两类问题。"
      : kind === "warn"
        ? "警告提醒：双语未整理、歌词没有抬头，以及不影响播放的低级别问题。上方只修警告类；「跳过并锁定」只改状态，不改歌词。"
        : kind === "ok"
          ? "正常：当前没有检测到问题。每行主按钮是「试听核对」，其他操作收在「更多」里。"
          : "勾选曲目后可批量修复、核对或标记；点曲目名跳到专辑，每行主按钮是当前最该做的下一步。";
  const artist = S.artistFilter ? (S.lib.artists || []).find(a => a.id === S.artistFilter) : null;
  const scope = artist ? `<div class="artist-scope">
      <div><span class="hint">当前范围</span> <strong>${esc(artist.name)}</strong> <span class="hint">· ${rows.length} 首${esc(label)}</span></div>
      <button class="btn small ghost" data-clear-artist>清除范围</button>
    </div>` : "";
  $("#mainView").innerHTML = `${scope}
    <div class="track-results">
      <div class="tr-head">
        <div class="tr-title">
          <h2>${esc(label)} <span class="tr-count">${rows.length} 首</span></h2>
          <p class="hint muted">${hint}</p>
        </div>
        <div class="row-actions">
          <button class="btn small ghost" data-back>返回专辑</button>
        </div>
      </div>
      ${rows.length ? `<div class="stat-list" id="statList">${shown.map(r => statRowHtml(r.t, r.al)).join("")}</div>` : `<div class="empty">当前库里没有「${esc(label)}」的曲目</div>`}
    </div>`;
  setPager(rows.length ? pagerHtml(pg.page, pg.pages, rows.length, "首", "spage") : "");
  $$("#mainView [data-tk]").forEach(box => box.addEventListener("change", () => {
    const tid = box.getAttribute("data-tk");
    if (box.checked) S.selTracks.add(tid); else S.selTracks.delete(tid);
    updateSelInfo();
    renderToolActions();
  }));
  const view = $("#mainView");
  view.onclick = e => {
    const open = e.target.closest("[data-open]");
    if (open) {
      const id = open.getAttribute("data-open");
      if (id) openAlbum(id);
      return;
    }
    if (e.target.closest("[data-clear-artist]")) {
      S.artistFilter = "";
      S.lastScopeArtist = "";
      S.statKind = null;
      S.filter = "all";
      S.view = "albums";
      S.currentAlbum = null;
      renderTree();
      renderMain();
      return;
    }
    if (e.target.closest("[data-back]")) {
      S.statKind = null; S.filter = "all"; S.view = "albums"; S.currentAlbum = null;
      renderMain();
      return;
    }
    const tool = e.target.closest("[data-ttool]");
    if (tool) {
      const id = tool.closest("[data-tools-for]").getAttribute("data-tools-for");
      const t = S.tracks[id];
      const act = tool.getAttribute("data-ttool");
      if (act === "cand") openCandidates(id);
      else if (act === "fix") fixTrackCode(id, tool.getAttribute("data-code"));
      else if (act === "renaudio") renameAudioTrack(id);
      else if (act === "inst") flagTrack(id, "instrumental", !(t && t.manual && t.manual.instrumental));
      else if (act === "perf") flagTrack(id, "perfect", !(t && t.perfect));
      else if (act === "tag") scrapeTrackTags(id);
      else if (act === "meta") openTrackMetaEditor(t || trackById(id), null);
      else if (act === "nb") flagTrack(id, "notbilingual", true);
      else if (act === "unnb") flagTrack(id, "notbilingual", false);
      else if (act === "inwrite") inlineWrite(id);
      else if (act === "inexport") inlineExport(id);
      else if (act === "preview") previewTrack(id);
      else if (act === "edit") openEditor(id);
      else if (act === "play") playTrack(id);
      else if (act === "album" && t && t.album_id) openAlbum(t.album_id);
      return;
    }
    const only = e.target.closest("[data-only]");
    if (only) {
      // 这两批曲目所在的专辑，切到专辑列表，只保留命中类目的的专辑
      S.statKind = null;
      S.filter = only.getAttribute("data-only");
      S.view = "albums"; S.currentAlbum = null; S.gridPage = 1;
      renderMain();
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
      <div style="font-size:16px;margin-bottom:8px">目录浏览模式</div>
      <div style="font-size:12.5px;line-height:1.8">从左侧目录树点一个文件夹，这里就会列出该文件夹（含子目录）的所有曲目。<br>此模式按文件真实路径取歌，不受专辑匹配分组影响。</div>
    </div>`;
    setPager("");
    return;
  }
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
    ? `${rows.length} / ${allDirRows.length} 首`
    : `${allDirRows.length} 首`;
  $("#mainView").innerHTML = `
    <div class="track-results">
      <div class="tr-head">
        <div class="tr-title">
          <h2>${esc(folderName)} <span class="tr-count">${countLabel}</span></h2>
          <p class="hint muted">按文件夹真实路径取曲目（含子目录），不受专辑匹配分组影响。勾选曲目后可用右上角「快速修改标签」只改所选曲目。</p>
        </div>
        <div class="row-actions"><button class="btn small ghost" data-dir-back>返回目录树</button></div>
      </div>
      ${rows.length ? `<div class="stat-list" id="statList">${shown.map(t => statRowHtml(t, albumOfTrack(t))).join("")}</div>` : `<div class="empty">${kwDir ? "没有匹配的歌名 / 演唱者" : "这个目录下没有曲目"}</div>`}
    </div>`;
  setPager(rows.length ? pagerHtml(pg.page, pg.pages, rows.length, "首", "spage") : "");
  $$("#mainView [data-tk]").forEach(box => box.addEventListener("change", () => {
    const tid = box.getAttribute("data-tk");
    if (box.checked) S.selTracks.add(tid); else S.selTracks.delete(tid);
    updateSelInfo();
    renderToolActions();
  }));
  const view = $("#mainView");
  view.onclick = e => {
    if (e.target.closest("[data-dir-back]")) {
      // 返回目录树引导页，仍留在目录模式（不跨到专辑模式）。
      S.dirFilter = "";
      renderMain();
      return;
    }
    const tool = e.target.closest("[data-ttool]");
    if (tool) {
      const id = tool.closest("[data-tools-for]").getAttribute("data-tools-for");
      const t = S.tracks[id];
      const act = tool.getAttribute("data-ttool");
      if (act === "cand") openCandidates(id);
      else if (act === "fix") fixTrackCode(id, tool.getAttribute("data-code"));
      else if (act === "renaudio") renameAudioTrack(id);
      else if (act === "inst") flagTrack(id, "instrumental", !(t && t.manual && t.manual.instrumental));
      else if (act === "perf") flagTrack(id, "perfect", !(t && t.perfect));
      else if (act === "tag") scrapeTrackTags(id);
      else if (act === "meta") openTrackMetaEditor(t || trackById(id), null);
      else if (act === "nb") flagTrack(id, "notbilingual", true);
      else if (act === "unnb") flagTrack(id, "notbilingual", false);
      else if (act === "inwrite") inlineWrite(id);
      else if (act === "inexport") inlineExport(id);
      else if (act === "preview") previewTrack(id);
      else if (act === "edit") openEditor(id);
      else if (act === "play") playTrack(id);
      else if (act === "album" && t && t.album_id) openAlbum(t.album_id);
      return;
    }
  };
}

function albumOfTrack(t) {
  if (!t) return null;
  return (S.lib.albums || []).find(a => a.id === t.album_id) || null;
}

/* 目录视图专属：只改右侧勾选的曲目（必须在当前目录内），写 album / album_artist 标签。
   预填文件夹名作专辑名、所选第一首的专辑艺人作艺人，用户确认后走后端按 id 精确写。
   2.3.14 起：支持可选统一修改专辑封面（选一张图片，写入所有勾选曲目的内嵌封面）。 */
const DIR_TAGS_COVER_MAX = 12 << 20; // 与后端 media.CoverEmbedMax 保持一致

function selectedTracksInDir(dir) {
  const inDir = new Set(tracksInDir(dir).map(t => t.id));
  return Array.from(S.selTracks).map(id => S.tracks[id]).filter(t => t && inDir.has(t.id));
}

function openDirTagsEditor(dir) {
  const tracks = selectedTracksInDir(dir);
  if (!tracks.length) return toast("请先在右侧勾选要修改的曲目", "err");
  const folderName = coreNormPath(dir).split("/").filter(Boolean).pop() || dir;
  const writable = tracks.filter(t => t.tag_writable);
  const readonly = tracks.length - writable.length;
  const first = tracks[0] || {};
  const guessArtist = first.album_artist_tag || first.album_artist || first.artist || "";
  const preview = tracks.slice(0, 12).map(t => `<div class="cand-row" style="padding:3px 0">${esc(t.name || t.title || t.id)}</div>`).join("")
    + (tracks.length > 12 ? `<div class="hint muted" style="padding:3px 0">…还有 ${tracks.length - 12} 首</div>` : "");
  let coverData = ""; // 选中的封面 data URL；空 = 不动封面
  showModal("快速修改标签", `文件夹：${coreNormPath(dir)}`, `
    <div class="hint" style="font-size:13px;line-height:1.7;margin-bottom:10px">
      已勾选 <b>${tracks.length}</b> 首（只改这些，不改整个文件夹），其中 <b>${writable.length}</b> 首格式支持写标签${readonly ? `，<b>${readonly}</b> 首会被跳过` : ""}。统一写入 <b>专辑名</b>、<b>专辑艺人</b> 与 <b>演唱者</b> 标签，并可选统一修改 <b>专辑封面</b>；不改每首歌的标题与音轨号。
    </div>
    <details class="hint" style="font-size:12px;margin-bottom:10px"><summary>查看将修改的曲目（${tracks.length} 首）</summary><div style="max-height:160px;overflow:auto;margin-top:6px">${preview}</div></details>
    <label class="vfield" style="display:block;margin-bottom:10px"><span class="vlabel">专辑名（album）</span>
      <input id="dteAlbum" type="text" maxlength="200" style="width:100%" value="${esc(folderName)}"></label>
    <label class="vfield" style="display:block;margin-bottom:10px"><span class="vlabel">专辑艺人（album artist）</span>
      <input id="dteArtist" type="text" maxlength="200" style="width:100%" value="${esc(guessArtist)}" placeholder="留空则不改动这一项"></label>
    <label class="vfield" style="display:block;margin-bottom:10px"><span class="vlabel">演唱者（artist，逐首写入）</span>
      <input id="dtePerformer" type="text" maxlength="200" style="width:100%" value="" placeholder="留空则不改动这一项；填写后统一写入所有勾选曲目">
      <span class="hint muted" style="font-size:11px">目录里的曲目若没有专辑艺人标签，下次扫描会按演唱者重新投票专辑归属；同时填写「专辑艺人」可锁定分组。</span></label>
    <div class="vfield" style="display:block;margin-bottom:10px"><span class="vlabel">专辑封面（可选）</span>
      <div style="display:flex;align-items:center;gap:12px;margin-top:4px">
        <div id="dteCoverBox" style="width:72px;height:72px;border-radius:6px;border:1px solid var(--border,#d0d0d0);display:flex;align-items:center;justify-content:center;overflow:hidden;background:rgba(127,127,127,.08);flex:none">
          <span id="dteCoverEmpty" class="hint muted" style="font-size:11px;text-align:center">未选择</span>
          <img id="dteCoverImg" style="display:none;width:100%;height:100%;object-fit:cover">
        </div>
        <div style="display:flex;flex-direction:column;gap:6px">
          <div style="display:flex;gap:8px">
            <button type="button" class="btn small ghost" id="dteCoverPick">选择图片…</button>
            <button type="button" class="btn small ghost" id="dteCoverClear" style="display:none">清除</button>
          </div>
          <span class="hint muted" style="font-size:11px">留空则不动封面；选定后写入所有勾选曲目（jpg / png / webp，≤12MB）</span>
          <input id="dteCoverFile" type="file" accept="image/jpeg,image/png,image/webp" style="display:none">
        </div>
      </div></div>
    <div class="hint" style="font-size:12px;margin-top:10px">文本留空且未选封面则不写入。写入采用 staging + 校验，失败不破坏原文件；完成后会记录人工锁定，避免自动刮削再覆盖。</div>
    <div class="cand-foot" style="margin-top:14px">
      <button class="btn small ghost" data-dte="no">取消</button>
      <button class="btn small primary" data-dte="yes"${writable.length ? "" : " disabled"}>确认写入 ${writable.length} 首</button>
    </div>`);
  // 封面选择：本地读文件 → data URL 预览，不提前上传。
  const coverFile = $("#dteCoverFile");
  const showCover = (dataUrl) => {
    coverData = dataUrl || "";
    const img = $("#dteCoverImg"), empty = $("#dteCoverEmpty"), clear = $("#dteCoverClear");
    if (coverData) {
      img.src = coverData; img.style.display = "block"; empty.style.display = "none"; clear.style.display = "";
    } else {
      img.removeAttribute("src"); img.style.display = "none"; empty.style.display = ""; clear.style.display = "none";
      coverFile.value = "";
    }
  };
  $("#dteCoverPick").addEventListener("click", () => coverFile.click());
  $("#dteCoverClear").addEventListener("click", () => showCover(""));
  coverFile.addEventListener("change", () => {
    const f = coverFile.files && coverFile.files[0];
    if (!f) return;
    if (!/^image\/(jpeg|png|webp)$/.test(f.type)) return toast("只支持 jpg / png / webp 图片", "err");
    if (f.size > DIR_TAGS_COVER_MAX) return toast(`图片太大（${(f.size / 1048576).toFixed(1)}MB），上限 12MB`, "err");
    const rd = new FileReader();
    rd.onload = () => showCover(String(rd.result || ""));
    rd.onerror = () => toast("读取图片失败", "err");
    rd.readAsDataURL(f);
  });
  $$("#modalBody [data-dte]").forEach(b => b.addEventListener("click", async () => {
    if (b.getAttribute("data-dte") === "no") return hideModal();
    if (b.disabled) return;
    const albumName = ($("#dteAlbum") || {}).value.trim() || "";
    const albumArtist = ($("#dteArtist") || {}).value.trim() || "";
    const performer = ($("#dtePerformer") || {}).value.trim() || "";
    if (!albumName && !albumArtist && !performer && !coverData) return toast("专辑名、专辑艺人、演唱者、封面至少填/选一个", "err");
    const btn = b; btn.disabled = true; const old = btn.textContent; btn.textContent = "写入中…";
    try {
      const payload = withDryRun({ dir, ids: tracks.map(t => t.id), album_name: albumName, album_artist: albumArtist, artist: performer });
      if (coverData) payload.cover_data = coverData;
      const r = await api("/api/tracks/tags/edit", { method: "POST", body: JSON.stringify(payload) });
      hideModal();
      await loadLibrary();
      renderTree(); renderMain();
      const failed = r.failed || [];
      // 预检模式后端没写盘，必须如实说「未写入」，不能沿用「已写入」文案。
      if (r.dry_run) {
        toast(`预检：将写入 ${r.changed || 0} 首（未写入）` + (failed.length ? `，${failed.length} 首会被跳过/失败` : ""), failed.length ? "err" : "ok");
      } else {
        toast(`已写入 ${r.changed || 0} 首` + (failed.length ? `，${failed.length} 首失败` : ""), failed.length ? "err" : "ok");
      }
      if (failed.length) confirmDo("部分曲目写入失败", failed.map(x => `<div>${esc(x)}</div>`).join(""), "知道了", () => {});
    } catch (e) {
      toast("写入失败：" + e.message, "err");
      btn.disabled = false; btn.textContent = old;
    }
  }));
}

/* ---------------- 音乐库树（左栏两个视图：歌手/专辑、目录） ---------------- */
function renderTree() {
  if (S.sideTab === "dir") return renderDirTree();
  return renderAlbumTree();
}

function renderAlbumTree() {
  const kw = S.treeSearch.trim().toLowerCase();
  const tree = $("#tree");
  const artists = S.lib.artists || [];
  if (!artists.length) {
    tree.innerHTML = '<div class="empty">还没有曲目数据，点右上角「扫描音乐库」</div>';
    updateSelInfo();
    return;
  }
  let html = "";
  let shown = 0;
  artists.forEach(a => {
    const all = (a.albums || []).filter(al =>
      !kw || a.name.toLowerCase().includes(kw) ||
      al.name.toLowerCase().includes(kw) ||
      (al.tracks || []).some(t => (t.name || "").toLowerCase().includes(kw))
    );
    if (!all.length) return;
    const albums = all.filter(al => !al.single);
    const singles = all.filter(al => al.single);
    shown++;
    const open = S.openArtists.has(a.id) || kw;
    const allIds = all.map(al => al.id);
    const selCount = allIds.filter(id => S.selAlbums.has(id)).length;
    const missCount = all.reduce((n, al) => n + (al.stats.missing || 0), 0);
    const albumRows = albums.map(al => `
          <div class="album-row" data-album="${al.id}">
            <input type="checkbox" class="al-check" data-album="${al.id}" ${S.selAlbums.has(al.id) ? "checked" : ""}>
            <span class="nm" title="${esc(al.name)}">${esc(al.name)}</span>
            <span class="cnt">${al.stats.tracks}</span>
          </div>`).join("");
    const singleRows = singles.map(al => `
          <div class="album-row single" data-album="${al.id}">
            <input type="checkbox" class="al-check" data-album="${al.id}" ${S.selAlbums.has(al.id) ? "checked" : ""}>
            <span class="nm" title="${esc(al.name)}">${esc(al.name)}</span>
          </div>`).join("");
    html += `<div class="artist" data-artist="${a.id}">
      <div class="artist-head${S.artistFilter === a.id ? " active" : ""}">
        <span class="caret ${open ? "open" : ""}">▶</span>
        <input type="checkbox" class="a-check" data-artist="${a.id}"
          ${selCount === allIds.length ? "checked" : ""} ${selCount && selCount < allIds.length ? "data-indet=1" : ""}>
        <span class="artist-name" title="${esc(a.name)}">${esc(a.name)}</span>
        ${missCount ? `<span class="badge miss">缺${missCount}</span>` : ""}
        <span class="badge">${all.length}</span>
      </div>
      <div class="albums ${open ? "open" : ""}">
        ${albumRows}
        ${singles.length ? `<div class="single-group">
          <div class="single-head"><span>单曲</span><span class="badge">${singles.length}</span></div>
          ${singleRows}
        </div>` : ""}
      </div>
    </div>`;
  });
  tree.innerHTML = shown ? html : '<div class="empty">没有匹配的歌手 / 专辑</div>';
  $$(".a-check", tree).forEach(cb => { if (cb.getAttribute("data-indet")) cb.indeterminate = true; });
  updateSelInfo();
  bindTree();
}

/* ---------------- 目录视图：按真实路径逐级展开 ---------------- */
// 从曲目 album_dir 拼出目录树，绕开 album_id 归并（同一 album_id 的不同文件夹会分开）。
// 每个节点携带 dir 路径、直接曲目数、子树曲目数。
function buildDirTree() {
  // 配置里 music_dirs 可能是数组、单个字符串或缺失，统一成数组，避免 .filter 报错导致整棵树不渲染。
  const rawRoots = (S.config && S.config.music_dirs) || [];
  const rootList = Array.isArray(rawRoots) ? rawRoots : [rawRoots];
  const roots = rootList.filter(Boolean).map(d => String(d).replace(/[\\/]+$/, ""));
  const root = { name: "音乐库", path: "", children: {}, direct: [], count: 0, isRoot: true };
  const norm = p => coreNormPath(p);
  const nodes = new Map();
  const ensure = (path) => {
    if (nodes.has(path)) return nodes.get(path);
    const node = { name: path.split(/[\\/]/).filter(Boolean).pop() || path, path, children: {}, direct: [], count: 0, isRoot: false };
    nodes.set(path, node);
    return node;
  };
  Object.values(S.tracks || {}).forEach(t => {
    // 目录字段兜底：优先 album_dir，缺失时用文件路径的父目录，避免老曲库没这个字段就整棵树为空。
    let rawDir = t.album_dir || "";
    if (!rawDir && t.path) rawDir = t.path.replace(/[\\/][^\\/]*$/, "");
    const ad = norm(rawDir);
    if (!ad) return;
    // 把 album_dir 挂到对应的音乐根下：优先匹配最长的根，避免 /music 抢掉 /music2
    let base = "";
    let best = "";
    roots.forEach(r => {
      const nr = norm(r);
      if ((ad === nr || ad.startsWith(nr + "/")) && nr.length > best.length) best = nr;
    });
    let parts, makePath;
    if (best) {
      base = best;
      const rel = ad.slice(best.length).replace(/^[/\\]+/, "");
      parts = rel.split("/").filter(Boolean);
      makePath = (i) => base + "/" + parts.slice(0, i + 1).join("/");
    } else {
      // 未落在任何已配置音乐根下的曲目：用完整绝对路径建树，
      // 保证节点 path 与 album_dir 一致，tracksInDir / 快速修改标签仍能命中。
      parts = ad.split("/").filter(Boolean);
      makePath = (i) => "/" + parts.slice(0, i + 1).join("/");
    }
    let cur = base ? ensure(base) : root;
    parts.forEach((part, i) => {
      cur = ensure(makePath(i));
      cur.name = part;
    });
    cur.direct.push(t);
  });
  // 重新按 path 建立父子关系
  const all = [root, ...nodes.values()];
  all.forEach(n => { n.children = {}; n.count = n.direct.length; });
  all.forEach(n => {
    if (n === root) return;
    const parentPath = n.path.includes("/") ? n.path.slice(0, n.path.lastIndexOf("/")) : "";
    const parent = parentPath && nodes.has(parentPath) ? nodes.get(parentPath) : (roots.map(norm).includes(n.path) ? root : root);
    parent.children[n.path] = n;
  });
  // 自底向上统计子树曲目数
  const countRec = (n) => {
    n.count = n.direct.length;
    Object.values(n.children).forEach(ch => { n.count += countRec(ch); });
    return n.count;
  };
  countRec(root);
  return root;
}

function coreNormPath(p) {
  return String(p || "").replace(/\\/g, "/").replace(/\/+/g, "/").replace(/\/+$/, "");
}

function renderDirTree() {
  const tree = $("#tree");
  const kw = S.treeSearch.trim().toLowerCase();
  const root = buildDirTree();
  const allNodes = [root];
  const walk = (n) => { Object.values(n.children).forEach(c => { allNodes.push(c); walk(c); }); };
  walk(root);
  // 目录树默认全展开；S.dirCollapsed 只记录「用户手动折叠」的节点。
  // 这样扫描后新出现的节点天然展开，不再需要 dirsInit 一次性标记（那个标记
  // 在曲库加载前就消费掉，导致扫描后全折叠、只能靠搜索才展开）。
  if (allNodes.length <= 1) {
    const total = Object.keys(S.tracks || {}).length;
    const withDir = Object.values(S.tracks || {}).filter(t => t.album_dir || t.path).length;
    tree.innerHTML = `<div class="empty">还没有目录数据<br><span style="font-size:11px">曲库 ${total} 首，其中有路径信息 ${withDir} 首</span></div>`;
    updateSelInfo();
    return;
  }
  const match = (n) => !kw || n.name.toLowerCase().includes(kw) || n.path.toLowerCase().includes(kw);
  // 搜索词也匹配歌曲：目录（含子目录）里任何一首歌的歌名 / 演唱者命中，
  // 该目录及其所有祖先都要显示出来，否则只能搜到文件夹名。
  const trackHit = (n) => {
    if (n.direct && n.direct.some(t =>
      (t.name || "").toLowerCase().includes(kw)
      || (t.title || "").toLowerCase().includes(kw)
      || (t.artist || "").toLowerCase().includes(kw))) return true;
    return Object.values(n.children).some(trackHit);
  };
  // 孙辈命中时父辈也要显示，否则搜索专辑名会被中间层挡掉。
  const subtreeMatch = (n) => match(n) || trackHit(n);
  const renderNode = (n, depth) => {
    if (!subtreeMatch(n) && !n.isRoot) return "";
    const children = Object.values(n.children);
    // 默认展开；只有用户手动折叠过的节点才收起。搜索时强制全部展开。
    const open = !S.dirCollapsed.has(n.path) || !!kw;
    const selected = !n.isRoot && S.dirFilter === n.path;
    const pad = n.isRoot ? 0 : depth;
    let html = `<div class="dir-node${selected ? " sel" : ""}" data-dir="${esc(n.path)}" style="padding-left:${8 + pad * 15}px">`
      + (children.length ? `<span class="caret dir-caret ${open ? "open" : ""}" data-dir-toggle="${esc(n.path)}">▶</span>` : '<span class="caret-dir-space"></span>')
      + `<span class="dir-name" title="${esc(n.path)}">${esc(n.isRoot ? "音乐库" : n.name)}</span>`
      + (n.isRoot ? "" : `<span class="badge">${n.count}</span>`)
      + `</div>`;
    if (open && children.length) {
      children.forEach(ch => { html += renderNode(ch, depth + 1); });
    }
    return html;
  };
  let html = "";
  Object.values(root.children).forEach(ch => { html += renderNode(ch, 0); });
  // children 是「路径→节点」的对象 map，没有 .length；此前误用 .length 恒为 undefined，
  // 导致 !root.children.length 恒为 true——不搜索(kw 为空)时整棵树被替换成空提示，
  // 一搜索(kw 非空)才显示。这就是「扫描后目录不显示、搜一下才出来」的根本原因。
  if (!Object.keys(root.children).length && !kw) html = `<div class="empty">还没有目录数据<br><span style="font-size:11px">曲库 ${Object.keys(S.tracks || {}).length} 首</span></div>`;
  tree.innerHTML = html || '<div class="empty">没有匹配的目录</div>';
  bindDirTree();
  updateSelInfo();
}

function bindDirTree() {
  const tree = $("#tree");
  $$(".dir-caret", tree).forEach(c => {
    c.addEventListener("click", e => {
      e.stopPropagation();
      const p = c.getAttribute("data-dir-toggle");
      // 语义反转：dirCollapsed 存「折叠」的节点，点一下切换折叠状态。
      if (S.dirCollapsed.has(p)) S.dirCollapsed.delete(p); else S.dirCollapsed.add(p);
      renderDirTree();
    });
  });
  $$(".dir-node", tree).forEach(row => {
    row.addEventListener("click", e => {
      if (e.target.closest(".dir-caret")) return;
      const p = row.getAttribute("data-dir");
      S.dirFilter = p;
      S.dirCollapsed.delete(p);   // 点开目录时确保它是展开的
      S.view = "dirtracks";
      S.selTracks.clear();
      renderMain();
      renderTree();
      window.scrollTo({ top: 0, behavior: "smooth" });
    });
  });
}

// 目录视图：选中目录（含子目录）下的所有曲目，按真实路径取，不走 album_id 分组
function tracksInDir(dir) {
  const normDir = coreNormPath(dir).toLowerCase();
  return Object.values(S.tracks || {}).filter(t => {
    // 与 buildDirTree 同一套兜底：album_dir 为空的老曲目用 path 父目录，
    // 否则左栏树里可见（还带计数）、点进右侧却 0 首，勾选也无法命中。
    let raw = t.album_dir || "";
    if (!raw && t.path) raw = t.path.replace(/[\\/][^\\/]*$/, "");
    const ad = coreNormPath(raw).toLowerCase();
    return ad === normDir || ad.startsWith(normDir + "/");
  });
}

function bindTree() {
  const tree = $("#tree");
  $$(".artist-head", tree).forEach(head => {
    head.addEventListener("click", e => {
      if (e.target.matches("input")) return;
      const id = head.parentElement.getAttribute("data-artist");
      if (e.target.classList.contains("caret")) {
        if (S.openArtists.has(id)) S.openArtists.delete(id); else S.openArtists.add(id);
        renderTree();
        return;
      }
      // 左树负责定位：点艺术家名 = 主视图列出该艺术家全部专辑；再点一次取消范围。
      S.artistFilter = S.artistFilter === id ? "" : id;
      if (S.artistFilter) S.lastScopeArtist = id;
      if (!S.artistFilter) S.lastScopeArtist = "";
      S.openArtists.add(id);
      S.view = "albums";
      S.currentAlbum = null;
      S.filter = "all";
      S.statKind = null;
      S.search = "";
      const gs = $("#gridSearch");
      if (gs) gs.value = "";
      S.selAlbums.clear();
      S.gridPage = 1;
      renderMenu();
      renderMain();
      renderTree();
    });
  });
  $$(".a-check", tree).forEach(cb => {
    cb.addEventListener("change", e => {
      e.stopPropagation();
      const artist = S.lib.artists.find(a => a.id === cb.getAttribute("data-artist"));
      if (!artist) return;
      (artist.albums || []).forEach(al => {
        if (cb.checked) S.selAlbums.add(al.id); else S.selAlbums.delete(al.id);
      });
      renderTree(); renderMain();
    });
  });
  $$(".al-check", tree).forEach(cb => {
    cb.addEventListener("change", e => {
      e.stopPropagation();
      const id = cb.getAttribute("data-album");
      if (cb.checked) S.selAlbums.add(id); else S.selAlbums.delete(id);
      renderTree(); renderMain();
    });
  });
  $$(".album-row", tree).forEach(row => {
    row.addEventListener("click", e => {
      if (e.target.matches("input")) return;
      openAlbum(row.getAttribute("data-album"));
    });
  });
}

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
    const r = await api("/api/track/flag-batch", {
      method: "POST", body: JSON.stringify({ ids, flag, value })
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
  (S.lib.albums || []).filter(a => ids.includes(a.id)).forEach(al => (al.tracks || []).forEach(t => tids.push(t.id)));
  if (!tids.length) return toast("选中的专辑没有曲目", "err");
  await flagTracks(tids, flag, value);
}

function albumScopeIds() {
  if (S.selAlbums.size) return Array.from(S.selAlbums);
  if (S.currentAlbum) return [S.currentAlbum];
  return [];
}

function renderMain() {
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
  $("#filterChips").innerHTML = `<div class="menu-row">${MENU_TABS.map(tabHtml).join("")}</div>${scopeTab ? `<div class="menu-row scope-row">${scopeTab}</div>` : ""}`;
  $$("#filterChips .menu-tab").forEach(b => b.addEventListener("click", () => {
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
  const fixable = ((al && al.tracks) || []).filter(t => localActionsFor(t).length).length;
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
    } else if (ui.fixable) {
      act = wantDownload ? "preview" : "fix";
      label = wantDownload ? "下载歌词" : `修复 ${ui.fixable} 首`;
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
  if (pages <= 1) return `<div class="pager"><span class="pager-info">共 ${total} ${unit}</span></div>`;
  const nums = pageNumbers(page, pages).map(n => n === "..."
    ? '<span class="pager-gap">…</span>'
    : `<button class="mini page-btn ${n === page ? "active" : ""}" data-${attr}="${n}"${n === page ? ' aria-current="page"' : ""}>${n}</button>`).join("");
  return `<div class="pager">
    <button class="mini page-btn" data-${attr}="${page - 1}"${page <= 1 ? " disabled" : ""}>上一页</button>
    ${nums}
    <button class="mini page-btn" data-${attr}="${page + 1}"${page >= pages ? " disabled" : ""}>下一页</button>
    <span class="pager-info">第 ${page}/${pages} 页 · 共 ${total} ${unit}</span>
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
        renderTrackResults();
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
    $("#mainView").innerHTML = `<div class="empty">${kw ? "没有匹配的专辑" : (artist ? "该艺术家没有符合条件的专辑" : "没有符合条件的专辑，先扫描或换个筛选")}</div>`;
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
          ${al.cover ? `<img src="${mediaUrl(al.cover)}" loading="lazy" decoding="async" onerror="this.replaceWith('♪')">` : "♪"}
          <label class="sel"><input type="checkbox" class="card-check" data-album="${al.id}" ${S.selAlbums.has(al.id) ? "checked" : ""}></label>
        </div>
        <div class="card-body">
          <h3 title="${esc(al.name)}">${esc(al.name)} ${albumStateTags(al)}</h3>
          ${albumNameLine(al)}
          <p>${esc(al.artist)} · ${al.stats.tracks} 首${(al.discs || 0) > 1 ? ` · ${al.discs} 碟` : ""}</p>
          <div class="tags">${albumIssueTags(al)}</div>
          <div class="card-actions">
            ${albumCardActions(al)}
          </div>
        </div>
      </div>`).join("")}</div>`;
  setPager(pagerHtml(pg.page, pg.pages, matched.length, "张", "gpage"));
  $$("#mainView .card-check").forEach(cb => cb.addEventListener("change", () => {
    const id = cb.getAttribute("data-album");
    if (cb.checked) S.selAlbums.add(id); else S.selAlbums.delete(id);
    renderTree(); updateSelInfo(); renderToolActions();
  }));
  $$("#mainView [data-act]").forEach(btn => btn.addEventListener("click", async () => {
    const act = btn.getAttribute("data-act");
    const id = btn.getAttribute("data-album");
    if (act === "clearArtist") {
      S.artistFilter = "";
      S.gridPage = 1;
      S.selAlbums.clear();
      renderMenu();
      renderMain();
      renderTree();
      return;
    }
    if (act === "view") return openAlbum(id);
    if (act === "match") return autoMatchAlbum(albumById(id));
    if (act === "confirmalbum") return confirmAlbumSuggestion(albumById(id));
    if (act === "verify") return verifyContent([id]);
    if (act === "dl") return openAlbumPlan([id], false, "download");
    if (act === "tag") return scrapeAlbumTags([id]);
  }));
}

function bindGridSearch() {
  const input = $("#gridSearch");
  if (!input) return;
  let timer = null;
  input.addEventListener("input", e => {
    // 目录模式：搜词存 S.dirSearch，刷新右侧曲目列表；专辑模式照旧存 S.search。
    if (S.sideTab === "dir") {
      S.dirSearch = e.target.value;
      S.statPage = 1;
      clearTimeout(timer);
      timer = setTimeout(() => { renderDirTracks(); refocusSearch(input); }, 180);
      return;
    }
    S.search = e.target.value;
    S.gridPage = 1;
    clearTimeout(timer);
    timer = setTimeout(() => {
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

/* ---------------- 手机端布局开关 ---------------- */
function isNarrow() {
  try { return window.matchMedia("(max-width: 720px)").matches; } catch (e) { return false; }
}
function setSidebar(open) {
  document.body.classList.toggle("side-open", !!open);
  const b = $("#btnSidebar");
  if (b) b.setAttribute("aria-expanded", open ? "true" : "false");
}
function setMoreTools(open) {
  const box = $("#menuSettings");
  if (!box) return;
  box.classList.toggle("more-open", open);
  const b = $("#btnMoreTools");
  if (b) b.setAttribute("aria-expanded", open ? "true" : "false");
  if (b) b.textContent = open ? "收起设置" : "更多设置";
}

function openAlbum(id) {
  S.currentAlbum = id;
  S.view = "detail";
  S.filter = "all";
  S.statKind = null;
  if (isNarrow()) setSidebar(false);
  renderMenu();
  renderDetail();
}


function trackFixLabel(t) {
  const issue = (t.issues || []).find(i => i.fix && !i.manual && i.fix !== "download_lyric" && i.fix !== "replace_lyric") || {};
  const byAction = {
    rename_lrc: "重命名歌词",
    adopt_named_lrc: "改用同名歌词",
    rename_audio: "重命名音频",
    fix_lrc_meta: "补齐抬头",
    fix_tags: "修复标签",
    merge_bilingual: "整理双语",
    convert_encoding: "修复编码",
    repair_timeline: "修复时间轴",
    adopt_lrc: "配对歌词",
    to_simplified: "转简体",
    to_traditional: "转繁体",
  };
  const byCode = {
    tag_mismatch: "修复标签",
    lrc_no_title: "补齐抬头",
    bilingual_unmerged: "整理双语",
    lyric_duplicated: "整理重复行",
    encoding_bad: "修复编码",
    timeline_invalid: "修复时间轴",
    filename_mismatch: "重命名歌词",
    lrc_orphan: "配对歌词",
    traditional_text: "转简体",
  };
  return byAction[issue.fix] || byCode[issue.code] || "修复此问题";
}

function trackActionPlan(t, opts) {
  const q = opts || {};
  const inst = !!(t.manual && t.manual.instrumental);
  const hasLrc = !!(t.lrc_name || t.lrc_path);
  const hasInline = !!(t.inline_key || (t.issues || []).some(i => i.code === "inline_mismatch" || i.code === "inline_only"));
  const fixable = hasFixable(t);
  const fixIssue = (t.issues || []).find(i => i.fix && !i.manual && i.fix !== "download_lyric" && i.fix !== "replace_lyric") || null;
  const fixCode = fixIssue ? fixIssue.code : "";
  const needsReplace = (t.issues || []).some(i => i.code === "lrc_wrong" || i.fix === "replace_lyric");
  const compareBad = !!(t.compare && ["doubt", "text_wrong", "axis_short"].includes(t.compare.verdict));
  let primary;
  if (!hasLrc && !inst) primary = { act: "cand", label: "智能匹配", title: "这首歌没有歌词，先检索候选" };
  else if (needsReplace) primary = { act: "cand", label: "智能匹配", title: "当前歌词疑似错配，重新检索候选" };
  else if (fixable) primary = { act: "fix", label: trackFixLabel(t), title: "只按这首歌当前的问题做本地修复", code: fixCode };
  else if (compareBad) primary = { act: "preview", label: "预览对比", title: "查看本地歌词与平台差异" };
  else primary = { act: "play", label: "试听核对", title: "边听边核对歌词时间轴" };
  let secondary = null;
  if (hasLrc) {
    if (primary.act === "play") secondary = { act: "preview", label: "预览", title: "查看当前 .lrc 内容" };
    else secondary = { act: "play", label: "试听核对", title: "边听边核对歌词时间轴" };
  }
  const more = [];
  const seen = new Set([primary.act, secondary && secondary.act].filter(Boolean));
  const add = (act, label, title, disabled, code) => {
    if (seen.has(act)) return;
    seen.add(act);
    more.push({ act, label, title, disabled: !!disabled, code: code || "" });
  };
  add("cand", "智能匹配", "多源检索并评估歌词");
  if (fixable) add("fix", "修复", "按当前问题做本地修复", false, fixCode);
  if (hasLrc) add("inwrite", "写入内嵌", "把同名 .lrc 写入音频内嵌歌词，会先备份并确认");
  if (hasInline) add("inexport", "导出 lrc", "把音频内嵌歌词导出成同名 .lrc");
  add("preview", "预览", "查看当前 .lrc 内容");
  add("edit", "编辑", "编辑当前 .lrc 并保存");
  add("play", "试听核对", "边听边核对歌词时间轴");
  add("inst", inst ? "取消纯音乐" : "标纯音乐", inst ? "取消纯音乐标记" : "纯音乐：写占位歌词；若已有错配歌词会先备份再替换为占位，不再按缺歌词处理");
  add("perf", t.perfect ? "取消已处理" : "标已处理", "歌词文件不变就不再处理这首歌");
  if (t.notbilingual || (t.issues || []).some(i => i.code === "bilingual_unmerged")) {
    add(t.notbilingual ? "unnb" : "nb", t.notbilingual ? "取消非双语" : "不是双语", "这首的中英同行不是译文，标记后不再报双语未整理");
  }
  if (q.showAlbum && t.album_id) add("album", "查看专辑", "打开这首歌所属的专辑");
  if (S.config.rename_audio_with_lrc && t.tag_title) add("renaudio", "重命名音频", "按音频元数据的「音轨号 - 歌名 - 歌手」重命名；文件名已一致时跳过");
  add("meta", "编辑标签", "只改这一首的标题/演唱者/专辑/专辑艺人/轨号；写入前备份，不动其他曲目");
  add("tag", "刮削标签", "用平台专辑元数据写专辑/演唱者，并嵌入封面；不改歌词");
  return { primary, secondary, more, hasLrc, inst, fixable };
}

function trackActionButtons(t, dataAttr, opts) {
  const plan = trackActionPlan(t, opts);
  const btn = (x, primary) =>
    `<button class="btn small ${primary ? "primary-ghost" : "ghost"}" ${dataAttr}="${x.act}" data-track="${esc(t.id)}"${x.code ? ` data-code="${esc(x.code)}"` : ""}${x.disabled ? " disabled" : ""}${x.title ? ` title="${esc(x.title)}"` : ""}>${x.label}</button>`;
  const all = [plan.primary, plan.secondary, ...plan.more].filter(Boolean);
  return all.map((x, i) => btn(x, i === 0)).join("");
}

function albumTrackToolsHtml(t) {
  return trackActionButtons(t, "data-act", { showAlbum: false });
}

function albumTrackCardHtml(t, al) {
  const st = ({ bad: "严重", warn: "警告", ok: "正常" })[t.status] || esc(t.status || "");
  const meta = [];
  if (t.duration) meta.push(Number(t.duration).toFixed(0) + "s");
  if (t.title) meta.push(esc(t.title));
  if (t.artist_raw && t.artist_raw !== al.artist) meta.push("艺人 " + esc(t.artist_raw));
  if (t.compare && t.compare.verdict) {
    const verdict = {
      same: "与平台一致", local_better: "本地更优", remote_better: "平台更优",
      text_wrong: "正文不符", doubt: "存疑", axis_ok: "时间轴达标", axis_short: "时间轴偏短"
    }[t.compare.verdict] || t.compare.verdict;
    const color = ["doubt", "text_wrong", "axis_short"].includes(t.compare.verdict) ? "var(--amber)" : "var(--muted)";
    meta.push(`<span title="${esc(t.compare.detail || "")}" style="color:${color}">已比对：${esc(verdict)}</span>`);
  }
  if (t.instrumental) meta.push("纯音乐");
  if (t.lyric_review) meta.push(`<span style="color:var(--amber)" title="${esc(t.lyric_review)}">待确认</span>`);
  if (t.perfect) meta.push('<span style="color:var(--lime)">已处理</span>');
  if (t.notbilingual) meta.push('<span style="color:var(--muted)" title="人工标记：这首不按双语处理">非双语</span>');
  if (t.verify && ["ok", "warn", "wrong"].includes(t.verify.status)) {
    const vs = t.verify.status === "wrong" ? " 错配" : (t.verify.status === "warn" ? " 疑似" : "");
    meta.push(`<span style="color:${t.verify.status === "ok" ? "var(--lime)" : "var(--amber)"}">已核对${vs} ${Math.round((t.verify.sim || 0) * 100)}%</span>`);
  }
  const safeIssues = t.issues || [];
  const issues = safeIssues.length ? `<div class="album-issues">${safeIssues.map(i =>
    `<span class="issue ${i.level === "high" ? "bad" : ""}${i.level === "info" ? " info" : ""}" title="${esc(i.detail)}">${i.level === "info" ? "提醒 · " : ""}${esc(i.label || i.code)}<small> · ${esc(i.detail)}</small></span>`).join("")}</div>`
    : '<div class="sr-sub muted">无问题</div>';
  const disc = (al.discs || 0) > 1 ? `<small class="muted">CD${t.disc || 1} · ${esc(t.track_no || "")}　</small>` : "";
  return `<div class="stat-row album-track">
    <div class="sr-check"><input type="checkbox" data-tk="${t.id}" ${S.selTracks.has(t.id) ? "checked" : ""} aria-label="选择 ${esc(t.name)}"></div>
    <div class="sr-main">
      <div class="sr-name">${disc}${esc(t.name)}</div>
      <div class="sr-sub">${meta.join(" · ")}</div>
      ${issues}
    </div>
    <div class="sr-mid"><span class="sr-status"><span class="status-dot ${esc(t.status)}"></span>${esc(st)}</span></div>
    <div class="sr-tools">${albumTrackToolsHtml(t)}</div>
  </div>`;
}

function albumDetailPlan(al) {
  const ui = albumUiState(al);
  let primary, secondary = null;
  if (!ui.matched) {
    primary = { act: "autoresolve", label: "匹配专辑", title: "只建立平台专辑映射，不下载歌词" };
    // 未匹配也保留下载入口：先选平台专辑（元数据），再进入歌词预览。
    secondary = { act: "dlalbum", label: "下载歌词", title: "先选平台专辑（元数据），再进入歌词预览；确认后才写盘" };
  } else {
    primary = {
      act: "dlalbum",
      label: ui.missing ? `下载歌词（补缺 ${ui.missing} 首）` : "下载歌词",
      title: "按整张专辑生成补缺与差异预览；已有且差异不大的歌词默认保留，确认后才写盘",
    };
    secondary = { act: "verifyalbum", label: "核对歌词", title: "只读核对，不改文件" };
  }
  const more = [];
  const seen = new Set([primary.act, secondary && secondary.act].filter(Boolean));
  const add = (act, label, title, disabled) => {
    if (seen.has(act)) return;
    seen.add(act);
    more.push({ act, label, title, disabled: !!disabled });
  };
  add("versions", "手动选版本", "从平台候选挑一个版本，只建立映射；要下载再点「下载歌词」");
  add("tagalbum", "刮削标签与封面", "先读取平台结果，逐首确认/修改后再写入；不改歌词");
  if (ui.fixable) add("fixalbum", `修复本专辑（${ui.fixable} 首）`, "只做本地确定性修复");
  add("verifyalbum", "核对歌词", "只读核对，不改文件");
  if (ui.matched) add("redownloadalbum", "强制重新下载", "覆盖整张专辑的非锁定歌词；先在预览里确认", false);
  if (ui.matched) add("unmatchalbum", "取消匹配", "清除平台匹配，恢复为未匹配；不动音频标签和歌词");
  return { primary, secondary, more };
}

function renderDetail() {
  setPager("");
  const al = (S.lib.albums || []).find(a => a.id === S.currentAlbum);
  if (!al) { S.view = "albums"; return renderGrid(); }
  $("#mainView").innerHTML = `
    <div class="detail-head">
      ${al.cover ? `<img src="${mediaUrl(al.cover)}" onerror="this.style.display='none'">` : ""}
      <div>
        <h2>${esc(al.name)} ${albumStateTags(al)}</h2>
        <p>${esc(al.artist)} · ${al.stats.tracks} 首${(al.discs || 0) > 1 ? ` · ${al.discs} 碟（已合并不拆分）` : ""} · ${al.stats.missing} 首缺歌词 · ${al.stats.issues} 处问题</p>
        ${(al.songs_total || 0) > 0 && al.stats.tracks > al.songs_total ? `<p style="font-size:12px;color:var(--amber);margin:2px 0 0">提醒：本地 ${al.stats.tracks} 首，平台专辑 ${al.songs_total} 首；多出的 ${al.stats.tracks - al.songs_total} 首没有平台槽位，不会按歌名换源。</p>` : ""}
        ${al.name_source ? `<p class="muted" style="font-size:12px">专辑名来源：${esc(al.name_source)}${al.platform_id ? " · id " + esc(al.platform_id) : ""}${al.year ? " · " + al.year : ""}${al.dir_name && al.dir_name !== al.name ? `｜文件夹名：${esc(al.dir_name)}` : ""}</p>` : ""}
        <p class="muted" style="font-size:12px">${esc(al.dir || al.path || "")}</p>
      </div>
      <div class="spacer"></div>
      <div class="detail-actions-wrap">
        <button class="btn small ghost" data-act="back">← 返回专辑</button>
        ${(() => {
          const plan = albumDetailPlan(al);
          const all = [plan.primary, plan.secondary, ...plan.more].filter(Boolean);
          return `<div class="row-actions">${all.map((x, i) =>
            `<button class="btn small ${i === 0 ? "primary" : "ghost"}" data-act="${x.act}"${x.disabled ? " disabled" : ""}${x.title ? ` title="${esc(x.title)}"` : ""}>${x.label}</button>`).join("")}</div>`;
        })()}
      </div>
    </div>
    <div class="stat-list album-track-list">
      ${(al.tracks || []).map(t => albumTrackCardHtml(t, al)).join("")}
    </div>`;
  $$("#mainView [data-act]").forEach(b => b.addEventListener("click", () => {
    const act = b.getAttribute("data-act");
    if (act === "back") { S.view = "albums"; S.currentAlbum = null; S.selTracks.clear(); S.filter = "all"; S.statKind = null; renderMain(); }
    else if (act === "dlalbum") openAlbumPlan([al.id], false, "download");
    else if (act === "redownloadalbum") downloadAlbumFlow(al.id, { forceAll: true });
    else if (act === "autoresolve") autoMatchAlbum(al);
    else if (act === "confirmalbum") confirmAlbumSuggestion(al);
    else if (act === "versions") openVersions(al.id, { matchOnly: true });
    else if (act === "unmatchalbum") unmatchAlbum(al);
    else if (act === "fixalbum") fixAlbum(al);
    else if (act === "tagalbum") scrapeAlbumTags([al.id]);
    else if (act === "verifyalbum") verifyContent([al.id]);
    else if (act === "cand") openCandidates(b.getAttribute("data-track"));
    else if (act === "preview") previewTrack(b.getAttribute("data-track"));
    else if (act === "edit") openEditor(b.getAttribute("data-track"));
    else if (act === "play") playTrack(b.getAttribute("data-track"));
    else if (act === "fix") fixTrackCode(b.getAttribute("data-track"), b.getAttribute("data-code"));
    else if (act === "inwrite") inlineWrite(b.getAttribute("data-track"));
    else if (act === "inexport") inlineExport(b.getAttribute("data-track"));
    else if (act === "inst" || act === "uninst") {
      const id = b.getAttribute("data-track"), current = trackById(id);
      flagTrack(id, "instrumental", act === "uninst" ? false : !(current && current.manual && current.manual.instrumental));
    } else if (act === "perf" || act === "unperf") {
      const id = b.getAttribute("data-track"), current = trackById(id);
      flagTrack(id, "perfect", act === "unperf" ? false : !(current && current.perfect));
    }
    else if (act === "nb") flagTrack(b.getAttribute("data-track"), "notbilingual", true);
    else if (act === "unnb") flagTrack(b.getAttribute("data-track"), "notbilingual", false);
    else if (act === "tag") scrapeTrackTags(b.getAttribute("data-track"));
    else if (act === "renaudio") renameAudioTrack(b.getAttribute("data-track"));
    else if (act === "meta") openTrackMetaEditor(trackById(b.getAttribute("data-track")), null);
  }));
  $$("#mainView [data-tk]").forEach(box => box.addEventListener("change", () => {
    const tid = box.getAttribute("data-tk");
    if (box.checked) S.selTracks.add(tid); else S.selTracks.delete(tid);
    updateSelInfo();
  }));
}

/* ---------------- 动作 ---------------- */
function confirmDo(title, bodyHtml, okText, onOk) {
  // 统一确认框：只能点「关闭」或点确认按钮关掉（1.8.31 起遮罩点击一律不关）
  showModal(title, "", `
    <div class="hint" style="font-size:14px;line-height:1.8">${bodyHtml}</div>
    <div class="cand-foot" style="margin-top:14px">
      <button class="btn small ghost" data-cfm="no">取消</button>
      <button class="btn small primary" data-cfm="yes">${esc(okText || "确定")}</button>
    </div>`);
  $$("#modalBody [data-cfm]").forEach(b => b.addEventListener("click", () => {
    const yes = b.getAttribute("data-cfm") === "yes";
    hideModal();
    if (yes) onOk();
  }));
}

function trackById(id) {
  for (const a of (S.lib.albums || [])) {
    const t = (a.tracks || []).find(x => x.id === id);
    if (t) return t;
  }
  return S.tracks[id] || { id };
}

async function inlineWrite(tid) {
  const t = trackById(tid);
  if (!t) return;
  if (!(t.lrc_name || t.lrc_path)) {
    toast("这首没有同名 .lrc，没有可写入的歌词：先下载或导入一份 .lrc", "err");
    return;
  }
  if (t.tag_writable === false) {
    toast("这个音频格式暂不支持写入内嵌歌词（支持 FLAC / MP3），可以改用「导出 lrc」反向同步", "err");
    return;
  }
  const dry = dryRunNow();
  const hasInline = !!t.inline_key || (t.issues || []).some(i => i.code === "inline_mismatch");
  confirmDo("写入音频内嵌歌词",
    `${hasInline ? "音频<b>已有内嵌歌词</b>，本次会替换它。" : "音频<b>目前没有内嵌歌词</b>，本次会新写入一份。"}<br>
     写入内容 = 当前同名 .lrc（<code>${esc(t.lrc_name || "")}</code>）：所有键名里带 <code>LYRIC</code> 的字段
     （<code>LYRICS</code>、<code>LYRIC</code>、<code>UNSYNCEDLYRICS</code>、<code>SYNCEDLYRICS</code>、
     自定义 <code>LYRICS-*</code> 等）全部清掉，最后只保留<strong>一份 LYRICS</strong>。
     作词人 <code>LYRICIST</code> 属于人员信息，会保留。<br>
     写入前会先在原目录留底，写完读回校验，校验不过自动还原；写入中途中断不会写坏原文件，通过后留底即删。<br>
     ${dry ? "<span style=\'color:var(--amber)\'>注意：当前勾选了「仅预检不写入」，本次只会预检，不会真的写入。</span>" : ""}`,
    "确认写入", async () => {
      try {
        const r = await api("/api/fix", {
          method: "POST",
          body: JSON.stringify(withDryRun({ ids: [tid], actions: ["write_inline_lyrics"],
            force_actions: ["write_inline_lyrics"], force: true,
            overwrite: true, title: "写入音频内嵌歌词" })),
        });
        if (r && r.id) watchJob(r);
        toast("已提交：写入音频内嵌歌词", "ok");
      } catch (e) { toast("提交失败：" + e.message, "err"); }
    });
}

async function inlineExport(tid) {
  const t = trackById(tid);
  const hasLrc = !!(t.lrc_name || t.lrc_path);
  const dry = dryRunNow();
  confirmDo("内嵌歌词导出为 .lrc",
    `将把音频里内嵌的歌词导出成与音频同名的 .lrc。
     ${hasLrc ? `<br><strong style="color:var(--amber)">同名 .lrc「${esc(t.lrc_name || "")}」已存在，继续会覆盖它</strong>（覆盖前自动备份原文件）。`
             : "<br>当前没有同名 .lrc，会新建一份。"}
     <br>${dry ? "<span style=\'color:var(--amber)\'>注意：当前勾选了「仅预检不写入」，本次只会预检。</span>" : ""}`,
    hasLrc ? "确认覆盖并导出" : "确认导出", async () => {
      try {
        const r = await api("/api/fix", {
          method: "POST",
          body: JSON.stringify(withDryRun({ ids: [tid], actions: ["export_inline_lyrics"],
            overwrite: true, title: "内嵌歌词导出" })),
        });
        if (r && r.id) watchJob(r);
        toast("已提交：内嵌歌词导出", "ok");
      } catch (e) { toast("提交失败：" + e.message, "err"); }
    });
}

async function flagTrack(id, flag, value) {
  try {
    const r = await api("/api/track/flag", {
      method: "POST", body: JSON.stringify(withDryRun({ id, flag, value }))
    });
    toast(r.message || "已更新标记", "ok");
    if (r.track) patchLocalTrack(r.track);
    if (S.view === "detail") renderDetail();
    renderMain();
    refreshData();
  } catch (e) {
    toast("标记失败：" + e.message, "err");
  }
}

function localActionsFor(track) {
  const acts = new Set();
  // 「修复」只做本地确定性改动：下载/替换歌词属于下载确认流程，不能混进来。
  // manual 的问题（内嵌写入 / 内嵌导出）也不进「修复」，必须单独确认。
  (track.issues || []).forEach(i => {
    if (!i.fix || i.manual) return;
    if (i.fix === "download_lyric" || i.fix === "replace_lyric") return;
    acts.add(i.fix);
  });
  if (!S.config.rename_audio_with_lrc) acts.delete("rename_audio");
  return Array.from(acts);
}

function hasFixable(track) {
  // 「重命名音频」开关没开时不算可修复：后端本来就会跳过它，
  // 按钮却还能点，点了只会在明细里留一条 skipped，很容易让人以为点了没生效。
  // manual 的内嵌动作也不进这里：它们有独立按钮，要单独确认。
  return (track.issues || []).some(i => i.fix && i.fix !== "download_lyric" && i.fix !== "replace_lyric" && !i.manual
    && !(i.fix === "rename_audio" && !S.config.rename_audio_with_lrc));
}

function dryRunNow() {
  // 以页面勾选框为准：以前任务只读 S.dryRun，勾选/取消的事件一旦没同步，
  // 就会出现「没勾选仅预检、结果却还是仅预检没写入」。
  const el = $("#dryRun");
  return el ? !!el.checked : !!S.dryRun;
}

function withDryRun(body) {
  // 必须显式传：后端 /api/fix 等接口默认是预检，
  // 以前不勾「仅预检不写入」时不带这个字段 → 后端按预检跑，界面却提示修复成功。
  body.dry_run = dryRunNow();
  // 所有写歌词的接口统一带上当前简繁/中英/抬头设置，避免手动与自动各走一套。
  if (S.zhMode) body.zh = S.zhMode;
  if (S.bi) body.bi = S.bi;
  if (!("fill_meta" in body)) body.fill_meta = true;
  return body;
}

// 任务条已经嵌进正文（不再是底部浮层），正文不再需要为它预留高度。
function syncJobbarSpace() {
  document.documentElement.style.setProperty("--jobbar-h", "0px");
}

async function startJob(promise, desc, onDone) {
  try {
    const job = await promise;
    if (job && job.id) watchJob(job, false, onDone);
    return job;
  } catch (e) {
    toast(desc + "： " + e.message, "err");
  }
}

// 查询类任务（候选/专辑版本/下载预览）提交后秒回，结果放在 job.summary。
// 这个函数提交任务、等它跑到终态，再把 summary 交给调用方渲染弹窗。
// 与通用的 watchJob 不同：它返回 Promise，便于沿用原有的 async/await 渲染流程。
function runQueryJob(promise, desc, request) {
  return new Promise((resolve) => {
    promise.then(job => {
      if (!job || !job.id) return resolve({ __error__: desc + "：任务未创建" });
      // 弹窗在任务创建前就已关闭：立刻取消，别让任务条空转。
      if (request && !isCurrentModalRequest(request)) {
        api("/api/job/cancel", { method: "POST", body: JSON.stringify({ id: job.id }) }).catch(() => {});
        return resolve({ __error__: "任务已取消" });
      }
      trackModalJob(request, job.id);
      watchJob(job, true, (j) => {
        if (j.status === "error") {
          const logs = j.logs || [];
          const last = [...logs].reverse().find(l => l.level === "error" || l.l === "error");
          resolve({ __error__: (last && (last.m || last.message || last.msg)) || j.stage || j.message || desc + "：任务失败" });
        } else if (j.status === "cancelled") {
          resolve({ __error__: "任务已取消" });
        } else {
          resolve(j.summary || {});
        }
      });
    }).catch(e => resolve({ __error__: desc + "： " + e.message }));
  });
}

async function resolveAlbums(ids, force) {
  if (!ids.length) return toast("请先选择专辑", "err");
  // 改为后台任务：后端在单次请求里串行访问外部平台，专辑多时会被飞牛网关
  // 超时掐断（504），前端拿到的不是 JSON 而是网关错误页。任务化后接口秒回，
  // 进度在任务条显示，完成提示由 watchJob 按 summary 定制。
  await startJob(api("/api/albums/resolve", {
    method: "POST",
    body: JSON.stringify({ album_ids: ids, force: !!force }),
  }), "自动匹配专辑");
}

/* 专辑级匹配不到时的兜底：按专辑范围逐首检索候选，只补缺歌词，已有 .lrc 一律保留。 */
async function fallbackAlbumTracks(albumIds) {
  if (!albumIds || !albumIds.length) return;
  try {
    await startJob(api("/api/download", {
      method: "POST",
      body: JSON.stringify(withDryRun({ album_ids: albumIds, mode: "missing" })),
    }), "单曲匹配歌词");
  } catch (e) {
    toast("单曲匹配提交失败：" + e.message, "err");
  }
}

async function verifyContent(ids, trackIds) {
  try {
    const body = trackIds && trackIds.length ? { ids: trackIds } : (ids && ids.length ? { album_ids: ids } : {});
    const job = await api("/api/verify", {
      method: "POST",
      body: JSON.stringify(body),
    });
    if (job && job.id) watchJob(job);
  } catch (e) {
    toast(e.message, "err");
  }
}

async function quickFix(codes, ids, extra, trackIds) {
  const scope = {};
  if (trackIds && trackIds.length) scope.ids = trackIds;
  else if (ids && ids.length) scope.album_ids = ids;
  else if (S.selArtists.size) scope.artist_ids = Array.from(S.selArtists);
  // 显式传当前勾选状态：漏传时后端一键修复默认预检，看起来就是「没勾也写不进去」
  scope.dry_run = dryRunNow();
  scope.zh = S.zhMode || "off";
  scope.bi = S.bi || "std";
  scope.fill_meta = true;
  if (extra) Object.assign(scope, extra);
  const body = Array.isArray(codes) ? Object.assign({ codes }, scope) : Object.assign({ code: codes }, scope);
  try {
    const job = await api("/api/fix/quick", {
      method: "POST", body: JSON.stringify(body),
    });
    if (job && job.id) watchJob(job);
  } catch (e) {
    toast(e.message, "err");
  }
}

async function batchFixTracks(codes, onlyIds) {
  const ids = onlyIds || selectedTrackIds();
  if (!ids.length) return toast("先勾选或全选曲目", "err");
  await quickFix(codes, [], { zh: S.zhMode }, ids);
}

async function batchFixAlbums(ids) {
  if (!ids.length) return toast("请先勾选专辑", "err");
  const albums = (S.lib.albums || []).filter(a => ids.includes(a.id));
  const tids = [];
  for (const al of albums) {
    (al.tracks || []).forEach(t => {
      if (localActionsFor(t).length) tids.push(t.id);
    });
  }
  if (!tids.length) return toast("选中的专辑没有可本地修复的问题");
  // 不再把整张专辑的动作并集发给后端：每首歌按自己的 issue 决定修复动作，
  // 避免一首歌的 replace_lyric 被套到整张专辑。
  await startJob(api("/api/fix", {
    method: "POST", body: JSON.stringify(withDryRun({ ids: tids }))
  }), "批量修复");
}

async function matchAlbums(ids) {
  if (!ids.length) return toast("请先勾选专辑", "err");
  const unmatched = ids.map(albumById).filter(al => al && !albumIsMatched(al)).map(al => al.id);
  if (!unmatched.length) {
    return toast(`已匹配${albumPlatformLabel(albumById(ids[0]))} · ${albumById(ids[0]) && albumById(ids[0]).name || ""}；要换版本请用「手动匹配专辑」`);
  }
  // 卡片「匹配专辑」= 自动匹配逻辑：不再先弹版本列表，直接搜最佳结果并记录。
  await resolveAlbums(unmatched, true);
}

// 「待确认」徽标旁的一键确认：直接采用自动匹配留下的建议版本，
// 只写专辑映射（manual=true），不下载歌词、不写标签。
async function confirmAlbumSuggestion(al) {
  if (!al || al.state !== "review" || !al.suggest) return toast("没有可确认的建议版本", "err");
  if (!al.platform_id || !al.name_source) {
    return toast("建议版本缺少平台信息，请点「手动选版本」重新选一次", "err");
  }
  try {
    await api("/api/album/name", { method: "POST", body: JSON.stringify({
      album_id: al.id,
      name: al.suggest,
      artist: al.artist || "",
      year: al.year || 0,
      source: al.name_source,
      album_meta_id: al.platform_id,
      tracks_total: al.tracks_total || 0,
      score: al.meta_score || 0,
      title_rate: al.title_rate || 0,
      download: false,
    }) });
    toast(`已确认匹配「${al.suggest}」`);
    await loadLibrary();
    renderMain();
  } catch (e) {
    toast("确认失败：" + (e.message || "请求失败"), "err");
  }
}

async function autoProcessAlbums(ids, label) {
  if (!ids.length) return toast("请先勾选专辑", "err");
  const body = withDryRun({
    local_fix: true,
    download: true,
    tag_fix: false,
    album_match: true,
    instrumental: true,
    fill_meta: true,
    zh_convert: S.zhMode === "t2s",
    zh: S.zhMode,
    bi: S.bi || "std",
    album_ids: ids,
    title: label || `自动处理（${ids.length} 张专辑）`,
  });
  await startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }), label || `自动处理 ${ids.length} 张专辑`);
}

async function previewAlbumTags(albumId) {
  const al = (S.lib.albums || []).find(a => a.id === albumId);
  if (!al) return toast("专辑不存在", "err");
  let d;
  try {
    d = await api("/api/album/tag/preview?album_id=" + encodeURIComponent(albumId));
  } catch (e) {
    return toast("读取刮削结果失败：" + e.message, "err");
  }
  openAlbumTagPreview(al, d);
}

async function scrapeAlbumTags(ids) {
  if (!ids.length) return toast("请先勾选专辑", "err");
  // 单张专辑先展示刮削结果，用户确认/修改后再写；批量仍走原来的直接刮削。
  if (ids.length === 1) return previewAlbumTags(ids[0]);
  const label = `刮削标签与封面（${ids.length} 张专辑）`;
  const body = {
    local_fix: false, download: false, tag_fix: true, album_match: true,
    instrumental: false, fill_meta: true, album_ids: ids, title: label,
  };
  await startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }), label);
}

async function scrapeTrackTags(idOrIds) {
  const ids = Array.isArray(idOrIds) ? idOrIds : (idOrIds ? [idOrIds] : []);
  if (!ids.length) return;
  const label = `刮削标签与封面（${ids.length} 首）`;
  const body = {
    local_fix: false, download: false, tag_fix: true, album_match: true,
    instrumental: false, fill_meta: true, ids, title: label,
  };
  await startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }), label);
}

// 专辑版本弹窗的手动查询条：失败时也要保留，用户能直接改名字重试。
function versionSearchHtml(v) {
  const q = v || {};
  const plat = ["all", "qq", "netease"].includes(q.platforms) ? q.platforms : "all";
  return `<div class="vsearch">
    <div class="hint">名字不对、或者平台上换了名字？直接改下面两个框，手动再查一次（留空 = 用本地标签里的名字）。</div>
    <div class="vsearch-row">
      <label class="vfield"><span class="vlabel">专辑名</span><input id="mVName" type="text" placeholder="专辑名，如 光辉岁月-二十周年精选" value="${esc(q.name || "")}"></label>
      <label class="vfield"><span class="vlabel">歌手</span><input id="mVArtist" type="text" placeholder="歌手，如 BEYOND" value="${esc(q.artist || "")}"></label>
      <label class="vfield"><span class="vlabel">查询平台</span><select id="mVPlat">
        <option value="all"${plat === "all" ? " selected" : ""}>两个平台都查</option>
        <option value="qq"${plat === "qq" ? " selected" : ""}>只查 QQ音乐</option>
        <option value="netease"${plat === "netease" ? " selected" : ""}>只查 网易云</option>
      </select></label>
      <button class="btn small primary" id="mVGo">手动查询</button>
    </div>
  </div>`;
}

function bindVersionSearch(albumId, q2) {
  const goBtn = $("#mVGo");
  if (!goBtn) return;
  goBtn.addEventListener("click", () => {
    const name = ($("#mVName") && $("#mVName").value || "").trim();
    const who = ($("#mVArtist") && $("#mVArtist").value || "").trim();
    const plat = ($("#mVPlat") && $("#mVPlat").value) || "all";
    if (!name && !who) return toast("先填一个专辑名或歌手名", "err");
    openVersions(albumId, { album_name: name, artist: who, platforms: plat, matchOnly: q2.matchOnly });
  });
  ["mVName", "mVArtist"].forEach(id => {
    const el = $("#" + id);
    if (el) el.addEventListener("keydown", ev => { if (ev.key === "Enter") goBtn.click(); });
  });
}

// 取消专辑的平台匹配：只清匹配元数据，不动音频标签/歌词/扫描分组。
// 若这张卡是同平台合并出来的，把被合并的 album_id 一起清掉，否则其中一张
// 仍留着旧匹配，重新打开又会合回来。
async function unmatchAlbum(al) {
  if (!al) return;
  const ids = [al.id].concat((al.merged_ids || []).map(String).filter(Boolean));
  confirmDo("取消匹配", `确定取消「${esc(al.name || "")}」的平台匹配吗？<br>
    只清除平台映射，恢复为未匹配状态；<b>不会</b>改动音频标签、歌词或已写入的封面，之后可重新选版本。`, "取消匹配", async () => {
    try {
      await api("/api/album/unmatch", { method: "POST", body: JSON.stringify({ ids }) });
      toast("已取消匹配");
      await loadLibrary();
      renderMain();
    } catch (e) {
      toast("取消匹配失败：" + e.message, "err");
    }
  });
}

async function openVersions(albumId, opts) {
  const al = (S.lib.albums || []).find(a => a.id === albumId) || {};
  const q2 = opts || {};
  const sub = `本地 ${al.stats ? al.stats.tracks : ""} 首 · 文件夹「${al.dir_name || ""}」 · ${q2.matchOnly ? "选定后只建立平台映射" : "先选平台专辑（元数据），再进入歌词预览"}`;
  const request = showModal(q2.matchOnly ? "手动匹配专辑" : "选择平台专辑并下载歌词", sub,
            '<div class="empty"><span class="spin"></span>正在查平台上的各个版本并比对曲目…</div>');
  const qs = ["album_id=" + encodeURIComponent(albumId)];
  if (q2.album_name) qs.push("album_name=" + encodeURIComponent(q2.album_name));
  if (q2.artist) qs.push("artist=" + encodeURIComponent(q2.artist));
  if (q2.platforms) qs.push("platforms=" + encodeURIComponent(q2.platforms));
  try {
    // 专辑版本查询改为后台任务，避免网关 504；结果从 job.summary 取回。
    const d = (await runQueryJob(api("/api/album/versions?" + qs.join("&")), "查询专辑版本", request)) || {};
    if (!isCurrentModalRequest(request)) return;
    if (d.__error__) {
      $("#modalBody").innerHTML = versionSearchHtml({
        name: q2.album_name || al.name || "",
        artist: q2.artist || al.artist || "",
        platforms: q2.platforms || "all",
      }) + `<div class="empty">版本查询失败：${esc(d.__error__)}</div>`;
      bindVersionSearch(albumId, q2);
      return;
    }
    // 后端在专辑已不在曲库时会返回 versions=null；直接读 .length 会抛
    // “Cannot read properties of null (reading 'length')”，这里统一兜成空数组。
    const versions = Array.isArray(d && d.versions) ? d.versions : [];
    const artistAlbums = Array.isArray(d && d.artist_albums) ? d.artist_albums : [];
    const localCount = Number((d && d.local_count) || 0);
    const cur = d.current && d.current.name || "";
    const pickVersion = async (v) => {
      try {
        toast("正在记录平台专辑匹配…");
        const r = await api("/api/album/name", { method: "POST", body: JSON.stringify({
          album_id: albumId, name: v.name, artist: v.artist, year: v.year,
          source: v.source, album_meta_id: v.id, tracks_total: v.tracks_total,
          score: v.score || 0, title_rate: v.title_rate || 0,
          download: false,
        }) });
        if (!isCurrentModalRequest(request)) return;
        hideModal();
        const afterClose = modalRequestSeq;
        await loadLibrary(); renderMain();
        const base = `已设为「${v.name}」${v.year ? "（" + v.year + "）" : ""}${r.songs ? " · 平台曲目 " + r.songs : ""}`;
        toast(base);
        // 曲库刷新期间若已打开其它弹窗，旧选版流程不得再抢回弹窗。
        if (!q2.matchOnly && afterClose === modalRequestSeq) previewAlbumDownload(albumId, {});
      } catch (e) {
        toast("设置失败：" + e.message, "err");
      }
    };
    let html = "";
    if (d.error) html += `<div class="empty">${esc(d.error)}</div>`;
    html += versionSearchHtml({
      name: q2.album_name || d.query || d.hint || al.name || "",
      artist: q2.artist || d.artist || al.artist || "",
      platforms: q2.platforms || "all",
    });
    if (!versions.length) {
      html += `<div class="empty">没找到名字对得上的专辑，上面可以手动改名字再查一次；也可以不走专辑匹配，直接按这张专辑的曲目逐首查询并下载歌词。
        <div style="margin-top:10px"><button class="btn small primary" id="vTrackFallback">按单曲逐首匹配歌词</button></div></div>`;
    }
    html += versions.map((v, i) => {
      const hitLine = v.has_detail
        ? `本地命中 ${v.title_hits}/${localCount} 首 · 平台共 ${v.tracks_total} 首`
        : `平台未提供曲目列表（仅按名字与曲目数估算，平台 ${v.tracks_total} 首）`;
      const diff = (v.songs_only_local || []).length
        ? `<div class="hint">本地多出（平台这张没有）：${esc(v.songs_only_local.join("、"))}</div>` : "";
      const miss = (v.songs_only_remote || []).length
        ? `<div class="hint muted">平台多出（本地缺）：${esc(v.songs_only_remote.join("、"))}</div>` : "";
      const isCur = cur && cur === v.name;
      return `<div class="cand ${i === 0 ? "rec" : ""}">
        <div class="cand-head">
          <span class="src">${esc((v.sources && v.sources.length > 1 ? v.sources : [v.source]).join(" + "))}</span>
          ${i === 0 ? '<span class="rec-tag">推荐</span>' : ""}
          ${v.match_by === "tracks" ? '<span class="tag ok">按曲目表识别</span>' : ""}
          ${isCur ? '<span class="tag ok">当前</span>' : ""}
          <h4>${esc(v.name)}</h4>
          <span class="muted">${esc(v.artist)}${v.year ? " · " + v.year : ""}</span>
          <span class="score">匹配 <b>${v.score}</b> · 曲目 ${v.tracks_total}</span>
        </div>
        <div class="reasons"><span class="reason">${esc(hitLine)}</span></div>
        ${diff}${miss}
        <div class="preview">${esc((v.songs_sample || []).join(" / "))}</div>
        <div class="cand-foot">
          <button class="btn small primary" data-pick="${i}">${isCur ? "仍用这张" : (q2.matchOnly ? "用这张匹配" : "选这张并预览")}</button>
        </div>
      </div>`;
    }).join("");
    const others = artistAlbums.filter(a => !versions.some(
      v => String(v.id) === String(a.id) && v.source === a.source));
    if (others.length) {
      html += `<h4 class="modal-sec">该歌手的其它专辑（点「指定」直接拿来匹配本专辑）</h4>`
        + others.map((a, i) => `<div class="cand compact">
            <div class="cand-head"><span class="src">${esc(a.source)}</span>
              <h4>${esc(a.name)}</h4>
              <span class="muted">${esc(a.artist || "")}${a.year ? " · " + a.year : ""}${a.size ? " · " + a.size + " 首" : ""}</span>
            </div>
            <div class="cand-foot"><button class="btn small ghost" data-manual="${i}">指定</button></div>
          </div>`).join("");
    }
    html += `<div class="hint">同一张专辑的白金版/豪华版/再版曲目数不同，按上面「本地命中」挑最贴合的即可。${q2.matchOnly ? "选定后只记住平台专辑和曲目表，不下载歌词；需要歌词再点「预览补缺 / 整张预览」。" : "选定后进入下载预览，确认后才写盘。"}</div>`;
    $("#modalBody").innerHTML = html;
    bindVersionSearch(albumId, q2);
    const fbBtn = $("#vTrackFallback");
    if (fbBtn) fbBtn.addEventListener("click", () => {
      hideModal();
      fallbackAlbumTracks([albumId]);
    });
    $$("#modalBody [data-pick]").forEach(b => b.addEventListener("click", () =>
      pickVersion(versions[Number(b.getAttribute("data-pick"))] || {})));
    $$("#modalBody [data-manual]").forEach(b => b.addEventListener("click", () => {
      const a = others[Number(b.getAttribute("data-manual"))];
      pickVersion({ name: a.name, artist: a.artist, year: a.year, source: a.source,
                    id: a.id, tracks_total: a.size || 0, score: 0, title_rate: 0 });
    }));
  } catch (e) {
    if (!isCurrentModalRequest(request)) return;
    $("#modalBody").innerHTML = versionSearchHtml({
      name: q2.album_name || al.name || "",
      artist: q2.artist || al.artist || "",
      platforms: q2.platforms || "all",
    }) + `<div class="empty">版本查询失败：${esc(e.message)}</div>`;
    bindVersionSearch(albumId, q2);
  }
}

function albumById(id) {
  return (S.lib.albums || []).find(a => a.id === id) || null;
}

function albumIsMatched(al) {
  if (!al) return false;
  const st = al.state || "";
  return st === "auto" || st === "auto_version";
}

function albumPlatformLabel(al) {
  const s = (al && (al.name_source || al.source)) || "";
  return { qq: "QQ音乐", netease: "网易云" }[s] || s || "平台";
}

// 自动匹配专辑是长任务：后端每到一张专辑就往任务快照里追加 live_items，
// 这里把命中的专辑就地补到本地曲库并重绘当前列表。全程不弹 toast，
// 也不整库重新拉取，避免打断滚动、勾选和正在编辑的输入。
function applyLiveAlbumMatch(it) {
  const al = albumById(it && it.album_id);
  if (!al) return false;
  if (it.name) al.name = it.name;
  al.state = it.state || "auto";
  al.suggest = "";
  al.name_source = it.source || "";
  al.platform_id = it.platform_id || "";
  al.manual = !!it.manual;
  al.ambiguous = !!it.ambiguous;
  al.year = Number(it.year) || 0;
  al.tracks_total = Number(it.tracks_total) || 0;
  al.songs_total = Number(it.songs_total) || 0;
  al.version_count = Number(it.version_count) || 0;
  al.version_diff = Number(it.version_diff) || 0;
  return true;
}

function applyLiveResolveItems(j, w) {
  if (!j || !Array.isArray(j.live_items) || !j.live_items.length) return false;
  let changed = false;
  j.live_items.forEach(it => {
    const id = it && it.album_id;
    if (!id || w.liveSeen.has(id)) return;
    w.liveSeen.add(id);
    if (applyLiveAlbumMatch(it)) changed = true;
  });
  return changed;
}

function renderMainKeepScroll() {
  const view = $("#mainView");
  const top = view ? view.scrollTop : 0;
  renderMain();
  if (view) view.scrollTop = top;
}

function autoMatchAlbum(al) {
  if (!al) return toast("专辑不在当前曲库", "err");
  if (albumIsMatched(al)) {
    return toast(`已匹配${albumPlatformLabel(al)} · ${al.name || ""}${al.songs_total ? " · 平台 " + al.songs_total + " 首" : ""}`);
  }
  resolveAlbums([al.id], true);
}

function downloadAlbumFlow(albumId, opts) {
  const q = opts || {};
  const al = albumById(albumId);
  if (!al) return toast("专辑不在当前曲库", "err");
  // 未匹配：直接进版本列表，选完后直接进下载对比，不再多弹一层确认。
  if (!albumIsMatched(al)) return openVersions(albumId, {});
  return previewAlbumDownload(albumId, q);
}

// 预览失败不能只剩一句错误：保留重试和改选版本，用户不用关掉弹窗重走一遍。
function showPreviewError(title, albumId, q, msg) {
  showModal(title, "预览失败", `<div class="empty">${esc(msg)}</div>
    <div class="cand-foot">
      <button class="btn small primary" id="pvRetry">重试预览</button>
      <button class="btn small ghost" id="pvVersions">改选专辑版本</button>
    </div>`);
  const retry = $("#pvRetry");
  if (retry) retry.addEventListener("click", () => previewAlbumDownload(albumId, q));
  const vers = $("#pvVersions");
  if (vers) vers.addEventListener("click", () => openVersions(albumId, {}));
}

async function previewAlbumDownload(albumId, opts) {
  const q = opts || {};
  const title = q.forceAll ? "重新下载整张专辑歌词" : "下载整张专辑歌词";
  const request = showModal(title, "正在比对本地歌词和平台候选…",
            '<div class="empty"><span class="spin"></span>检索平台歌词，逐首生成差异，不会写盘…</div>');
  try {
    // 整张预览改为后台任务，避免网关 504；结果从 job.summary 取回。
    const d = await runQueryJob(api("/api/album/download/preview", {
      method: "POST",
      body: JSON.stringify({ album_id: albumId, force_all: !!q.forceAll }),
    }), "生成整张专辑预览", request);
    if (!isCurrentModalRequest(request)) return;
    if (d.__error__) {
      showPreviewError(title, albumId, q, d.__error__);
      return;
    }
    if (!d.matched) return openVersions(albumId, {});
    renderDownloadPreview(d, q);
  } catch (e) {
    if (!isCurrentModalRequest(request)) return;
    showPreviewError(title, albumId, q, e.message);
  }
}

function compareLyricLinesHTML(text, opts) {
  const q = opts || {};
  const raw = String(text || "").split(/\r?\n/).filter(s => s.trim() !== "");
  const timed = raw.some(s => /^\[\d{1,3}:\d{2}/.test(s.trim()));
  const rows = raw.map((line, i) => {
    line = line.trim();
    let time = "";
    let body = line;
    const m = line.match(/^\[(\d{1,3}):(\d{2})(?:[.:](\d{1,3}))?\](.*)$/);
    if (m) {
      const frac = (m[3] || "00").padEnd(3, "0").slice(0, 3);
      time = `${String(m[1]).padStart(2, "0")}:${m[2]}.${frac}`;
      body = m[4].trim();
    }
    if (!timed) time = `#${String(i + 1).padStart(2, "0")}`;
    return `<div class="compare-line"><span class="cl-time${timed ? "" : " no"}">${esc(time)}</span><span class="cl-text">${esc(body)}</span></div>`;
  }).join("");
  return `<div class="compare-lines">${rows || `<div class="compare-line"><span class="cl-text">${esc(q.empty || "没有内容")}</span></div>`}</div>`;
}

function pvTrackMeta(it) {
  const a = it.action || "";
  if (a === "download") return { label: "缺歌词", cls: "ok" };
  if (a === "cover") {
    if (it.diff && it.diff.upgrade) return { label: "补时间轴", cls: "warn" };
    return { label: "差异大", cls: "bad" };
  }
  if (a === "skip") return { label: "差异小", cls: "skip" };
  if (a === "locked") return { label: "锁定", cls: "locked" };
  if (a === "no_candidate") return { label: "无候选", cls: "none" };
  if (a === "no_slot") return { label: "无槽位", cls: "none" };
  if (a === "instrumental") return { label: "纯音乐", cls: "none" };
  return { label: a || "未知", cls: "none" };
}

function pvTrackPickable(it) {
  return ["download", "cover", "skip"].includes(it.action);
}

function renderDownloadPreview(d, opts) {
  const q = opts || {};
  const items = Array.isArray(d.items) ? d.items : [];
  const counts = d.counts || {};
  const coverable = items.filter(it => it.action === "cover").length;
  const locked = items.filter(it => it.action === "locked").length;
  const similarSkip = items.filter(it => it.action === "skip" && it.diff).length;
  const noCand = items.filter(it => it.action === "no_candidate" || it.action === "no_slot").length;
  // 只把真正要写盘的曲目列出来：缺歌词、差异大待确认；差异不大/锁定/无候选不占列表。
  const actionable = items.filter(it => it.action === "download" || it.action === "cover");
  const pct = v => `${Math.round((Number(v) || 0) * 100)}%`;
  const rows = actionable.map((it, i) => {
    const local = it.local || {};
    const cand = it.candidate || null;
    const diff = it.diff || null;
    const checked = it.action === "download" || (q.forceAll && it.action === "cover");
    const cb = `<input type="checkbox" data-pv-id="${esc(it.id)}"${checked ? " checked" : ""} aria-label="下载 ${esc(it.name || "")}">`;
    const isCover = it.action === "cover";
    const upgradeAxis = isCover && diff && diff.upgrade;
    const badge = isCover ? (upgradeAxis ? "补时间轴" : "差异大") : "缺歌词";
    const badgeCls = isCover ? (upgradeAxis ? "warn" : "bad") : "ok";
    const localMeta = it.status === "missing"
      ? "本地暂无 .lrc"
      : `本地 ${local.lines || 0} 行${local.coverage != null ? " · 覆盖 " + pct(local.coverage) : ""}${Number(local.coverage || 0) <= 0.01 ? " · 无时间轴" : ""}`;
    const candMeta = cand
      ? `${esc(cand.source || "平台")} · ${Number(cand.score || 0).toFixed(1)} 分 · ${cand.lines || 0} 行 · 覆盖 ${pct(cand.coverage)}`
      : "平台没有可用候选";
    let diffText = esc(it.reason || "");
    if (diff) {
      const sign = diff.line_delta > 0 ? "+" : "";
      diffText = `相似度 ${pct(diff.sim)} · 行数差 ${sign}${diff.line_delta} · 时间轴覆盖 ${pct(diff.coverage_before)} → ${pct(diff.coverage_after)}`;
      if (diff.upgrade) diffText += " · 正文基本一致，候选可补时间轴";
    }
    return `<div class="preview-row" data-pv-row="${i}">
      <div class="preview-row-head">
        <div class="sr-check">${cb}</div>
        <div class="preview-head-main">
          <div class="preview-name">${esc(it.name || "")}</div>
          <div class="preview-path">${esc(it.path || "")}</div>
        </div>
        <span class="pv-badge ${badgeCls}">${badge}</span>
      </div>
      <div class="pv-diff ${badgeCls}">${diffText}</div>
      <div class="preview-compare">
        <section class="compare-side local">
          <div class="compare-head"><span class="compare-label">本地歌词</span><span class="compare-meta">${localMeta}</span></div>
          ${compareLyricLinesHTML(local.text, { empty: "本地没有 .lrc，将直接下载平台歌词" })}
        </section>
        <div class="compare-vs">VS</div>
        <section class="compare-side remote${isCover ? " diff" : ""}">
          <div class="compare-head"><span class="compare-label">平台候选</span><span class="compare-meta">${candMeta}</span></div>
          ${compareLyricLinesHTML((cand && cand.text) || it.reason, { empty: "没有可用候选" })}
        </section>
      </div>
    </div>`;
  }).join("");

  const trackRows = items.map((it, i) => {
    const meta = pvTrackMeta(it);
    const pickable = pvTrackPickable(it);
    const checked = pickable && (it.action === "download" || (q.forceAll && it.action === "cover"));
    return `<label class="track-pick${pickable ? "" : " disabled"}${checked ? " on" : ""}" data-track-row="${esc(it.id)}">
      <input type="checkbox" data-pv-track="${esc(it.id)}"${checked ? " checked" : ""}${pickable ? "" : " disabled"} aria-label="${esc(it.name || "")}">
      <span class="tp-index">${String(i + 1).padStart(2, "0")}</span>
      <span class="tp-name" title="${esc(it.name || "")}">${esc(it.name || "")}</span>
      <span class="tp-badge ${meta.cls}">${meta.label}</span>
    </label>`;
  }).join("");

  const summary = `平台 ${esc((d.platform && (d.platform.source + " · " + d.platform.name)) || "")} · ` +
    `缺歌词 ${counts.missing || 0} · 差异大待确认 ${coverable} · 差异不大跳过 ${similarSkip} · 锁定 ${locked} · 无候选 ${noCand}`;
  const title = q.forceAll ? "重新下载整张专辑歌词" : "下载整张专辑歌词";
  const hint = q.forceAll
    ? "重新下载整张：左侧列出整张专辑曲目并默认勾选可下载项；perfect / manual 仍锁定，不会被覆盖。"
    : "左侧是整张专辑曲目，勾选决定这次写入哪几首；右侧只展开缺歌词和差异大的对比。perfect / manual 已锁定。";
  showModal(title, `${d.album_name || ""}${d.artist ? " · " + d.artist : ""}`, `
    <div class="hint" style="margin-bottom:8px">${summary}</div>
    <div class="hint" style="margin-bottom:10px">${hint}</div>
    <div class="album-download-layout">
      <aside class="album-track-panel">
        <div class="atp-head">
          <label class="atp-all"><input type="checkbox" data-pv-master> 全选</label>
          <span class="atp-count" id="pvPickCount">已选 0 / ${items.length}</span>
        </div>
        <div class="atp-list">${trackRows || '<div class="empty">专辑没有曲目</div>'}</div>
      </aside>
      <div class="preview-list">${rows || '<div class="empty">没有需要展开对比的曲目</div>'}</div>
    </div>`,
    `<div class="tool-actions">
      <button class="btn small primary-ghost" data-pv="run">执行下载</button>
      <button class="btn small ghost" data-pv="cancel">取消</button>
      <span class="hint" id="pvCount"></span>
    </div>`);

  const trackBoxes = () => $$("#modalBody [data-pv-track]").filter(cb => !cb.disabled);
  const selIds = () => trackBoxes().filter(cb => cb.checked).map(cb => cb.getAttribute("data-pv-track"));
  const pickableCount = items.filter(pvTrackPickable).length;
  const refresh = () => {
    const sel = selIds();
    const selSet = new Set(sel);
    $$("#modalBody [data-pv-id]").forEach(cb => {
      cb.checked = selSet.has(cb.getAttribute("data-pv-id"));
    });
    $$("#modalBody .track-pick").forEach(row => {
      const box = row.querySelector("[data-pv-track]");
      row.classList.toggle("on", !!(box && box.checked));
    });
    const master = $("#modalBody [data-pv-master]");
    if (master) {
      master.checked = pickableCount > 0 && sel.length === pickableCount;
      master.indeterminate = sel.length > 0 && sel.length < pickableCount;
    }
    const btn = $("#modalFoot [data-pv='run']");
    if (btn) btn.textContent = sel.length ? `执行下载 · ${sel.length} 首` : "执行下载";
    const cnt = $("#pvCount");
    if (cnt) cnt.textContent = `共 ${items.length} 首 · 可下载 ${pickableCount} 首 · 已选 ${sel.length} 首`;
    const pickCnt = $("#pvPickCount");
    if (pickCnt) pickCnt.textContent = `已选 ${sel.length} / ${items.length}`;
  };
  $$("#modalBody [data-pv-track]").forEach(cb => cb.addEventListener("change", refresh));
  $$("#modalBody [data-pv-id]").forEach(cb => cb.addEventListener("change", () => {
    const id = cb.getAttribute("data-pv-id");
    const peer = $$("#modalBody [data-pv-track]").find(x => x.getAttribute("data-pv-track") === id);
    if (peer) peer.checked = cb.checked;
    refresh();
  }));
  const master = $("#modalBody [data-pv-master]");
  if (master) master.addEventListener("change", () => {
    trackBoxes().forEach(cb => { cb.checked = master.checked; });
    refresh();
  });
  refresh();

  $$("#modalFoot [data-pv]").forEach(b => b.addEventListener("click", async () => {
    const act = b.getAttribute("data-pv");
    if (act === "cancel") return hideModal();
    const sel = selIds();
    if (!sel.length) return toast("先勾选要下载的曲目");
    const selSet = new Set(sel);
    const overwrites = items.filter(it => selSet.has(it.id) && it.status !== "missing").map(it => it.id);
    const body = withDryRun({
      ids: sel,
      mode: "selected",
      overwrite_ids: overwrites,
    });
    hideModal();
    await startJob(api("/api/download", { method: "POST", body: JSON.stringify(body) }),
      `下载歌词（${sel.length} 首）`);
  }));
}

async function downloadAlbums(ids) {
  if (!ids.length) return toast("请先勾选专辑", "err");
  // 批量下载不再逐张弹计划窗：直接进后台任务。
  // 未匹配的专辑先走平台专辑匹配（元数据），已匹配的直接按现有平台专辑补缺/补时间轴。
  const needMatch = ids.some(id => {
    const al = albumById(id);
    return al && !albumIsMatched(al);
  });
  const body = withDryRun({
    local_fix: false,
    download: true,
    tag_fix: false,
    album_match: needMatch,
    instrumental: false,
    fill_meta: true,
    zh: S.zhMode || "off",
    bi: S.bi || "std",
    album_ids: ids,
    title: `下载歌词（${ids.length} 张专辑）`,
  });
  await startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }),
    `下载歌词（${ids.length} 张专辑）`);
}

async function downloadTracks(ids) {
  if (!ids.length) return toast("先勾选或全选缺歌词的曲目", "err");
  // 缺歌词页不直接写盘：先按专辑归组，走“匹配专辑 → 预览补缺”的计划。
  const albumIds = [];
  ids.forEach(id => {
    const t = S.tracks[id];
    if (t && t.album_id && !albumIds.includes(t.album_id)) albumIds.push(t.album_id);
  });
  if (!albumIds.length) return toast("这些曲目没有所属专辑信息", "err");
  openAlbumPlan(albumIds, false, "download");
}

async function fixAlbum(al) {
  const ids = [];
  (al.tracks || []).forEach(t => {
    if (localActionsFor(t).length) ids.push(t.id);
  });
  if (!ids.length) return toast("这张专辑没有可本地修复的问题");
  await startJob(api("/api/fix", {
    method: "POST",
    body: JSON.stringify(withDryRun({ ids }))
  }), "修复本专辑");
}

async function fixTracks(ids) {
  const tracks = ids.map(id => S.tracks[id]).filter(Boolean);
  if (!tracks.some(t => localActionsFor(t).length)) return toast("该曲目没有可本地修复的问题");
  await startJob(api("/api/fix", {
    method: "POST",
    body: JSON.stringify(withDryRun({ ids })),
  }), "修复");
}

async function fixTrackCode(id, code) {
  // 行内「修复标签 / 整理双语」只修当前这一种问题，不顺手把同曲其它问题一起改。
  if (!code) return fixTracks([id]);
  await quickFix(code, [], { zh: S.zhMode }, [id]);
}

async function renameAudioTrack(id) {
  if (!S.config.rename_audio_with_lrc) {
    return toast("请先在设置里开启「允许重命名音频文件」", "err");
  }
  await startJob(api("/api/fix", {
    method: "POST",
    body: JSON.stringify(withDryRun({ ids: [id], actions: ["rename_audio"] })),
  }), "重命名音频", () => refreshData());
}

/* ---------------- 重命名预览 ---------------- */
/* ---------------- 候选弹窗 ---------------- */
/* 弹窗只认「关闭」按钮：背景/窗口里的任何点击都不关，避免候选看到一半、编辑的字还没保存就消失。
   Esc 保留为键盘快捷关闭（通知详情 → 弹窗 → 设置抽屉 依次关）。 */
let modalRequestSeq = 0;
// 弹窗 request -> 它启动的后台查询任务 id；关闭弹窗时一并取消，避免任务条一直转。
const modalJobs = new Map();

function trackModalJob(request, jobId) {
  if (!request || !jobId) return;
  let set = modalJobs.get(request);
  if (!set) { set = new Set(); modalJobs.set(request, set); }
  set.add(jobId);
}

async function cancelModalJobs(request) {
  const set = modalJobs.get(request);
  if (!set || !set.size) return;
  modalJobs.delete(request);
  for (const id of set) {
    try {
      await api("/api/job/cancel", { method: "POST", body: JSON.stringify({ id }) });
    } catch (e) { /* 任务可能已自然结束，忽略 */ }
  }
}

function showModal(title, sub, html, footer) {
  const request = ++modalRequestSeq;
  $("#modalTitle").textContent = title;
  $("#modalSub").textContent = sub || "";
  $("#modalBody").innerHTML = html;
  const foot = $("#modalFoot");
  if (foot) {
    foot.innerHTML = footer || "";
    foot.classList.toggle("hidden", !footer);
  }
  $("#modal").classList.remove("hidden");
  return request;
}

function isCurrentModalRequest(request) {
  return request === modalRequestSeq && !$("#modal").classList.contains("hidden");
}

function hideModal() {
  const closing = modalRequestSeq;
  modalRequestSeq++;
  // 关闭弹窗即取消它启动的后台查询任务（查询类任务只为渲染弹窗，关了就没意义）。
  cancelModalJobs(closing);
  if (S.player) { try { S.player.pause(); } catch (e) {} S.player = null; }
  $("#modal").classList.add("hidden");
}

// 候选弹窗的手动查询条：检索失败时也要保留，否则只能关掉弹窗从头再来。
function candidateSearchBar(t, q2, hint) {
  const text = hint || "歌名/标签不对？手动写个名字再搜一次（留空 = 用本地标签，回车即查）。";
  return `<div class="vsearch">
    <div class="hint">${esc(text)}</div>
    <div class="vsearch-row">
      <label class="vfield"><span class="vlabel">歌曲名</span><input id="mCName" type="text" placeholder="歌名，如 海阔天空" value="${esc((q2 && q2.title) || (t && t.title) || "")}"></label>
      <label class="vfield"><span class="vlabel">歌手</span><input id="mCArtist" type="text" placeholder="歌手，如 BEYOND" value="${esc((q2 && q2.artist) || (t && t.artist) || "")}"></label>
      <label class="vfield"><span class="vlabel">专辑名</span><input id="mCAlbum" type="text" placeholder="专辑（可空）" value="${esc((q2 && q2.album) || (t && t.album) || "")}"></label>
      <button class="btn small primary" id="mCGo">手动查询</button>
    </div>
  </div>`;
}

async function openCandidates(trackId, opts) {
  const t = S.tracks[trackId];
  const q2 = opts || {};
  const request = showModal("智能匹配歌词", (t ? `${t.artist} - ${t.title}` : ""), '<div class="empty"><span class="spin"></span>正在多源检索并评估歌词质量…</div>');
  const qs = ["track_id=" + encodeURIComponent(trackId)];
  ["title", "artist", "album"].forEach(k => { if (q2[k]) qs.push(k + "=" + encodeURIComponent(q2[k])); });
  try {
    // 多源检索改为后台任务，避免网关 504；结果从 job.summary 取回。
    const d = await runQueryJob(api("/api/candidates?" + qs.join("&")), "检索歌词候选", request);
    if (!isCurrentModalRequest(request)) return;
    if (d.__error__) {
      const qFail = d.query || {};
      $("#modalBody").innerHTML = candidateSearchBar(t, {
        title: q2.title || qFail.title,
        artist: q2.artist || qFail.artist,
        album: q2.album || qFail.album,
      }) + `<div class="empty">检索失败：${esc(d.__error__)}</div>`;
      bindCandidateSearch(trackId, q2);
      return;
    }
    const list = Array.isArray(d.candidates) ? d.candidates : [];
    // 后端已用文件真实标签纠正搜索词（库里的 artist/album 可能是目录名兜底值），
    // 用它回填搜索框，否则框里显示的还是错的目录名。用户手动改过的值仍优先。
    const qShow = d.query || {};
    const bar = candidateSearchBar(t, {
      title: q2.title || qShow.title,
      artist: q2.artist || qShow.artist,
      album: q2.album || qShow.album,
    },
      `已找到 ${list.length} 个可下载候选，按综合分排序。歌名/标签不对？手动写个名字再搜一次（留空 = 用文件标签，回车即查）。`);
    if (!list.length) {
      $("#modalBody").innerHTML = bar + `<div class="empty">没有找到候选${d.errors && d.errors.length ? "<br><small>" + esc(d.errors.join("；")) + "</small>" : ""}<br><small>如果这首本来就是纯音乐，直接在曲目行点「标纯音乐」即可。</small></div>`;
      bindCandidateSearch(trackId, q2);
      return;
    }
    $("#modalBody").innerHTML = bar + list.map((c, i) => `
      <div class="cand ${c.recommended ? "rec" : ""}">
        <div class="cand-head">
          <span class="src">${esc(c.source)}</span>
          ${c.recommended ? '<span class="rec-tag">推荐</span>' : ""}
          <h4>${esc(c.title)}</h4>
          <span class="muted">${esc(c.artist)}${c.duration ? " · " + c.duration.toFixed(0) + "s" : ""}</span>
          <span class="score">综合 <b>${c.final_score}</b> / 元数据 ${c.metadata_score}</span>
        </div>
        <div class="reasons">${(c.reasons || []).map(r => `<span class="reason">${esc(r)}</span>`).join("")}</div>
        <div class="preview">${esc((c.preview || "").split("\n").slice(0, 12).join("\n"))}</div>
        <div class="cand-foot">
          <button class="btn small ghost" data-toggle="${i}">展开全文</button>
          <button class="btn small ghost" data-inst="${i}" title="这首歌没有真人声/平台只给了说明文字：标记纯音乐并写占位歌词，之后不再报缺歌词">这是纯音乐</button>
          <button class="btn small primary" data-use="${i}">${i === 0 ? "使用这份歌词" : "改用这份"}</button>
        </div>
      </div>`).join("") + (d.errors && d.errors.length ? `<div class="hint">部分源不可用：${esc(d.errors.join("；"))}</div>` : "");

    bindCandidateSearch(trackId, opts);
    $$("#modalBody [data-toggle]").forEach(btn => btn.addEventListener("click", () => {
      const i = +btn.getAttribute("data-toggle");
      const box = btn.closest(".cand").querySelector(".preview");
      const full = list[i].preview || "";
      if (box.dataset.full) { box.textContent = full.split("\n").slice(0, 12).join("\n"); box.dataset.full = ""; btn.textContent = "展开全文"; }
      else { box.textContent = full; box.dataset.full = "1"; btn.textContent = "收起"; }
    }));
    $$("#modalBody [data-inst]").forEach(btn => btn.addEventListener("click", async () => {
      $$("#modalBody [data-use], #modalBody [data-inst]").forEach(b => b.disabled = true);
      btn.textContent = "处理中…";
      try {
        const r = await api("/api/track/flag", {
          method: "POST", body: JSON.stringify({ id: trackId, flag: "instrumental", value: true })
        });
        toast(r.message || "已标记纯音乐", "ok");
        if (isCurrentModalRequest(request)) hideModal();
        await refreshData();
      } catch (e) {
        toast("标记失败：" + e.message, "err");
        if (!isCurrentModalRequest(request)) return;
        $$("#modalBody [data-use], #modalBody [data-inst]").forEach(b => b.disabled = false);
        btn.textContent = "这是纯音乐";
      }
    }));
    $$("#modalBody [data-use]").forEach(btn => btn.addEventListener("click", async () => {
      const c = list[+btn.getAttribute("data-use")];
      if (!c) return toast("候选已经失效，请重新检索", "err");
      $$("#modalBody [data-use]").forEach(b => b.disabled = true);
      const oldText = btn.textContent;
      btn.textContent = "写入中…";
      try {
        const job = await startJob(api("/api/candidates/save", {
          method: "POST",
          body: JSON.stringify(withDryRun({
            track_id: trackId,
            choice: { source: c.source, id: c.id, title: c.title, artist: c.artist, score: c.final_score, text: c.text || "" },
          })),
        }), "写入歌词");
        if (!isCurrentModalRequest(request)) return;
        if (job) hideModal();
        else {
          $$("#modalBody [data-use]").forEach(b => b.disabled = false);
          btn.textContent = oldText;
        }
      } catch (e) {
        toast("写入失败：" + e.message, "err");
        if (!isCurrentModalRequest(request)) return;
        $$("#modalBody [data-use]").forEach(b => b.disabled = false);
        btn.textContent = oldText;
      }
    }));
  } catch (e) {
    if (!isCurrentModalRequest(request)) return;
    $("#modalBody").innerHTML = candidateSearchBar(t, q2) +
      `<div class="empty">检索失败：${esc(e.message)}</div>`;
    bindCandidateSearch(trackId, q2);
  }
}

/* 单曲候选弹窗里的手动查询：改歌名/歌手/专辑后重搜 */
function bindCandidateSearch(trackId, opts) {
  const go = $("#mCGo");
  if (!go) return;
  const fire = () => {
    const title = ($("#mCName") && $("#mCName").value || "").trim();
    const artist = ($("#mCArtist") && $("#mCArtist").value || "").trim();
    const album = ($("#mCAlbum") && $("#mCAlbum").value || "").trim();
    if (!title && !artist) return toast("先填一个歌名或歌手", "err");
    openCandidates(trackId, { title, artist, album });
  };
  go.addEventListener("click", fire);
  ["mCName", "mCArtist", "mCAlbum"].forEach(id => {
    const el = $("#" + id);
    if (el) el.addEventListener("keydown", ev => { if (ev.key === "Enter") fire(); });
  });
}

async function previewTrack(trackId) {
  try {
    const d = await api("/api/preview?track_id=" + encodeURIComponent(trackId));
    showModal("歌词预览", d.track.name, `<div class="hint">编码：${esc(d.lrc_info.encoding || "无歌词")}${d.lrc_info.needs_convert ? "（建议转 UTF-8）" : ""}</div>
      <div class="preview" style="max-height:52vh">${esc(d.lrc || "（无歌词文件）")}</div>
      ${S.viewer ? "" : '<div class="cand-foot"><button class="primary" id="pvEdit">编辑歌词</button></div>'}`);
    const editBtn = $("#pvEdit");
    if (editBtn) editBtn.addEventListener("click", () => openEditor(trackId));
  } catch (e) { toast(e.message, "err"); }
}

/* 标签编辑：只按每一首歌改，不提供“整张专辑一起改” */
function openTrackMetaEditor(t, preview) {
  if (!t || !t.id) return toast("曲目不存在", "err");
  const al = (S.lib.albums || []).find(a => a.id === t.album_id ||
    (a.tracks || []).some(x => x.id === t.id)) || {};
  openMetaEditor([t], {
    albumId: al.id || t.album_id,
    sub: t.name || t.title || "",
    preview: preview || null,
  });
}

function openAlbumTagPreview(al, preview) {
  openMetaEditor(al.tracks || [], {
    albumId: al.id,
    sub: al.dir || al.name || "",
    preview: preview || null,
  });
}

function openMetaEditor(tracks, opts) {
  const pv = opts.preview || {};
  const pvTracks = {};
  (pv.tracks || []).forEach(x => { pvTracks[x.id] = x; });
  const pAlbum = pv.album || {};
  const rows = tracks.map((t, i) => {
    const p = pvTracks[t.id] || {};
    return `
    <div class="meta-row">
      <span class="meta-idx">${i + 1}</span>
      <input class="me-title" data-tid="${esc(t.id)}" value="${esc(t.title || t.name || "")}" placeholder="${esc(p.suggest_title || "标题")}">
      <input class="me-artist" data-tid="${esc(t.id)}" value="${esc(t.artist || "")}" placeholder="演唱者，可写 A / B">
      <input class="me-album" data-tid="${esc(t.id)}" value="${esc(pAlbum.name || t.album || t.album_name || "")}" placeholder="专辑名">
      <input class="me-album-artist" data-tid="${esc(t.id)}" value="${esc(pAlbum.artist || t.album_artist_tag || "")}" placeholder="专辑艺人">
      <input class="me-track" data-tid="${esc(t.id)}" value="${esc(p.suggest_no || t.track_no || "")}" placeholder="轨号">
    </div>`;
  }).join("");
  const summary = pv.matched
    ? `刮削结果：平台专辑「${esc(pv.album && pv.album.name || "")}」 / 艺人「${esc(pv.album && pv.album.artist || "")}」`
    : "当前专辑还没有匹配平台专辑，下面是本地现有标签";
  const oneTrack = tracks.length === 1 ? tracks[0] : null;
  const coverBlock = oneTrack ? `
    <div class="me-cover">
      <img id="meCoverImg" src="${mediaUrl("/api/track/cover?track_id=" + encodeURIComponent(oneTrack.id))}" alt="" onerror="this.classList.add('empty')">
      <div class="me-cover-side">
        <b>封面</b>
        <span class="hint">当前这首歌的封面。选图后会压成 JPEG，只嵌入这一首，不动同专辑其他曲目。</span>
        <div class="me-cover-actions">
          <button class="ghost" id="meCoverPick">选择图片</button>
          <button class="ghost" id="meCoverReset" disabled>恢复原封面</button>
          <span class="muted" id="meCoverState">未更换</span>
        </div>
      </div>
    </div>` : "";
  showModal(tracks.length === 1 ? "编辑歌曲标签" : "确认刮削结果", esc(opts.sub || ""), `
    <div class="ed-meta">
      <span>${summary}</span>
      <span>每首单独写入，不会整张专辑一起覆盖</span>
      <span>写入前留底、写后校验，不通过自动还原</span>
    </div>
    <p class="hint" style="margin:0 0 8px">只改这一首的标签和封面；专辑名/专辑艺人留空则保持原值。平台建议的曲名会显示在输入框的提示里，不会自动覆盖本地标题。</p>
    ${coverBlock}
    <div class="meta-head"><span>#</span><span>标题</span><span>演唱者</span><span>专辑名</span><span>专辑艺人</span><span>轨号</span></div>
    <div class="meta-tracks">${rows}</div>
    <div class="ed-foot">
      <span class="muted">只写有变化的字段，未改的曲目不会重写</span>
      <span style="flex:1"></span>
      <button class="ghost" id="meCancel">取消</button>
      <button class="primary" id="meSave">写入标签</button>
    </div>`);
  let pendingCover = null;
  if (oneTrack) {
    const coverImg = $("#meCoverImg");
    const coverState = $("#meCoverState");
    const coverReset = $("#meCoverReset");
    const originalCover = coverImg.getAttribute("src");
    $("#meCoverPick").addEventListener("click", async () => {
      try {
        const data = await pickImageAsJPEG();
        if (!data) return;
        pendingCover = data;
        coverImg.src = data;
        coverImg.classList.remove("empty");
        coverState.textContent = "已选择新封面，写入后生效";
        coverReset.disabled = false;
      } catch (e) {
        toast("读取图片失败：" + e.message, "err");
      }
    });
    coverReset.addEventListener("click", () => {
      pendingCover = null;
      coverImg.src = originalCover;
      coverImg.classList.remove("empty");
      coverState.textContent = "未更换";
      coverReset.disabled = true;
    });
  }
  $("#meCancel").addEventListener("click", hideModal);
  $("#meSave").addEventListener("click", async () => {
    const payload = {
      album_id: opts.albumId,
      tracks: tracks.map(t => {
        const titleEl = $(`.me-title[data-tid="${cssAttr(t.id)}"]`);
        if (!titleEl) return null;
        return {
          id: t.id,
          title: titleEl.value.trim(),
          artist: $(`.me-artist[data-tid="${cssAttr(t.id)}"]`).value.trim(),
          album: $(`.me-album[data-tid="${cssAttr(t.id)}"]`).value.trim(),
          album_artist: $(`.me-album-artist[data-tid="${cssAttr(t.id)}"]`).value.trim(),
          track_no: $(`.me-track[data-tid="${cssAttr(t.id)}"]`).value.trim(),
          ...(oneTrack && t.id === oneTrack.id && pendingCover ? { cover_data: pendingCover } : {}),
        };
      }).filter(Boolean),
    };
    const btn = $("#meSave");
    btn.disabled = true;
    btn.textContent = "写入中…";
    try {
      const r = await api("/api/album/meta/edit", { method: "POST", body: JSON.stringify(payload) });
      hideModal();
      await loadLibrary();
      renderTree();
      renderMain();
      const failed = (r.failed || []);
      toast(`已写入 ${r.changed || 0} 首` + (failed.length ? `，${failed.length} 首失败` : ""), failed.length ? "err" : "ok");
      if (failed.length) {
        confirmDo("部分曲目写入失败", failed.map(x => `<div>${esc(x)}</div>`).join(""), "知道了", () => {});
      }
    } catch (e) {
      btn.disabled = false;
      btn.textContent = "写入标签";
      toast("写入失败：" + e.message, "err");
    }
  });
}

function cssAttr(v) {
  return String(v == null ? "" : v).replace(/\\/g, "\\\\").replace(/"/g, '\\"');
}

/* 选一张本地图片，压到最长边 1200px 的 JPEG，避免 4 MiB 请求上限。 */
function pickImageAsJPEG() {
  return new Promise((resolve, reject) => {
    const inp = document.createElement("input");
    inp.type = "file";
    inp.accept = "image/jpeg,image/png,image/webp";
    inp.addEventListener("change", () => {
      const f = inp.files && inp.files[0];
      if (!f) return resolve(null);
      if (!/^image\//.test(f.type)) return reject(new Error("不是图片文件"));
      if (f.size > 20 * 1024 * 1024) return reject(new Error("图片超过 20MB"));
      const url = URL.createObjectURL(f);
      const img = new Image();
      img.onload = () => {
        try {
          const max = 1200;
          const scale = Math.min(1, max / Math.max(img.naturalWidth || 1, img.naturalHeight || 1));
          const w = Math.max(1, Math.round((img.naturalWidth || 1) * scale));
          const h = Math.max(1, Math.round((img.naturalHeight || 1) * scale));
          const cv = document.createElement("canvas");
          cv.width = w; cv.height = h;
          const ctx = cv.getContext("2d");
          ctx.fillStyle = "#fff";
          ctx.fillRect(0, 0, w, h);
          ctx.drawImage(img, 0, 0, w, h);
          let q = 0.86, out = cv.toDataURL("image/jpeg", q);
          while (out.length > 3_400_000 && q > 0.5) {
            q = Math.max(0.5, q - 0.08);
            out = cv.toDataURL("image/jpeg", q);
          }
          URL.revokeObjectURL(url);
          resolve(out);
        } catch (e) {
          URL.revokeObjectURL(url);
          reject(e);
        }
      };
      img.onerror = () => { URL.revokeObjectURL(url); reject(new Error("图片解码失败")); };
      img.src = url;
    });
    inp.click();
  });
}

async function openEditor(trackId) {
  let d;
  try { d = await api("/api/lrc/edit?track_id=" + encodeURIComponent(trackId)); }
  catch (e) { return toast("读取歌词失败：" + e.message, "err"); }
  const st = d.stats || {};
  const samples = (st.bad_samples || []).map((b, i) =>
    `<button class="chip" data-jump="${b.line}">第 ${b.line} 行</button>`).join("");
  showModal("编辑歌词", d.track.name, `
    <div class="ed-meta">
      <span>编码：<b>${esc((d.lrc_info && d.lrc_info.encoding) || "无歌词")}</b>${d.lrc_info && d.lrc_info.needs_convert ? " · 建议保存为 UTF-8" : ""}</span>
      <span>行数：<b id="edLines">${st.lines || 0}</b></span>
      <span>疑似乱码：<b style="color:${st.bad_lines ? "var(--amber)" : "var(--lime)"}">${st.bad_lines || 0}</b> 行</span>
      <span class="muted" title="${esc(d.path || "")}">${esc((d.path || "（还没有歌词文件，保存即新建）").split(/[\\/]/).pop())}</span>
    </div>
    ${samples ? `<div class="ed-bad">跳到乱码行：${samples}</div>` : ""}
    <div class="ed-tools">
      <input id="edFind" placeholder="乱码原文（可只填那个字）">
      <input id="edRepl" placeholder="替换成">
      <button id="edAll">全部替换</button>
      <label class="chk"><input type="checkbox" id="edRegex"> 正则</label>
    </div>
    <textarea id="lrcText" class="lrc-edit" spellcheck="false" placeholder="每行格式：[00:12.34]歌词文本">${esc(d.text || "")}</textarea>
    <div class="ed-foot">
      <span class="muted" id="edStat">${st.lines || 0} 行 / ${(d.text || "").length} 字符</span>
      <span style="flex:1"></span>
      <button id="edReload">重新载入</button>
      <button id="edDry" class="ghost">仅预检</button>
      <button id="edSave" class="primary">保存歌词</button>
    </div>`);
  const ta = $("#lrcText");
  const stat = () => {
    const lines = ta.value.split("\n").length;
    $("#edStat").textContent = lines + " 行 / " + ta.value.length + " 字符";
    $("#edLines").textContent = lines;
  };
  ta.addEventListener("input", stat);
  $$("#modalBody [data-jump]").forEach(b => b.addEventListener("click", () => {
    const n = parseInt(b.getAttribute("data-jump"), 10);
    const lines = ta.value.split("\n");
    let pos = 0;
    for (let i = 0; i < n - 1 && i < lines.length; i++) pos += lines[i].length + 1;
    ta.focus();
    ta.setSelectionRange(pos, pos + (lines[n - 1] || "").length);
    ta.scrollTop = Math.max(0, (n - 3) * 22);
    toast("已选中第 " + n + " 行", "ok");
  }));
  $("#edAll").addEventListener("click", () => {
    const find = $("#edFind").value;
    const repl = $("#edRepl").value;
    if (!find) return toast("先填要替换的原文", "err");
    let out, hits = 0;
    if ($("#edRegex").checked) {
      try {
        const re = new RegExp(find, "g");
        out = ta.value.replace(re, () => { hits++; return repl; });
      } catch (e) { return toast("正则不合法：" + e.message, "err"); }
    } else {
      out = ta.value.split(find).join(repl);
      hits = ta.value.split(find).length - 1;
    }
    ta.value = out;
    stat();
    toast(hits ? "替换了 " + hits + " 处" : "没找到这段文字", hits ? "ok" : "err");
  });
  $("#edReload").addEventListener("click", () => openEditor(trackId));
  $("#edDry").addEventListener("click", () => saveEditor(trackId, ta.value, true));
  $("#edSave").addEventListener("click", () => saveEditor(trackId, ta.value, false));
}

async function saveEditor(trackId, text, dryRun) {
  try {
    const r = await api("/api/lrc/save", { method: "POST", body: JSON.stringify({ id: trackId, text, dry_run: dryRun }) });
    toast(r.message + (dryRun ? "" : `（${r.lines} 行 / ${r.bytes} 字节，已转 UTF-8）`), "ok");
    if (!dryRun) {
      hideModal();
      if (r.job && r.job.id) watchJob(r.job);
      await refreshData();
    }
  } catch (e) { toast("保存失败：" + e.message, "err"); }
}

/* 一句歌词可能带译文（后端把同一时间轴的中文/英文合并成一条，用 \n 分隔）
   inter：主句 + 译文小字两行；merge：拼成一行；std：不合并，原样一句一行 */
function lyricHtml(text, mode) {
  const parts = String(text || "♪").split("\n").map(s => s.trim()).filter(Boolean);
  if (!parts.length) return "♪";
  if (mode === "merge") return esc(parts.join(" / "));
  if (mode === "std") return esc(parts.join(" "));
  return esc(parts[0]) + parts.slice(1).map(s => `<span class="lxt">${esc(s)}</span>`).join("");
}

/* 试听 + 歌词联动：点歌词行可跳到对应时间，逐句核对对不对 */
async function playTrack(trackId) {
  let d;
  try { d = await api("/api/lyrics?track=" + encodeURIComponent(trackId)); }
  catch (e) { return toast("读取歌词失败：" + e.message, "err"); }
  const mode = S.bi || "inter";
  // 标准：原样每句一行；交错/合并：同一时间轴的中英两句并成一条
  const lines = (mode === "std" ? (d.plain || d.lines) : d.lines) || [];
  const BI_LABEL = { inter: "交错", merge: "合并", std: "标准" };
  let savedOffset = parseInt((d.meta || {}).offset, 10) || 0;
  let previewOffset = savedOffset;
  let baseTimes = lines.map(l => Number(l.t) || 0);
  const body = `
    <div class="player">
      <audio id="plAudio" controls preload="metadata" src="${mediaUrl(apiUrl("/api/audio") + "?track=" + encodeURIComponent(trackId))}"></audio>
      <div class="player-meta">
        <span>${esc(d.encoding || "无歌词")}</span>
        <span>${lines.length ? lines.length + " 句带时间轴" : "没有时间轴"}</span>
        ${d.bilingual ? `<span>中英对照 · ${BI_LABEL[mode] || "交错"}</span>` : ""}
        ${d.play && d.play.fix ? `<span class="badge">已修复封面元数据（原文件 Chrome 打不开）</span>` : ""}
        ${d.play && d.play.dsd && d.play.ffmpeg_missing ? `<span class="badge">服务器缺少 ffmpeg，DSD 无法试听</span>` : ""}
        ${d.play && d.play.transcode ? `<span class="badge">已转码试听（${esc(String(d.play.sample_rate || "?"))} Hz / ${esc(String(d.play.bits || "?"))} bit → 48k/16bit）</span>` : ""}
        <span class="muted">点任意一句跳到该时间，边听边核对</span>
      </div>
      ${lines.length ? `<div class="offset-tools">
        <span>整体偏移</span>
        <button class="mini" data-offset="-500">-0.5 秒</button>
        <button class="mini" data-offset="-100">-0.1 秒</button>
        <output id="plOffsetValue">${offsetLabel(savedOffset)}</output>
        <button class="mini" data-offset="100">+0.1 秒</button>
        <button class="mini" data-offset="500">+0.5 秒</button>
        <button class="mini" id="plOffsetReset">归零</button>
        <span style="flex:1"></span>
        <button class="mini primary" id="plOffsetSave" disabled>保存偏移</button>
        <span class="offset-hint">正数让歌词更晚，负数让歌词更早；调整立即用于本页试听，保存后才写入 LRC 的 [offset:]。</span>
      </div>` : ""}
      <div class="lyric-list" id="plList">
        ${lines.length ? lines.map((l, i) => `
          <div class="lyric-line" data-i="${i}" data-t="${l.t}">
            <span class="lt">${esc(fmtTimeCS(l.t))}</span><span class="lx">${lyricHtml(l.text, mode)}</span>
          </div>`).join("") : `<div class="empty">这首歌没有可联动的歌词${d.raw ? "，只有文本预览" : ""}</div>`}
      </div>
      ${lines.length ? "" : `<div class="preview" style="max-height:30vh">${esc(d.raw || "（无歌词文件）")}</div>`}
    </div>`;
  showModal("试听核对", d.track || "", body);

  const audio = $("#plAudio");
  const list = $("#plList");
  let manualScroll = false;
  let scrollTimer = 0;
  list.addEventListener("scroll", () => {
    manualScroll = true;
    clearTimeout(scrollTimer);
    scrollTimer = setTimeout(() => { manualScroll = false; }, 1800);   // 手动滚动后暂停自动跟随 1.8s
  });
  list.addEventListener("click", e => {
    const row = e.target.closest(".lyric-line");
    if (!row) return;
    audio.currentTime = parseFloat(row.getAttribute("data-t")) || 0;
    audio.play().catch(() => {});
  });
  let tick = () => {};
  if (lines.length) {
    const rows = list.querySelectorAll(".lyric-line");
    let cur = -1;
    tick = () => {
      const t = audio.currentTime;
      let idx = -1;
      for (let i = 0; i < lines.length; i++) { if (lines[i].t <= t + 0.05) idx = i; else break; }
      if (idx !== cur) {
        if (cur >= 0 && rows[cur]) rows[cur].classList.remove("cur");
        cur = idx;
        if (idx >= 0 && rows[idx]) {
          rows[idx].classList.add("cur");
          if (!manualScroll) rows[idx].scrollIntoView({ block: "center", behavior: "smooth" });
        }
      }
    };
    audio.addEventListener("timeupdate", tick);
    audio.addEventListener("seeked", tick);
  }
  if (lines.length) {
    const rows = list.querySelectorAll(".lyric-line");
    const offsetButtons = $$("#modalBody [data-offset]");
    const resetButton = $("#plOffsetReset");
    const saveButton = $("#plOffsetSave");
    let savingOffset = false;
    const applyOffset = () => {
      const delta = (previewOffset - savedOffset) / 1000;
      rows.forEach((row, i) => {
        const value = Math.max(0, Math.round((baseTimes[i] + delta) * 1000) / 1000);
        lines[i].t = value;
        row.setAttribute("data-t", value);
        row.querySelector(".lt").textContent = fmtTimeCS(value);
      });
      $("#plOffsetValue").textContent = offsetLabel(previewOffset);
      offsetButtons.forEach(b => { b.disabled = savingOffset; });
      resetButton.disabled = savingOffset;
      saveButton.disabled = savingOffset || previewOffset === savedOffset;
      tick();
    };
    offsetButtons.forEach(b => b.addEventListener("click", () => {
      const delta = parseInt(b.getAttribute("data-offset"), 10) || 0;
      previewOffset = Math.max(-3600000, Math.min(3600000, previewOffset + delta));
      applyOffset();
    }));
    resetButton.addEventListener("click", () => { previewOffset = 0; applyOffset(); });
    saveButton.addEventListener("click", async () => {
      if (saveButton.disabled) return;
      savingOffset = true;
      applyOffset();
      try {
        await api("/api/lrc/offset", { method: "POST", body: JSON.stringify({ id: trackId, offset_ms: previewOffset }) });
        savedOffset = previewOffset;
        baseTimes = lines.map(l => l.t);
        savingOffset = false;
        applyOffset();
        toast("整体偏移已保存（" + offsetLabel(savedOffset) + "）", "ok");
        refreshData().catch(() => {});
      } catch (e) {
        savingOffset = false;
        applyOffset();
        toast("保存偏移失败：" + e.message, "err");
      }
    });
  }
  const reportAudioError = async () => {
    if (!audio.isConnected) return;
    let detail = "";
    try {
      // 用带 Range 的 GET 而非 HEAD：后端错误 JSON 写在 body 里，HEAD 没有 body，
      // 之前只显示「HTTP 404」看不到「音频文件不存在：xxx」这类确切原因。
      // Range 只取首字节，命中音频时也不会下载整首歌。
      const res = await fetch(audio.currentSrc || audio.src, { headers: { Range: "bytes=0-0" } });
      if (!res.ok) {
        let d = {};
        try { d = await res.json(); } catch (e) { /* 非 JSON 响应 */ }
        detail = d.error || ("HTTP " + res.status);
      }
    } catch (e) { detail = "连不上音频服务"; }
    // 同时拉诊断接口，把 stat/ACL/权限错误码一起显示，直接区分「文件不在」和「无权限」。
    let diag = "";
    try {
      const dr = await api("/api/diag/audio?track=" + encodeURIComponent(trackId));
      const bits = [];
      if (dr.stat_error) bits.push("stat失败:" + dr.stat_error);
      if (dr.stat_ok) bits.push("stat成功 size=" + dr.size);
      if (dr.safe_inside === false) bits.push("不在音乐目录");
      if (dr.acl_allows === false) bits.push("用户ACL拒绝");
      // stat 能过但 open 报 permission denied 时，几乎都是应用账号（musiclibdoc）
      // 不是文件属主、且文件没有 others/group 读权限。把两边 uid 和权限位带出来，
      // 一眼就能判断该去飞牛授权还是改文件权限。
      if (dr.process_uid >= 0) bits.push("进程uid=" + dr.process_uid + ":" + dr.process_gid);
      if (dr.file_uid >= 0) bits.push("文件uid=" + dr.file_uid + ":" + dr.file_gid + " mode=" + (dr.file_mode || "-"));
      if (dr.open_error) bits.push("open失败:" + dr.open_error);
      if (dr.step) bits.push("阶段:" + dr.step);
      if (dr.name) bits.push("文件:" + dr.name);
      diag = bits.join("；");
    } catch (e) { /* 诊断失败不影响主提示 */ }
    toast("试听加载失败：" + (detail || "浏览器无法解码该音频，或应用账号读不到文件") + (diag ? "\n诊断：" + diag : ""), "err");
  };
  audio.addEventListener("error", reportAudioError);
  S.player = audio;
  // 「试听核对」按钮本身是用户手势，打开后直接起播；浏览器若拦截自动播放则静默忽略。
  audio.play().catch(() => {});
}

function fmtTimeCS(sec) {
  const cs = Math.max(0, Math.round((Number(sec) || 0) * 100));
  return String(Math.floor(cs / 6000)).padStart(2, "0") + ":" +
    String(Math.floor(cs / 100) % 60).padStart(2, "0") + "." + String(cs % 100).padStart(2, "0");
}

function offsetLabel(ms) {
  const value = (Number(ms) || 0) / 1000;
  return (value > 0 ? "+" : "") + value.toFixed(1) + " 秒";
}

/* ---------------- 任务面板 ---------------- */
const JOB_FINAL = ["done", "error", "cancelled"];

function jobPct(j) {
  // 完成的任务一律显示满格：单曲写入等没有明确 total 的任务，
  // 若只按 progress/total 计算会永远停在 0%，看起来像没结束。
  if (j.status === "done") return 100;
  return j.total ? Math.min(100, Math.round(j.progress / j.total * 100)) : 0;
}

function renderJobList(running, queued) {
  const box = $("#jobList");
  const items = [...(running || []), ...(queued || [])];
  if (!items.length) {
    box.classList.add("hidden");
    box.innerHTML = "";
    return;
  }
  box.classList.remove("hidden");
  box.innerHTML = items.map(j => {
    const pct = jobPct(j);
    const queuedThis = j.status === "queued";
    const noTotalRunning = j.status === "running" && !j.total;
    const tag = queuedThis ? `排队 ${j.queue_pos || ""}` :
      (j.status === "cancelling" ? "取消中" : (noTotalRunning ? "处理中" : `${pct}%`));
    return `<div class="job-row" data-id="${esc(j.id)}">
      <span class="jr-title">${queuedThis ? "" : '<span class="spin"></span>'}${esc(j.title)}</span>
      <span class="jr-stage muted">${esc(queuedThis ? j.message || "排队中" : (j.stage || ""))}</span>
      <span class="jr-count">${esc(tag)}</span>
      <button class="mini danger jr-cancel" data-id="${esc(j.id)}">取消</button>
    </div>`;
  }).join("");
  box.querySelectorAll(".jr-cancel").forEach(btn => {
    btn.addEventListener("click", async () => {
      btn.disabled = true;
      try {
        const r = await api("/api/job/cancel", { method: "POST", body: JSON.stringify({ id: btn.dataset.id }) });
        toast(r.message || "已请求取消", "ok");
      } catch (e) {
        toast(e.message, "err");
      } finally {
        btn.disabled = false;
      }
    });
  });
}

async function pollJobs() {
  let d;
  try {
    d = await api("/api/jobs");
  } catch (e) {
    return;
  }
  renderJobList(d.running, d.queued);
  return d;
}

/* 扫描进行中时锁住「扫描 / 全自动」按钮：连点只会堆出一串重复扫描，
   后端现在也会对重复扫描返回 409，这里先在前端挡住。 */
function setScanBusy(on) {
  const scan = $("#btnScan"), auto = $("#btnAuto");
  if (scan) {
    scan.disabled = !!on;
    scan.textContent = on ? "扫描中…" : "扫描音乐库";
  }
  if (auto) auto.disabled = !!on;
}

// 扫描/全自动按钮的锁定状态由所有正在被跟随的任务共同决定。
// 以前只看全局 S.jobKind：扫描中点一次候选检索，扫描完成后按钮会永久卡在禁用态。
function syncScanBusy() {
  const busy = (S.jobWatchers || []).some(w => !w.done &&
    (w.kind === "scan" || w.kind === "auto"));
  setScanBusy(busy);
}

// 每个任务有独立轮询器，避免后提交的任务清掉前一个任务的进度，
// 也避免查询弹窗等不到自己的 summary 而一直转圈。
function watchJob(job, silent, onDone) {
  if (!job || !job.id) return;
  const existing = (S.jobWatchers || []).find(w => !w.done && w.id === job.id);
  if (existing) {
    // 页面刷新恢复出来的跟随者没有回调；后续调用方补上，不必重复轮询。
    if (typeof onDone === "function") existing.onDone = onDone;
    return;
  }
  const w = { id: job.id, kind: job.kind || "", silent: !!silent,
              onDone: typeof onDone === "function" ? onDone : null,
              timer: null, done: false, fails: 0, last: job,
              liveSeen: new Set() };
  S.jobWatchers.push(w);
  S.jobId = job.id;
  S.jobKind = w.kind;
  syncScanBusy();
  $("#jobbar").classList.remove("hidden");
  $("#jobbarSlot").classList.remove("hidden");
  $("#jobClose").style.display = "none";
  renderJob(job);

  const finish = async (j) => {
    if (w.done) return;
    w.done = true;
    clearInterval(w.timer);
    S.jobWatchers = S.jobWatchers.filter(x => x !== w);
    if (w.id === S.jobId) {
      const next = (S.jobWatchers || []).find(x => !x.done);
      if (next && next.last) {
        S.jobId = next.id;
        S.jobKind = next.kind;
        renderJob(next.last);
      }
    }
    syncScanBusy();
    $("#jobClose").style.display = "";
    const kind = j.kind || w.kind || "";
    // 查询类任务不改曲库，没必要为了渲染弹窗再全量拉一遍曲库。
    if (!["candidates", "album_versions", "album_preview", "artist_aliases"].includes(kind)) {
      await refreshData();
      // 修复任务：补抬头这类改动只落在单曲记录上，整库刷新偶尔会慢一拍；
      // 直接按 summary.applied 里的 id 拉最新记录就地刷新，点完立刻能看到问题消失。
      const done = ((j.summary || {}).applied || []).filter(a => a && a.id);
      if (done.length) {
        const ids = Array.from(new Set(done.map(a => a.id)));
        const views = await Promise.all(ids.map(id =>
          api("/api/track?id=" + encodeURIComponent(id)).then(r => r.track).catch(() => null)));
        views.forEach(patchLocalTrack);
        renderMain();
        if (S.view === "detail") renderDetail();
        if (S.statKind && S.view === "tracks") renderTrackResults();
      }
    }
    await pollJobs();
    // 自动匹配专辑按静默模式收尾：列表已经随 live_items 逐条刷新，
    // 不再弹「已匹配 X 张」打断操作；只有失败才保留错误提示。
    const quietResolve = kind === "resolve" && (j.status === "done" || j.status === "cancelled");
    if (!w.silent && !quietResolve) {
      let msg = { done: "任务完成", cancelled: "任务已取消" }[j.status] || "任务失败";
      // 自动匹配：显示成功/未命中数量，未命中保持未匹配（见后端注释）。
      if (kind === "resolve" && (j.status === "done" || j.status === "cancelled")) {
        const sum = j.summary || {};
        const ok = sum.matched || 0, bad = sum.failed || 0;
        msg = `已匹配 ${ok} 张，${bad} 张未命中；未命中的保持未匹配，可手动选版本或按单曲补缺`;
        if (j.status === "cancelled") msg = "已取消匹配（已匹配 " + ok + " 张已保存）：" + msg;
      }
      if (j.status === "error") {
        const lastErr = (j.logs || []).filter(l => l.level === "error" || l.l === "error").pop();
        if (lastErr) {
          const detail = lastErr.m || lastErr.message || lastErr.msg;
          if (detail) msg += "：" + detail;
        } else if (j.stage) msg += "：" + j.stage;
      }
      toast(msg, j.status === "error" ? "err" : "ok");
    }
    // 查询类任务的完成回调：把 summary 交回调用方渲染弹窗（候选/版本/预览）。
    if (w.onDone) {
      try { w.onDone(j); } catch (e) { console.error("任务完成回调失败", e); }
    }
  };

  const tick = async () => {
    if (w.done) return;
    let j = null;
    try {
      const d = await api("/api/jobs");
      renderJobList(d.running, d.queued);
      j = (d.running || []).find(x => x.id === w.id) ||
          (d.queued || []).find(x => x.id === w.id) ||
          await api("/api/job?id=" + w.id);
      w.fails = 0;
    } catch (e) {
      if (w.done) return;
      // 连续失败后以错误终态收尾：查询 Promise 必须结束，扫描按钮也必须恢复。
      w.fails++;
      if (w.fails >= 5) {
        const message = "任务进度获取失败，任务可能仍在后台运行";
        const j = Object.assign({}, w.last || job, {
          kind: w.kind,
          status: "error",
          stage: message,
          message,
          logs: ((w.last && w.last.logs) || []).concat([{ level: "error", t: new Date().toLocaleTimeString(), m: message }]),
        });
        w.done = true;
        w.last = j;
        clearInterval(w.timer);
        S.jobWatchers = S.jobWatchers.filter(x => x !== w);
        if (w.id === S.jobId) {
          const next = (S.jobWatchers || []).find(x => !x.done);
          if (next && next.last) {
            S.jobId = next.id;
            S.jobKind = next.kind;
            renderJob(next.last);
          } else {
            renderJob(j);
          }
        }
        syncScanBusy();
        $("#jobClose").style.display = "";
        toast(message, "warn");
        if (w.onDone) {
          try { w.onDone(j); } catch (err) { console.error("任务失败回调失败", err); }
        }
      }
      return;
    }
    if (w.done || !j) return;
    w.last = j;
    if (w.id === S.jobId) renderJob(j);
    // 匹配过程中静默更新当前列表：只改动已命中的专辑卡片，不弹提示、不整库拉取。
    if (w.kind === "resolve") {
      const liveChanged = applyLiveResolveItems(j, w);
      if (liveChanged && (S.view === "albums" || S.view === "detail")) renderMainKeepScroll();
    }
    if (JOB_FINAL.includes(j.status)) await finish(j);
  };
  w.timer = setInterval(tick, 1000);
  S.pollTimer = w.timer;
  tick();
}

async function cancelJob() {
  if (!S.jobId) return;
  const btn = $("#jobCancel");
  btn.disabled = true;
  btn.textContent = "取消中…";
  try {
    const r = await api("/api/job/cancel", { method: "POST", body: JSON.stringify({ id: S.jobId }) });
    toast(r.message || "已请求取消", "ok");
  } catch (e) {
    toast(e.message, "err");
  } finally {
    btn.disabled = false;
    btn.textContent = "取消任务";
  }
}

function renderJob(j) {
  S.job = j;
  const busy = j.status === "running" || j.status === "cancelling";
  const queued = j.status === "queued";
  const pct = jobPct(j);
  const indeterminate = busy && !j.total;
  $("#jobTitle").innerHTML = `${busy || queued ? '<span class="spin"></span>' : ""}${esc(j.title)}`;
  const stageMap = { done: "已完成", error: "失败", cancelled: "已取消", cancelling: "正在取消…", queued: "排队中" };
  $("#jobStage").textContent = stageMap[j.status] || j.stage || "";
  let count = j.total ? `${j.progress}/${j.total} · ${pct}% · ${j.elapsed}s` : `${j.elapsed}s`;
  if (queued && j.queue_pos) count += ` · 前面还有 ${j.queue_pos - 1} 个任务`;
  $("#jobCount").textContent = count;
  $("#jobBar").classList.toggle("indeterminate", indeterminate);
  $("#jobBar").style.width = indeterminate ? "" : (queued ? 0 : pct) + "%";
  $("#jobMsg").textContent = j.message || "";
  const cancelBtn = $("#jobCancel");
  cancelBtn.style.display = (busy || queued) ? "" : "none";
  cancelBtn.disabled = j.status === "cancelling";
  $("#jobLog").innerHTML = (j.logs || []).map(l =>
    `<div class="l-${esc(l.l)}">${esc(l.t)} ${esc(l.m)}</div>`).join("");
  const sum = j.summary || {};
  const finished = JOB_FINAL.includes(j.status);
  const bits = [];
  if (j.kind === "scan" || sum.reused != null) {
    if (sum.reused != null) bits.push(`复用 ${sum.reused}`);
    if (sum.checked != null) bits.push(`重检 ${sum.checked}`);
    if (sum.added != null) bits.push(`新增 ${sum.added}`);
    if (sum.removed) bits.push(`移除 ${sum.removed}`);
    if (sum.instrumental) bits.push(`纯音乐 ${sum.instrumental}`);
    if (sum.full) bits.push("全量模式");
  }
  if (j.kind === "verify") {
    const thisRun = sum.this_run != null ? sum.this_run :
      ((sum.ok || 0) + (sum.warn || 0) + (sum.wrong || 0) + (sum.unknown || 0));
    if (thisRun) bits.push(`本次比对 ${thisRun}`);
    if (sum.ok) bits.push(`相似 ${sum.ok}`);
    if (sum.warn) bits.push(`偏低 ${sum.warn}`);
    if (sum.wrong) bits.push(`疑似错配 ${sum.wrong}`);
    if (sum.unknown) bits.push(`未核对 ${sum.unknown}`);
    if (typeof sum.skipped === "number" && sum.skipped > 0) bits.push(`沿用上次 ${sum.skipped}`);
    if (sum.count != null && !sum.wrong) bits.push(`疑似错配 ${sum.count}`);
    if (sum.workers) bits.push(`${sum.workers} 线程`);
  }
  if (sum.doubt_count) bits.push(`时间轴存疑 ${sum.doubt_count}`);
  if (sum.aligned) bits.push(`整张对齐 ${sum.aligned}`);
  if (finished && sum.dry_run) bits.push("仅预检：没有写入任何文件（取消勾选「仅预检不写入」才会真正修改）");
  const rows = [];
  (sum.applied || []).slice(0, 80).forEach(a => rows.push(`<tr><td>${esc(a.label || a.action || "修复")}</td><td>${esc(a.name)}</td><td>${esc(a.detail || a.details || (a.source ? a.source + " · " + a.score + " 分" : ""))}</td></tr>`));
  (sum.failed || []).forEach(a => rows.push(`<tr><td style="color:var(--red)">失败</td><td>${esc(a.name || a.id)}</td><td>${esc(a.error || a.reason || "")}</td></tr>`));
  const skippedRows = Array.isArray(sum.skipped) ? sum.skipped : [];
  skippedRows.slice(0, 30).forEach(a => rows.push(`<tr><td style="color:var(--amber)">${a.verdict === "doubt" ? "存疑" : "跳过"}</td><td>${esc(a.name || a.id)}</td><td>${esc(a.reason || a.detail || "")}</td></tr>`));
  const hasRows = rows.length > 0;
  if (finished && (hasRows || bits.length)) {
    $("#jobResult").classList.remove("hidden");
    $("#jobResult").innerHTML =
      (bits.length ? `<div class="muted" style="font-size:12px;margin-bottom:6px">${bits.join(" · ")}</div>` : "") +
      (hasRows ? `<table><thead><tr><th>动作</th><th>曲目</th><th>结果</th></tr></thead><tbody>${rows.join("")}</tbody></table>` : "");
  } else {
    $("#jobResult").classList.add("hidden");
    $("#jobResult").innerHTML = "";
  }
  if (S.jobDetailOpen) renderJobDetail(j);
  syncJobbarSpace();
}

/* ---------------- 任务详情 ---------------- */

function jobStatusText(j) {
  return {
    queued: "排队中", running: "进行中", cancelling: "取消中",
    done: "已完成", error: "失败", cancelled: "已取消"
  }[j.status] || (j.status || "-");
}

function jobDetailCell(k, v) {
  return `<div class="job-detail-cell"><div class="k">${esc(k)}</div><div class="v">${esc(v == null || v === "" ? "-" : String(v))}</div></div>`;
}

function renderJobDetail(j) {
  if (!j) return;
  const pct = jobPct(j);
  const countText = j.total ? `${j.progress || 0}/${j.total}（${pct}%）` : `${j.progress || 0}`;
  const queuePos = j.status === "queued" && j.queue_pos ? `第 ${j.queue_pos} 位` : "-";
  const meta = [
    ["任务", j.title || "-"],
    ["状态", jobStatusText(j)],
    ["阶段", j.stage || "-"],
    ["进度", countText],
    ["已用时间", (j.elapsed || 0) + " 秒"],
    ["任务类型", j.kind || "-"],
    ["排队位置", queuePos],
    ["任务 ID", j.id || "-"],
  ].map(([k, v]) => jobDetailCell(k, v)).join("");
  const result = $("#jobResult").innerHTML.trim();
  const queue = $("#jobList").innerHTML.trim();
  const logs = $("#jobLog").innerHTML.trim();
  const logCount = (j.logs || []).length;
  const summaryText = JSON.stringify(j.summary || {}, null, 2);
  const failedRows = Array.isArray(j.summary?.failed) ? j.summary.failed : [];
  const failedMap = j.summary?.failed_detail && typeof j.summary.failed_detail === "object" ? Object.keys(j.summary.failed_detail) : [];
  const retryCount = failedRows.length || failedMap.length;
  $("#jobModalTitle").textContent = "任务详情";
  $("#jobModalSub").textContent = `${j.id || ""} · ${j.kind || ""}`;
  $("#jobModalBody").innerHTML = `
    <div class="job-detail-grid">${meta}</div>
    ${j.message ? `<div class="job-detail-sec">当前消息</div><div class="hint">${esc(j.message)}</div>` : ""}
    <div class="job-detail-sec" style="display:flex;align-items:center;justify-content:space-between;gap:10px">
      <span>结果汇总${retryCount ? ` · ${retryCount} 项失败` : ""}</span>
      ${retryCount ? `<button class="mini danger" id="jobRetryFailed">只重试失败项</button>` : ""}
    </div>
    <div class="job-result">${result || '<div class="job-detail-empty">暂无结果汇总</div>'}</div>
    <div class="job-detail-sec">任务队列</div>
    <div class="job-list">${queue || '<div class="job-detail-empty">当前没有其他排队任务</div>'}</div>
    <div class="job-detail-sec">运行日志（${logCount} 条）</div>
    <div class="job-log">${logs || '<div class="job-detail-empty">暂无日志</div>'}</div>
    <details class="job-json">
      <summary>原始汇总数据</summary>
      <pre>${esc(summaryText)}</pre>
    </details>`;
  const retry = $("#jobRetryFailed");
  if (retry) retry.addEventListener("click", async () => {
    retry.disabled = true;
    retry.textContent = "提交中…";
    try {
      const d = await api("/api/job/retry", { method: "POST", body: JSON.stringify({ id: j.id }) });
      toast("已提交失败项重试", "ok");
      S.job = d;
      S.jobId = d.id;
      watchJob(d, false);
      renderJobDetail(d);
    } catch (e) {
      toast("重试失败：" + e.message, "err");
      retry.disabled = false;
      retry.textContent = "只重试失败项";
    }
  });
}

function openJobDetail() {
  if (!S.job) return;
  S.jobDetailOpen = true;
  renderJobDetail(S.job);
  $("#jobModal").classList.remove("hidden");
}

function closeJobDetail() {
  S.jobDetailOpen = false;
  $("#jobModal").classList.add("hidden");
}

let _refreshPromise = null;
// 曲库内容签名：任意一次成功刷新后同步，供自动刷新判断后端是否真的变了。
let _libStatsSig = null;
function refreshData() {
  // 并发调用合并成一次；全部拉完再统一重绘，避免扫描完成后统计、专辑、曲目三份数据不同步
  if (_refreshPromise) return _refreshPromise;
  _refreshPromise = Promise.all([loadLibrary(), loadStatus()])
    .then(() => {
      _libStatsSig = JSON.stringify(S.stats || {});
      renderMain();
      if (S.view === "detail") renderDetail();
    })
    .finally(() => { _refreshPromise = null; });
  return _refreshPromise;
}

// 曲库自动刷新：实时监控与自动刮削是后端自发任务，前端不会跟随它们的进度条，
// 页面开着不动就看不到新入库/补好歌词的歌。定时比对 /api/status 的统计快照，
// 曲目数、缺歌词数等真发生变化时才拉全量曲库重绘，纯查询任务不触发。
async function checkLibraryAutoRefresh() {
  try {
    const d = await api("/api/status");
    const sig = JSON.stringify(d.stats || {});
    if (_libStatsSig === null) { _libStatsSig = sig; return; } // 首次只建基线
    if (sig === _libStatsSig) return;
    // 有写库任务正在跑时跳过：任务结束时 finish() 自己会 refreshData，
    // 避免读到中途态触发多余刷新和误报。自动匹配专辑走 live_items 静默刷新，
    // 也不能在这里弹「曲库已更新」的提示。
    if ((d.running || []).some(j => ["scan", "auto", "watchscan", "resolve"].includes(j.kind))) return;
    await refreshData();
    toast("曲库已更新，列表已自动刷新", "ok");
  } catch (_) { /* 轮询失败静默，下一轮重试 */ }
}
function startLibraryAutoRefresh() {
  // 30 秒一次；页面不可见时浏览器会节流定时器，回来时靠 visibilitychange 补一次。
  setInterval(() => {
    if (document.visibilityState === "visible") checkLibraryAutoRefresh().catch(() => {});
  }, 30000);
}

/* ---------------- 设置 ---------------- */
function fmtBytes(n) {
  n = Number(n) || 0;
  if (n >= 1024 * 1024 * 1024) return (n / (1024 * 1024 * 1024)).toFixed(2) + " GB";
  if (n >= 1024 * 1024) return (n / (1024 * 1024)).toFixed(1) + " MB";
  if (n >= 1024) return (n / 1024).toFixed(1) + " KB";
  return n + " B";
}

/* ---------------- 操作记录 ---------------- */

async function openAuditHistory() {
  try {
    const d = await api("/api/audit?limit=200");
    const items = d.items || [];
    const rows = items.map(it => {
      const status = Number(it.status || 0);
      const cls = status >= 400 ? "bad" : (it.action === "恢复备份" ? "warn" : "");
      return `<tr>
        <td>${esc(it.time || "")}</td>
        <td class="${cls}">${esc(it.action || "")}</td>
        <td>${esc(it.user || "-")}</td>
        <td>${status ? esc(String(status)) : "-"}</td>
        <td>${esc(it.detail || it.target || "")}</td>
      </tr>`;
    }).join("");
    showModal("操作记录", "最近 200 条写操作与备份回滚", `
      <div class="hint" style="margin-bottom:12px">只记录动作、目标、操作者和结果，不保存 Cookie、密码或请求正文。新记录在前。</div>
      ${rows ? `<table><thead><tr><th>时间</th><th>动作</th><th>操作者</th><th>状态</th><th>说明</th></tr></thead><tbody>${rows}</tbody></table>` : '<div class="empty">还没有操作记录。保存设置、扫描、修复、写歌词或还原备份后会出现在这里。</div>'}
    `, `<button class="btn small ghost" id="auditModalClose">关闭</button>`);
    const close = $("#auditModalClose");
    if (close) close.addEventListener("click", hideModal);
  } catch (e) {
    toast("读取操作记录失败：" + e.message, "err");
  }
}

async function loadCacheInfo() {
  const box = $("#cacheInfo");
  const btn = $("#btnCacheClear");
  if (!box) return;
  try {
    const d = await api("/api/cache");
    const files = Number(d.files) || 0;
    box.innerHTML = `试听缓存：<b>${files}</b> 个文件，共 <b>${fmtBytes(d.bytes)}</b>（<code>data/playcache</code>）`;
    if (btn) btn.disabled = files === 0;
  } catch (e) {
    box.innerHTML = `<span class="bad">读取失败：${esc(e.message)}</span>`;
    if (btn) btn.disabled = true;
  }
}

function clearPlayCache() {
  confirmDo("清理试听缓存",
    "只会删除 <code>data/playcache</code> 里的试听副本，不会碰音乐库和歌词。<br>删除后下次试听会按需重新生成。",
    "确认清理", async () => {
      const btn = $("#btnCacheClear");
      if (btn) { btn.disabled = true; btn.textContent = "清理中…"; }
      try {
        const d = await api("/api/cache/clear", { method: "POST" });
        toast(d.message || "试听缓存已清理", "ok");
      } catch (e) {
        toast("清理失败：" + e.message, "err");
      } finally {
        if (btn) btn.textContent = "清理试听缓存";
        await loadCacheInfo();
      }
    });
}

function setDrawerTab(name) {
  $$("#drawerTabs .drawer-tab").forEach(b => {
    const on = b.getAttribute("data-dtab") === name;
    b.classList.toggle("active", on);
    b.setAttribute("aria-selected", on ? "true" : "false");
  });
  $$("#drawerPanels .drawer-panel").forEach(p => {
    p.classList.toggle("active", p.getAttribute("data-dpanel") === name);
  });
  const panels = $("#drawerPanels");
  if (panels) panels.scrollTop = 0;
  if (name === "library") loadCacheInfo();
  if (name === "cookie") checkCookies();
}

async function loadAutoScrapeState() {
  const box = $("#autoScrapeState");
  if (!box) return;
  try {
    const s = await api("/api/auto-scrape");
    const when = s.last_run ? new Date(s.last_run * 1000).toLocaleString() : "尚未运行";
    const st = { done: "完成", none: "没有要处理的曲目", error: "失败", scan_error: "扫描失败", scan_busy: "扫描占用中", auto_busy: "已有任务占用" }[s.last_status] || s.last_status || "等待首次运行";
    box.innerHTML = `<b>${esc(st)}</b>${s.busy ? " · 正在检查" : ""}<br><span class="muted">上次：${esc(when)}${s.last_summary ? " · " + esc(s.last_summary) : ""}</span>`;
  } catch (e) {
    box.innerHTML = '<span class="muted">状态读取失败</span>';
  }
}

async function triggerAutoScrape() {
  const btn = $("#btnAutoRun");
  if (btn) { btn.disabled = true; btn.textContent = "检查中…"; }
  try {
    await api("/api/auto-scrape", { method: "POST", body: "{}" });
    toast("已开始检查新增/变更曲目");
    setTimeout(loadAutoScrapeState, 1200);
  } catch (e) {
    toast(e.message || "启动失败", "err");
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = "立即检查新增/变更"; }
  }
}

function notifyFormBody() {
  return {
    email_enabled: $("#cfgNotifyEmail").checked,
    email_host: $("#cfgMailHost").value.trim(),
    email_port: Number($("#cfgMailPort").value) || 465,
    email_tls: $("#cfgMailTls").value !== "0",
    email_user: $("#cfgMailUser").value.trim(),
    // 授权码 / Webhook 是只写字段：GET 不回显，留空表示保留已保存的值。
    email_pass: $("#cfgMailPass").value,
    email_from: $("#cfgMailFrom").value.trim(),
    email_to: $("#cfgMailTo").value.trim(),
    wecom_enabled: $("#cfgNotifyWecom").checked,
    wecom_webhook: $("#cfgWecomHook").value.trim(),
    on_download: $("#cfgNotifyDownload").checked,
    on_auto: $("#cfgNotifyAuto").checked,
    on_error: $("#cfgNotifyError").checked,
  };
}

async function testNotifyChannel(channel) {
  const isEmail = channel === "email";
  const btn = $(isEmail ? "#btnNotifyTestEmail" : "#btnNotifyTestWecom");
  const box = $(isEmail ? "#notifyTestEmailResult" : "#notifyTestWecomResult");
  const label = btn ? btn.textContent : "";
  if (btn) { btn.disabled = true; btn.textContent = "发送中…"; }
  if (box) box.innerHTML = `<span class="muted">正在用当前表单里的${isEmail ? "邮件" : "企业微信"}配置发送…</span>`;
  try {
    // 只测当前通道，并且直接用页面上当前输入，不需要先保存。
    const r = await api("/api/notify/test", { method: "POST", body: JSON.stringify({ notify: notifyFormBody(), channel }) });
    const res = isEmail ? r.email : r.wecom;
    const ok = res === "已发送";
    if (box) box.innerHTML = `<span${ok ? "" : ' style="color:var(--red)"'}>${esc(res || "没有返回结果")}</span>`;
  } catch (e) {
    if (box) box.innerHTML = `<span style="color:var(--red)">${esc(e.message || "发送失败")}</span>`;
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = label; }
  }
}

/* 目录写权限自检：读取服务端缓存的后台探测结果，降权漏勾 ACL 一眼看清。
   结果只代表「目录能建/删新文件」，已有音频文件本身的写权限看各曲目 tag_writable。 */
async function loadDirProbe() {
  const body = $("#dirProbeBody");
  if (!body) return;
  let r;
  try { r = await api("/api/dirprobe"); }
  catch (e) {
    body.innerHTML = `<span style="color:var(--red)">读取自检结果失败：${esc(e.message || e)}</span>`;
    return;
  }
  if (!r.probed) {
    body.innerHTML = `<span class="muted">${r.running ? "探测进行中，结果出来后刷新本页可见…" : (r.dirty ? "目录配置已变更，等当前写盘任务结束后会自动补探一轮，稍后刷新本页可见。" : "还没有探测结果：启动后在后台探测一次，稍后刷新本页可见。")}</span>`;
    return;
  }
  const runningBar = r.running ? `<div class="hint" style="font-size:12px;color:var(--accent,#4a90d9)">⏳ 有一轮探测正在进行，本页结果是上次缓存，稍后自动更新。</div>` : "";
  // dirty：配置变过但探测被写盘任务推迟。可能因上一轮探测占着锁而排到下一个
  // 任务槽位释放，这里如实告知，避免「提示了探测却一直没结果」。
  const dirtyBar = (!r.running && r.dirty) ? `<div class="hint" style="font-size:12px;color:var(--accent,#4a90d9)">⏳ 目录配置已变更，等当前写盘任务结束后会自动补探一轮。</div>` : "";
  const list = r.results || [];
  if (!list.length) {
    body.innerHTML = `<span class="muted">未配置音乐目录，填好保存后会自动探测。</span>`;
    return;
  }
  const rows = list.map(p => {
    const rw = !p.readable
      ? `读 <span style="color:var(--red)">✕</span> / 写 <span style="color:var(--red)">✕</span>`
      : p.writable
        ? `读 <span style="color:var(--green)">✓</span> / 写 <span style="color:var(--green)">✓</span>`
        : `读 <span style="color:var(--green)">✓</span> / 写 <span style="color:var(--red)">✕</span>`;
    const subTxt = p.truncated
      ? `子目录 ≥${p.sub_total}（超出上限，已探测前 ${Math.max(p.checked - 1, 0)} 个，其余请人工检查）`
      : `子目录 ${p.sub_total} 个已全部探测`;
    const fails = (p.failed || []).map(f =>
      `<div style="margin-left:14px;font-size:11.5px;color:var(--red)">✕ 不可写：${esc(f)}</div>`).join("")
      + ((p.failed || []).length >= 8 ? `<div class="muted" style="margin-left:14px;font-size:11px">…仅列出前 8 个失败目录，请人工检查其余目录</div>` : "");
    return `<div style="padding:6px 0;border-bottom:1px dashed rgba(127,127,127,.25)">
      <div style="font-size:12.5px"><b style="word-break:break-all">${esc(p.dir)}</b> — ${rw}<br>
      <span class="muted" style="font-size:11.5px">${esc(subTxt)}</span></div>${fails}</div>`;
  }).join("");
  body.innerHTML = (runningBar || "") + (dirtyBar || "") + rows
    + `<div class="hint" style="margin-top:8px;font-size:11.5px">探测时间 ${esc(r.at)}。「可写」= 目录能建/删新文件；已有音频文件本身的写权限另见曲目的「标签可写」状态。</div>`;
}

async function refreshDirProbe(btn) {
  btn.disabled = true; const old = btn.textContent; btn.textContent = "探测中…";
  try {
    const r = await api("/api/dirprobe/refresh", { method: "POST" });
    // 后端 TryLock 拒绝了重复触发（已有一轮在跑）时明确提示，不让用户以为重探已生效。
    if (r && r.already_running) toast("已有一轮探测在进行中，正在展示其结果，无需重复触发");
  } catch (e) { toast("触发探测失败：" + e.message, "err"); }
  // 探测在后台异步跑，2.5s / 6s 各拉一次结果；第二次拉完恢复按钮。
  setTimeout(loadDirProbe, 2500);
  setTimeout(async () => { await loadDirProbe(); btn.disabled = false; btn.textContent = old; }, 6000);
}

async function openDrawer(tab) {
  // 安装脚本写入的音乐库路径在后端 config.json 里，打开设置时重新拉一次，保证直接带出而不是空框
  try { S.config = await api("/api/config"); } catch (e) {}
  const c = S.config;
  $("#cfgDirs").value = (c.music_dirs || []).join("\n");
  loadDirProbe();
  $("#cfgScore").value = c.min_match_score != null ? c.min_match_score : 65;
  $("#cfgExisting").value = c.existing_compare || "auto";
  $("#cfgExclude").value = (c.exclude_dirs || []).join(",");
  $("#cfgArtistAliases").value = (c.artist_aliases || []).join("\n");
  const p = c.providers || {};
  $("#cfgLrclib").checked = !!p.lrclib;
  $("#cfgNetease").checked = !!p.netease;
  $("#cfgQq").checked = !!p.qq;
  $("#cfgLrclibContact").value = (c.lrclib || {}).contact || "";
  // Cookie 是只写字段：GET 不回显明文，输入框始终留空；用显眼的标签展示保存状态，
  // 避免用户看到空框误以为「保存了又没了」。
  const cn = $("#cfgCookieNetease"), cq = $("#cfgCookieQq");
  cn.value = ""; cq.value = "";
  renderCookieSaved();
  invalidateCookieState("Netease");
  invalidateCookieState("Qq");
  $("#cfgProxy").value = (c.net || {}).proxy || "";
  $("#cfgIpv4").checked = (c.net || {}).prefer_ipv4 !== false;
  $("#cfgTrustedProxies").value = (c.trusted_proxies || []).join("\n");
  $("#cfgGatewayAdmins").value = (c.gateway_admins || []).join("\n");
  $("#cfgRenameAudio").checked = !!c.rename_audio_with_lrc;
  $("#cfgTagWrite").checked = !!c.tag_write;
  // 这三项默认是 true，用 !==false 兼容缺少字段的老配置。
  $("#cfgSkipHidden").checked = c.skip_hidden !== false;
  $("#cfgScanWorkers").value = c.scan_workers || 4;
  $("#cfgWriteInstLrc").checked = c.write_instrumental_lrc !== false;
  const a = c.auto_scrape || {};
  $("#cfgAutoEnabled").checked = !!a.enabled;
  $("#cfgAutoBatch").value = a.max_batch || 200;
  const wf = c.watch || {};
  $("#cfgWatchEnabled").checked = wf.enabled !== false;
  $("#cfgWatchDebounce").value = wf.debounce_seconds || 30;
  const n = c.notify || {};
  $("#cfgNotifyEmail").checked = !!n.email_enabled;
  $("#cfgMailHost").value = n.email_host || "";
  $("#cfgMailPort").value = n.email_port || 465;
  $("#cfgMailTls").value = n.email_tls === false ? "0" : "1";
  $("#cfgMailUser").value = n.email_user || "";
  $("#cfgMailPass").value = "";
  $("#cfgMailPass").placeholder = n.email_pass_set ? "已保存授权码，留空保持不变" : "留空则保持原密码";
  $("#cfgMailFrom").value = n.email_from || "";
  $("#cfgMailTo").value = n.email_to || "";
  $("#cfgNotifyWecom").checked = !!n.wecom_enabled;
  $("#cfgWecomHook").value = "";
  $("#cfgWecomHook").placeholder = n.wecom_webhook_set ? "已保存 Webhook，留空保持不变；填新值可覆盖" : "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...";
  $("#cfgNotifyDownload").checked = n.on_download !== false;
  $("#cfgNotifyAuto").checked = n.on_auto !== false;
  $("#cfgNotifyError").checked = n.on_error !== false;
  $("#cfgUser").value = c.username || "admin";
  $("#cfgPwd").value = "";
  $("#cfgPwdCur").value = "";
  $("#cfgListenPort").value = c.listen_port || 8899;
  setDrawerTab(tab || "library");
  setDrawerOpen(true);
  loadSourceHealth(false);
  loadAutoScrapeState();
}

let drawerScrollY = 0;
function setDrawerOpen(open) {
  const d = $("#drawer");
  if (!d) return;
  const wasOpen = !d.classList.contains("hidden");
  d.classList.toggle("hidden", !open);
  document.documentElement.classList.toggle("drawer-open", open);
  document.body.classList.toggle("drawer-open", open);
  if (open && !wasOpen) {
    // 只给 body 加 overflow:hidden 时，桌面端右侧仍能拖动 html 的滚动条。
    // 固定 body 并记住原滚动位置，关闭时无跳动地恢复。
    drawerScrollY = window.scrollY || 0;
    document.body.style.top = `-${drawerScrollY}px`;
  } else if (!open && wasOpen) {
    document.body.style.top = "";
    window.scrollTo(0, drawerScrollY);
  }
}

function closeDrawer() {
  setDrawerOpen(false);
}

/* 接口状态 / 体检 */
const SRC_STATE = {
  ok: { text: "正常", cls: "ok" },
  empty: { text: "无结果", cls: "warn" },
  degraded: { text: "被风控降级", cls: "bad" },
  down: { text: "不可用", cls: "bad" },
  warn: { text: "受限", cls: "warn" },
  unknown: { text: "未检测", cls: "" },
};

function renderSourceHealth(d) {
  const box = $("#srcHealth");
  if (!box) return;
  const list = (d && d.sources) || {};
  const names = Object.keys(list);
  if (!names.length) { box.innerHTML = '<span class="muted">尚未检测</span>'; return; }
  box.innerHTML = names.map(n => {
    const s = list[n] || {};
    const st = SRC_STATE[s.state] || SRC_STATE.unknown;
    const when = s.ts ? new Date(s.ts * 1000).toLocaleTimeString() : "";
    return `<div class="src-row">
      <span class="src-name">${esc(n)}</span>
      <span class="src-tag ${st.cls}">${st.text}</span>
      <span class="src-msg">${esc(s.message || "")}</span>
      <span class="src-time">${esc(when)}</span>
    </div>`;
  }).join("");
}

async function loadSourceHealth(probe) {
  const box = $("#srcHealth");
  if (probe && box) box.innerHTML = '<span class="muted"><span class="spin"></span>正在请求三个源…</span>';
  try {
    const d = await api("/api/sources" + (probe ? "?probe=1" : ""));
    renderSourceHealth(d);
    if (probe) {
      const sample = d.sample || {};
      toast(`体检完成：网易云 ${sample.netease || 0} 条，QQ ${sample.qq || 0} 条，QQ 歌词${sample.qq_lyric ? "正常" : "失败"}`);
    }
  } catch (e) {
    if (box) box.innerHTML = `<span class="muted">检测失败：${esc(e.message)}</span>`;
  }
}

/* Cookie 保存状态：GET 不回显明文，只回传是否已保存 + 字符数 */
function renderCookieSaved() {
  const c = (S.config || {}).cookies || {};
  const set = c.set || {}, sizes = c.len || {};
  [["Netease", "netease", "MUSIC_U=...; __csrf=...; os=pc"],
   ["Qq", "qq", "uin=...; qm_keyst=...; qqmusic_key=..."]].forEach(([suffix, key, sample]) => {
    const badge = $("#ckSaved" + suffix);
    const input = $("#cfgCookie" + suffix);
    const btn = $("#ckClear" + suffix);
    const on = !!set[key + "_set"];
    const n = Number(sizes[key]) || 0;
    if (badge) {
      badge.className = "ck-saved " + (on ? "on" : "off");
      badge.textContent = on ? `✓ 已保存（${n} 字符，明文不回显）` : "未保存";
    }
    if (input) input.placeholder = on ? "留空 = 沿用已保存的 Cookie；粘贴新值可覆盖" : sample;
    if (btn) {
      btn.style.display = on ? "" : "none";
      btn.dataset.armed = "";
      btn.classList.remove("armed");
      btn.textContent = "清除已保存";
    }
  });
}

/* 失效的 Cookie 需要显式清除：留空保存是「保留」语义，清空输入框并不会删除 */
async function clearCookie(platform, suffix, btn) {
  if (btn && btn.dataset.armed !== "1") {
    btn.dataset.armed = "1";
    btn.classList.add("armed");
    btn.textContent = "再点一次确认清除";
    setTimeout(() => {
      if (!btn.isConnected) return;
      btn.dataset.armed = "";
      btn.classList.remove("armed");
      btn.textContent = "清除已保存";
    }, 4000);
    return;
  }
  const label = platform === "netease" ? "网易云" : "QQ 音乐";
  try {
    await api("/api/config", { method: "POST", body: JSON.stringify({ cookies: { clear: [platform] } }) });
    S.config = await api("/api/config");
    const input = $("#cfgCookie" + suffix);
    if (input) input.value = "";
    renderCookieSaved();
    invalidateCookieState(suffix);
    toast(`${label} Cookie 已清除，该平台将退回匿名访问`);
  } catch (e) {
    toast("清除失败：" + (e.message || ""), "err");
  }
}

/* Cookie 登录态检测 */
const COOKIE_STATE = {
  ok: { text: "有效", cls: "ok" },
  bad: { text: "失效", cls: "bad" },
  warn: { text: "受限", cls: "warn" },
  unset: { text: "未填写", cls: "warn" },
  unknown: { text: "未检测", cls: "" },
};

function renderCookieState(suffix, d) {
  const box = $("#cookieState" + suffix);
  if (!box) return;
  if (!d) {
    box.innerHTML = '<span class="muted">未检测</span>';
    return;
  }
  const st = COOKIE_STATE[d.state] || COOKIE_STATE.unknown;
  const when = d.ts ? new Date(d.ts * 1000).toLocaleTimeString() : "";
  box.innerHTML = `<span class="src-tag ${st.cls}">${st.text}</span>` +
    `<span class="src-msg">${esc(d.message || "")}</span>` +
    (when ? `<span class="src-time">${esc(when)}</span>` : "");
}

let cookieCheckTimer = 0;
let cookieCheckSeq = 0;

function invalidateCookieState(suffix) {
  cookieCheckSeq++;
  clearTimeout(cookieCheckTimer);
  renderCookieState(suffix, null);
}

function scheduleCookieCheck() {
  clearTimeout(cookieCheckTimer);
  cookieCheckTimer = setTimeout(checkCookies, 500);
}

async function checkCookies() {
  clearTimeout(cookieCheckTimer);
  const seq = ++cookieCheckSeq;
  const net = $("#cfgCookieNetease").value.trim();
  const qq = $("#cfgCookieQq").value.trim();
  const payload = {};
  // 输入框为空时不要传空串：后端会沿用 config.json 里已保存的 Cookie。
  // 保存后输入框不回显明文，若把空串传过去，检测会误报「未填写」，
  // 让人误以为 Cookie 没保存上。只有粘贴了新值才用它做临时检测。
  if (net) payload.netease = net;
  if (qq) payload.qq = qq;
  ["Netease", "Qq"].forEach(k => {
    const box = $("#cookieState" + k);
    if (box) box.innerHTML = '<span class="muted"><span class="spin"></span>正在检测登录态…</span>';
  });
  try {
    const d = await api("/api/cookie/check", {
      method: "POST", body: JSON.stringify(payload)
    });
    if (seq !== cookieCheckSeq) return;
    renderCookieState("Netease", d.netease);
    renderCookieState("Qq", d.qq);
  } catch (e) {
    if (seq !== cookieCheckSeq) return;
    ["Netease", "Qq"].forEach(k => {
      const box = $("#cookieState" + k);
      if (box) box.innerHTML = `<span class="src-tag bad">失败</span><span class="src-msg">${esc(e.message)}</span>`;
    });
  }
}


/* 网络诊断：DNS / TCP / TLS / HTTP 分层结果 */
function renderNet(d) {
  const box = $("#netResult");
  if (!box) return;
  const rows = d.rows || [];
  const cell = (o, okText) => {
    if (!o) return '<span class="muted">—</span>';
    return o.ok ? `<span class="ok">${okText} ${o.ms}ms</span>` : `<span class="bad">${esc((o.err || "失败").slice(0, 46))}</span>`;
  };
  box.innerHTML = `<div class="hint" style="margin-bottom:10px">${esc(d.verdict || "")}</div>
    <table class="net-table"><thead><tr>
      <th>域名</th><th>IPv4</th><th>TCP4</th><th>TLS4</th><th>TCP6</th><th>HTTPS</th>
    </tr></thead><tbody>${rows.map(r => `<tr>
      <td>${esc(r.host)}</td>
      <td class="muted">${esc((r.ipv4 || []).join(", ").slice(0, 40))}</td>
      <td>${cell(r.tcp4, "通")}</td>
      <td>${cell(r.tls4, "握手")}</td>
      <td>${cell(r.tcp6, "通")}</td>
      <td>${cell(r.http, "HTTP")}</td>
    </tr>`).join("")}</tbody></table>`;
}

async function runNetprobe() {
  const box = $("#netResult");
  if (box) box.innerHTML = '<span class="muted"><span class="spin"></span>正在分层探测各域名（最多约 20 秒）…</span>';
  try {
    const d = await api("/api/netprobe");
    renderNet(d);
  } catch (e) {
    if (box) box.innerHTML = `<span class="muted">诊断失败：${esc(e.message)}</span>`;
  }
}

async function lookupArtistAliases() {
  const btn = $("#btnArtistLookup");
  const info = $("#artistLookupInfo");
  if (!btn || !info) return;
  btn.disabled = true;
  btn.textContent = "查询中…";
  info.innerHTML = '<span class="muted">正在逐个查询网易云歌手搜索，歌手多时需要一会儿…</span>';
  try {
    // 联网查询最多 120 秒，改为后台任务避免网关 504；结果从 job.summary 取回。
    const d = await runQueryJob(api("/api/artist-aliases/suggest", { method: "POST", body: "{}" }), "联网查询歌手别名");
    if (d.__error__) throw new Error(d.__error__);
    const box = $("#cfgArtistAliases");
    const existing = new Set(box.value.split("\n").map(s => s.trim()).filter(Boolean));
    const add = [];
    (d.groups || []).forEach(g => (g.lines || []).forEach(line => {
      if (!existing.has(line)) { existing.add(line); add.push(line); }
    }));
    if (add.length) {
      box.value = (box.value.trim() ? box.value.trim() + "\n" : "") + add.join("\n");
    }
    const extra = d.truncated ? `；另有 ${d.truncated} 位歌手未查询，可分批处理` : "";
    const firstErr = (d.errors || [])[0];
    const errText = firstErr ? `；首个错误：${firstErr}` : "";
    info.innerHTML = `<span class="${add.length ? "ok" : "muted"}">${esc(d.note || "")}${extra}${esc(errText)}。${add.length ? "已填入 " + add.length + " 条别名草稿，确认无误后点「保存设置」，再重新扫描音乐库。" : "没有新的可确定别名。"}</span>`;
  } catch (e) {
    info.innerHTML = `<span class="bad">查询失败：${esc(e.message)}</span><br><button class="btn small ghost" id="aliasRetry">重试查询</button>`;
    const retry = $("#aliasRetry");
    if (retry) retry.addEventListener("click", lookupArtistAliases);
  } finally {
    btn.disabled = false;
    btn.textContent = "开始查询";
  }
}

async function saveConfig() {
  const btn = $("#cfgSave");
  if (btn) { btn.disabled = true; btn.textContent = "保存中…"; }
  try {
  const newNetCookie = $("#cfgCookieNetease").value.trim();
  const newQqCookie = $("#cfgCookieQq").value.trim();
  const scoreText = $("#cfgScore").value.trim();
  const score = scoreText === "" ? 65 : Number(scoreText);
  const body = {
    music_dirs: $("#cfgDirs").value.split("\n").map(s => s.trim()).filter(Boolean),
    min_match_score: Number.isFinite(score) ? score : 65,
    existing_compare: $("#cfgExisting").value,
    exclude_dirs: $("#cfgExclude").value.split(",").map(s => s.trim()).filter(Boolean),
    artist_aliases: $("#cfgArtistAliases").value.split("\n").map(s => s.trim()).filter(Boolean),
    providers: { lrclib: $("#cfgLrclib").checked, netease: $("#cfgNetease").checked, qq: $("#cfgQq").checked },
    lrclib: { contact: $("#cfgLrclibContact").value.trim(), app_id: ((S.config || {}).lrclib || {}).app_id || "" },
    cookies: { netease: newNetCookie, qq: newQqCookie },
    net: { proxy: $("#cfgProxy").value.trim(), prefer_ipv4: $("#cfgIpv4").checked },
    trusted_proxies: $("#cfgTrustedProxies").value.split("\n").map(s => s.trim()).filter(Boolean),
    gateway_admins: $("#cfgGatewayAdmins").value.split("\n").map(s => s.trim()).filter(Boolean),
    rename_audio_with_lrc: $("#cfgRenameAudio").checked,
    tag_write: $("#cfgTagWrite").checked,
    skip_hidden: $("#cfgSkipHidden").checked,
    scan_workers: Math.max(1, Math.min(8, Number($("#cfgScanWorkers").value) || 4)),
    write_instrumental_lrc: $("#cfgWriteInstLrc").checked,
    auto_scrape: {
      enabled: $("#cfgAutoEnabled").checked,
      max_batch: Number($("#cfgAutoBatch").value) || 200,
      last_run: ((S.config || {}).auto_scrape || {}).last_run || 0,
      last_status: ((S.config || {}).auto_scrape || {}).last_status || "",
      last_summary: ((S.config || {}).auto_scrape || {}).last_summary || "",
    },
    watch: {
      enabled: $("#cfgWatchEnabled").checked,
      debounce_seconds: Number($("#cfgWatchDebounce").value) || 30,
    },
    notify: notifyFormBody(),
  };
  const prevDirs = ((S.config || {}).music_dirs || []).join("\n");
  const prevExcl = ((S.config || {}).exclude_dirs || []).join(",");
  await api("/api/config", { method: "POST", body: JSON.stringify(body) });
  S.config = await api("/api/config");
  // Cookie 明文不回显：主动清空输入框并刷新「已保存」标签，避免下次
  // 打开设置看到空框误以为没保存。
  $("#cfgCookieNetease").value = "";
  $("#cfgCookieQq").value = "";
  renderCookieSaved();
  const savedCookies = [];
  if (newNetCookie) savedCookies.push("网易云");
  if (newQqCookie) savedCookies.push("QQ 音乐");
  closeDrawer();
  // 音乐目录/排除目录变了，后端正在后台重探：抽屉已关，给一句提示，
  // 用户重新打开设置就能看到新目录的自检结果。
  const dirsChanged = $("#cfgDirs").value.split("\n").map(s => s.trim()).filter(Boolean).join("\n") !== prevDirs
    || $("#cfgExclude").value.split(",").map(s => s.trim()).filter(Boolean).join(",") !== prevExcl;
  const baseMsg = savedCookies.length
    ? `${savedCookies.join("、")} Cookie 已保存并生效（出于安全不回显明文，输入框保持空白）`
    : "设置已保存";
  toast(baseMsg + (dirsChanged ? "；音乐目录已变化，将在后台重新探测写权限（有任务在写盘时自动顺延）" : ""));
  } catch (e) {
    toast("保存失败：" + (e.message || "请检查填写内容"), "err");
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = "保存设置"; }
  }
}

/* ---------------- 全自动弹窗 ---------------- */
function openAutoModal() {
  if (!(S.config.music_dirs || []).length) {
    toast("请先在「目录设置」里添加音乐库路径", "err");
    return openDrawer();
  }
  const scope = S.selAlbums.size;
  showModal("全自动整理", "全库走完整流程：扫描 → 专辑匹配 → 纯音乐 → 下载/补轴 → 本地修复 → 简繁/中英/抬头", `
    <div class="checks">
      <label><input type="checkbox" id="autoDry"> 仅预检，不写入任何文件</label>
      <label><input type="checkbox" id="autoLocal" checked> 本地修复：乱码、时间轴、文件名、重复行，并统一简繁/中英/抬头</label>
      <label><input type="checkbox" id="autoDl" checked> 匹配缺失歌词 / 已有歌词但无时间轴（智能择优源）</label>
      <label><input type="checkbox" id="autoAlbum" checked> 先自动匹配平台专辑；失败后按单曲逐首补</label>
      <label><input type="checkbox" id="autoInst" checked> 纯音乐自动写占位歌词</label>
      <label><input type="checkbox" id="autoMeta" checked> 自动补齐歌词抬头（ti / ar / al）</label>
      <label><input type="checkbox" id="autoTag"> 同时刮削音频标签 / 封面（会改写音频文件并嵌入封面）</label>
      <label><input type="checkbox" id="autoScope" ${scope ? "" : "disabled"} ${scope ? "checked" : ""}> 仅处理已选 ${scope || 0} 张专辑（不勾选则整个音乐库）</label>
    </div>
    <div class="hint">简繁：${esc({off:"不转换",t2s:"繁转简",s2t:"简转繁"}[S.zhMode] || S.zhMode)}；中英：${esc({inter:"交错",merge:"合并",std:"标准"}[S.bi] || S.bi)}。真正写入前会在原目录留底并做写后校验，校验不过自动还原；勾选「仅预检」则只报告计划，不改任何文件。</div>
    <div class="cand-foot"><button class="btn small ghost" id="autoCancel">取消</button>
      <button class="btn primary" id="autoStart">开始整理</button></div>`);
  $("#autoCancel").addEventListener("click", hideModal);
  $("#autoStart").addEventListener("click", async () => {
    const body = {
      dry_run: $("#autoDry").checked,
      local_fix: $("#autoLocal").checked,
      download: $("#autoDl").checked,
      tag_fix: $("#autoTag").checked,
      album_match: $("#autoAlbum").checked,
      instrumental: $("#autoInst").checked,
      fill_meta: $("#autoMeta").checked,
      zh_convert: S.zhMode === "t2s",
      zh: S.zhMode,
      bi: S.bi || "std",
    };
    if ($("#autoScope").checked && S.selAlbums.size) body.album_ids = Array.from(S.selAlbums);
    hideModal();
    await startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }), "启动全自动");
  });
}

/* ---------------- 菜单动作 ---------------- */
function bindMenuActions() {
  const box = $("#toolActions");
  if (!box) return;
  box.addEventListener("click", async e => {
    const b = e.target.closest("[data-mact]");
    if (!b || b.disabled) return;
    const act = b.getAttribute("data-mact");
    const aids = albumScopeIds();
    const tids = selectedTrackIds();
    try {
      switch (act) {
        case "sel_all": selectCurrentList(true); break;
        case "sel_none": selectCurrentList(false); break;
        case "dir_edittags":
          if (!S.dirFilter) return toast("请先在左侧选一个目录", "err");
          if (!selectedTracksInDir(S.dirFilter).length) return toast("请先在右侧勾选要修改的曲目", "err");
          openDirTagsEditor(S.dirFilter); break;
        case "album_verify":
          if (!aids.length) return toast("先勾选专辑", "err");
          await verifyContent(aids); break;
        case "album_plan":
          if (!aids.length) return toast("先勾选专辑", "err");
          await autoProcessAlbums(aids, `整理所选（${aids.length} 张）`); break;
        case "album_auto":
          if (!aids.length) return toast("先勾选专辑", "err");
          await autoProcessAlbums(aids); break;
        case "album_match":
          if (!aids.length) return toast("先勾选专辑", "err");
          matchAlbums(aids); break;
        case "album_autoresolve": {
          const list = aids.length ? aids : viewAlbums().map(a => a.id);
          if (!list.length) return toast("当前没有可自动匹配的专辑", "err");
          await resolveAlbums(list, true);
          break;
        }
        case "album_download":
          if (!aids.length) return toast("先勾选专辑", "err");
          await downloadAlbums(aids); break;
        case "album_resolve":
          if (!aids.length) return toast("先勾选专辑", "err");
          resolveAlbums(aids, true); break;
        case "album_tag":
          if (!aids.length) return toast("先勾选专辑", "err");
          await scrapeAlbumTags(aids); break;
        case "album_redownload":
          if (!aids.length) return toast("先勾选专辑", "err");
          await downloadAlbums(aids, true); break;
        case "album_mark":
          await markAlbums(aids, "perfect", true); break;
        case "album_fix":
          await batchFixAlbums(aids); break;
        case "track_download":
          await downloadTracks(tids); break;
        case "track_tag":
          if (!tids.length) return toast("先勾选曲目", "err");
          await scrapeTrackTags(tids); break;
        case "track_quick_severe":
          await batchFixSelected("high"); break;
        case "track_quick_warn":
          await batchFixSelected("warn"); break;
        case "track_mark":
        case "track_perfect":
          if (!tids.length) return toast("先勾选曲目", "err");
          confirmDo("跳过并锁定", `将把选中的 ${tids.length} 首标为「已处理」。歌词文件不会被修改，之后不会反复提示这些问题。`, "确认锁定", () => flagTracks(tids, "perfect", true));
          break;
        case "track_inst":
          await flagTracks(tids, "instrumental", true); break;
        case "track_clear":
          await flagTracks(tids, "clear", false); break;
        case "track_bilingual":
          await batchFixTracks(["merge_bilingual"]); break;
        case "track_quickfix":
          await batchFixTracks([]); break;
        case "track_verify":
          await verifyContent([], tids); break;
      }
    } catch (err) {
      toast("操作失败：" + err.message, "err");
    }
  });
}

/* ---------------- 事件绑定 ---------------- */
function bindEvents() {
  $("#stats").addEventListener("click", e => {
    const stat = e.target.closest("[data-stat]");
    if (stat) openStatTracks(stat.getAttribute("data-stat"));
  });
  $("#btnSettings").addEventListener("click", () => openDrawer("library"));
  const themeBtn = $("#btnTheme");
  if (themeBtn) themeBtn.addEventListener("click", () => openDrawer("appearance"));
  const sb = $("#btnSidebar");
  if (sb) sb.addEventListener("click", () => setSidebar(!document.body.classList.contains("side-open")));
  const sbc = $("#btnSidebarClose");
  if (sbc) sbc.addEventListener("click", () => setSidebar(false));
  const mt = $("#btnMoreTools");
  if (mt) mt.addEventListener("click", () => setMoreTools(!$("#menuSettings").classList.contains("more-open")));
  $("#drawerClose").addEventListener("click", closeDrawer);
  const drawerTabs = $("#drawerTabs");
  if (drawerTabs) drawerTabs.addEventListener("click", e => {
    const b = e.target.closest("[data-dtab]");
    if (!b) return;
    setDrawerTab(b.getAttribute("data-dtab"));
  });
  $("#cfgSave").addEventListener("click", saveConfig);
  const btnAuditOpen = $("#btnAuditOpen");
  if (btnAuditOpen) btnAuditOpen.addEventListener("click", openAuditHistory);
  const btnAutoRun = $("#btnAutoRun");
  if (btnAutoRun) btnAutoRun.addEventListener("click", triggerAutoScrape);
  const btnNotifyTestEmail = $("#btnNotifyTestEmail");
  if (btnNotifyTestEmail) btnNotifyTestEmail.addEventListener("click", () => testNotifyChannel("email"));
  const btnNotifyTestWecom = $("#btnNotifyTestWecom");
  if (btnNotifyTestWecom) btnNotifyTestWecom.addEventListener("click", () => testNotifyChannel("wecom"));
  const btnDirProbe = $("#btnDirProbeRefresh");
  if (btnDirProbe) btnDirProbe.addEventListener("click", () => refreshDirProbe(btnDirProbe));
  const btnPwd = $("#btnPwdSave");
  if (btnPwd) btnPwd.addEventListener("click", async () => {
    const username = $("#cfgUser").value.trim();
    const password = $("#cfgPwd").value;
    const curInput = $("#cfgPwdCur");
    const current_password = curInput ? curInput.value : "";
    if (!current_password) return toast("请先填写当前密码", "err");
    if (password && password.length < 8) return toast("新密码至少 8 位", "err");
    if (!password && !username) return toast("没有要修改的内容", "err");
    try {
      const r = await api("/api/password", {
        method: "POST", body: JSON.stringify({ username, password, current_password })
      });
      $("#cfgPwd").value = "";
      if (curInput) curInput.value = "";
      if (password) {
        toast("账号密码已更新，其它设备的登录已失效，请重新登录", "ok");
        setTimeout(() => location.replace((API_BASE || "") + "/"), 800);
      } else {
        toast("账号已更新：" + (r.username || username), "ok");
      }
      refreshData();
    } catch (e) {
      toast("保存失败：" + e.message, "err");
    }
  });
  const btnLogout = $("#btnLogout");
  if (btnLogout) btnLogout.addEventListener("click", async () => {
    btnLogout.disabled = true;
    try {
      await api("/api/logout", { method: "POST", body: "{}" });
    } catch (e) {
      // 会话已失效也照样回登录页
    }
    location.replace((API_BASE || "") + "/login.html");
  });
  ["Netease", "Qq"].forEach(k => {
    const input = $("#cfgCookie" + k);
    if (input) {
      input.addEventListener("input", () => invalidateCookieState(k));
      input.addEventListener("change", scheduleCookieCheck);
    }
  });
  [["Netease", "netease"], ["Qq", "qq"]].forEach(([k, p]) => {
    const btn = $("#ckClear" + k);
    if (btn) btn.addEventListener("click", () => clearCookie(p, k, btn));
  });
  $("#btnProbe").addEventListener("click", () => loadSourceHealth(true));
  $("#btnNetprobe").addEventListener("click", runNetprobe);
  const btnCache = $("#btnCacheClear");
  if (btnCache) btnCache.addEventListener("click", clearPlayCache);
  const btnAliases = $("#btnArtistLookup");
  if (btnAliases) btnAliases.addEventListener("click", lookupArtistAliases);

  $("#btnScan").addEventListener("click", async () => {
    if (!(S.config.music_dirs || []).length) { toast("请先添加音乐目录", "err"); return openDrawer(); }
    const full = !!($("#scanFull") && $("#scanFull").checked);
    await startJob(api("/api/scan", { method: "POST", body: JSON.stringify(Object.assign({ bi: S.bi || "std" }, full ? { full: true } : {})) }),
                   full ? "扫描（全量）" : "扫描");
  });

  $("#btnAuto").addEventListener("click", openAutoModal);
  $("#btnSelectAll").addEventListener("click", () => {
    if (S.view === "detail" && S.currentAlbum) {
      // 专辑详情里「全选当前」= 勾上这张专辑的所有曲目，方便批量标记
      const al = (S.lib.albums || []).find(a => a.id === S.currentAlbum);
      (al && al.tracks || []).forEach(t => S.selTracks.add(t.id));
      renderMain();
      return;
    }
    // 列表/曲目页只选当前这一屏列表，不再悄悄选全库
    selectCurrentList(true);
  });
  $("#btnClearSel").addEventListener("click", () => {
    S.selAlbums.clear(); S.selArtists.clear(); S.selTracks.clear();
    renderTree(); renderMain();
  });
  bindMenuActions();
  $("#btnReport").addEventListener("click", () => { window.location.href = API_BASE + "/api/report?format=csv"; });
  $("#btnCheckUpdate").addEventListener("click", checkUpdateNow);
  $("#dryRun").addEventListener("change", e => { S.dryRun = e.target.checked; });
  window.addEventListener("resize", syncJobbarSpace);
  const zhEl = $("#zhMode"), biEl = $("#biMode");
  zhEl.value = localStorage.getItem("ld_zh") || "off";
  S.zhMode = zhEl.value;
  zhEl.addEventListener("change", e => {
    S.zhMode = e.target.value;
    localStorage.setItem("ld_zh", S.zhMode);
  });
  biEl.value = localStorage.getItem("ld_bi") || "inter";
  S.bi = biEl.value;
  biEl.addEventListener("change", e => {
    S.bi = e.target.value;
    localStorage.setItem("ld_bi", S.bi);
  });

  $$("#sideTabs .side-tab").forEach(b => b.addEventListener("click", () => {
    const tab = b.getAttribute("data-stab");
    if (tab === S.sideTab) return;
    // 两种模式各自保存/还原状态，互不干扰；不再共用一套字段、不再硬重置。
    saveMode(S.sideTab);
    restoreMode(tab);
    $$("#sideTabs .side-tab").forEach(x => x.classList.toggle("active", x === b));
    const input = $("#treeSearch");
    if (input) {
      input.value = S.treeSearch;
      input.placeholder = tab === "dir" ? "搜索目录 / 歌曲" : "搜索歌手 / 专辑 / 歌曲";
    }
    renderTree();
    renderMain();
  }));
  $("#treeSearch").addEventListener("input", e => { S.treeSearch = e.target.value; renderTree(); });
  bindGridSearch();
  $("#jobDetail").addEventListener("click", () => openJobDetail());
  $("#jobModalClose").addEventListener("click", closeJobDetail);
  $("#jobClose").addEventListener("click", () => { $("#jobbar").classList.add("hidden"); $("#jobbarSlot").classList.add("hidden"); syncJobbarSpace(); });
  $("#jobCancel").addEventListener("click", cancelJob);
  $("#modalClose").addEventListener("click", hideModal);
  $("#noticeClose").addEventListener("click", closeNotice);
  $("#noticeClose2").addEventListener("click", closeNotice);
  // Esc 也能关弹窗（鼠标误点不用管，键盘更稳）
  document.addEventListener("keydown", e => {
    if (e.key !== "Escape") return;
    if (!$("#noticeModal").classList.contains("hidden")) return closeNotice();
    if (!$("#jobModal").classList.contains("hidden")) return closeJobDetail();
    if (!$("#modal").classList.contains("hidden")) return hideModal();
    if (!$("#drawer").classList.contains("hidden")) return closeDrawer();
  });
  $("#noticeCopy").addEventListener("click", async () => {
    const text = NOTICE.msg || "";
    try {
      await navigator.clipboard.writeText(text);
      toast("已复制到剪贴板");
    } catch (e) {
      const ta = document.createElement("textarea");
      ta.value = text; ta.style.position = "fixed"; ta.style.opacity = "0";
      document.body.appendChild(ta); ta.select();
      try { document.execCommand("copy"); toast("已复制到剪贴板"); }
      catch (_) { toast("复制失败，请手动选中文本", "err"); }
      ta.remove();
    }
  });
}

/* ---------------- 启动 ---------------- */
async function loadVersion() {
  try {
    const r = await fetch(apiUrl("/api/health"), { cache: "no-store" });
    const j = await r.json();
    if (j && j.version) {
      $("#verBadge").textContent = "v" + j.version + (j.platform === "go" ? " · Go" : "");
      $("#aboutVer").textContent = "v" + j.version;
      $("#aboutCurrent").textContent = "v" + j.version;
      $("#aboutPlatform").textContent = j.platform === "go" ? "Go 静态二进制" : (j.platform || "—");
      $("#aboutUptime").textContent = formatUptime(j.uptime || 0);
    }
    // uptime 只在「关于」面板真正打开、且页面前台时刷新，5 秒一次。
    // 旧实现是无条件每秒打一次 /api/health：页面挂着不动，后端就要一直读
    // config.json、在机械盘上反复唤醒数据盘，对 NAS 休眠影响很大。
    setInterval(async () => {
      if (document.hidden) return;
      const panel = document.querySelector('.drawer-panel[data-dpanel="about"]');
      if (!panel || !panel.offsetParent) return;
      try {
        const r = await fetch(apiUrl("/api/health"), { cache: "no-store" });
        const j = await r.json();
        if (j && typeof j.uptime === "number") {
          $("#aboutUptime").textContent = formatUptime(j.uptime);
        }
      } catch (_) {}
    }, 5000);
  } catch (e) { /* 版本号取不到不影响使用 */ }
  // 更新提示：顶部 verBadge 旁胶囊 + 关于面板完整展示。
  try {
    const r = await fetch(apiUrl("/api/update"), { method: "POST" });
    const j = await r.json();
    if (j) updateAboutPanel(j);
  } catch (e) { /* GitHub 访问不到时静默，不打扰用户 */ }
}

// formatUptime 秒 → 人类可读 "3 天 4 小时 / 12 分钟 / 45 秒"
function formatUptime(sec) {
  if (sec < 60) return sec + " 秒";
  if (sec < 3600) return Math.floor(sec/60) + " 分钟 " + (sec%60) + " 秒";
  if (sec < 86400) {
    const h = Math.floor(sec/3600), m = Math.floor((sec%3600)/60);
    return h + " 小时 " + m + " 分钟";
  }
  const d = Math.floor(sec/86400), h = Math.floor((sec%86400)/3600);
  return d + " 天 " + h + " 小时";
}

// updateAboutPanel 把更新检查结果渲染到关于面板 + 顶部胶囊
// 永远显示当前版本号，避免空字符串或占位符
function updateAboutPanel(j) {
  const status = $("#aboutUpdateStatus");
  const card = $("#aboutUpdateCard");
  const tag = $("#aboutUpdateTag");
  const urlA = $("#aboutUpdateUrl");
  const note = $("#aboutUpdateNote");
  const cur = j && j.current ? j.current : ($("#aboutCurrent").textContent || "").replace(/^v/, "");

  // 先兜底写当前版本，防止 j 为空时 tag 里还是占位符
  if (cur && tag && !tag.dataset.updated) {
    tag.textContent = "v" + cur;
    tag.dataset.updated = "current";
  }

  if (!j || !j.latest) {
    // GitHub 不可达或缓存过期：隐藏卡片，状态说清楚
    if (status) {
      const hint = j ? "暂时无法访问 GitHub，稍后再试" : "版本号信息未就绪";
      status.textContent = hint;
      status.classList.add("muted");
    }
    if (card) card.classList.add("hidden");
    return;
  }
  if (j.has_update) {
    // 有新版本：显示新版本号 + Release Notes + 顶部胶囊
    if (status) {
      status.textContent = `发现新版本 v${j.latest}（当前 v${j.current}）`;
      status.classList.remove("muted");
      status.style.color = "var(--brand)";
    }
    if (card) {
      card.classList.remove("hidden");
      if (tag) { tag.textContent = "v" + j.latest; tag.dataset.updated = "latest"; }
      if (urlA) urlA.href = j.url || "https://github.com/fanyan1026/MusicLibDoc/releases/latest";
      if (note) note.textContent = j.note || "";
    }
    const ver = $("#verBadge");
    if (ver && !document.querySelector(".update-hint")) {
      const hint = document.createElement("a");
      hint.href = j.url || "https://github.com/fanyan1026/MusicLibDoc/releases/latest";
      hint.target = "_blank"; hint.rel = "noopener";
      hint.className = "update-hint";
      hint.textContent = `有更新 v${j.latest}`;
      hint.title = j.note || "点击查看 Release Notes";
      ver.parentElement.appendChild(hint);
    }
  } else {
    // 已是最新：卡片隐藏，tag 回归当前版本
    if (status) {
      status.textContent = `已是最新版本（v${j.current}）`;
      status.classList.add("muted");
      status.style.color = "";
    }
    if (card) card.classList.add("hidden");
    if (tag && tag.dataset.updated === "latest") {
      tag.textContent = "v" + cur;
      tag.dataset.updated = "current";
    }
  }
}

// 手动检查更新（强制刷新缓存）
async function checkUpdateNow() {
  const btn = $("#btnCheckUpdate");
  const status = $("#aboutUpdateStatus");
  const card = $("#aboutUpdateCard");
  if (btn) { btn.disabled = true; btn.textContent = "检查中…"; }
  if (status) { status.textContent = "正在从 GitHub 拉取…"; status.style.color = ""; status.classList.remove("muted"); }
  try {
    const r = await fetch(apiUrl("/api/update?force=1"), { method: "POST" });
    const j = await r.json();
    updateAboutPanel(j);
  } catch (e) {
    if (status) { status.textContent = "检查失败：网络问题或 GitHub 不可达"; status.classList.add("muted"); }
    if (card) card.classList.add("hidden");
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = "立即检查更新"; }
  }
}

(async function boot() {
  markEmbedded();
  // 双保险：旧缓存页面/网关直接打开时，先看后端是否还没完成首次设置。
  // 未设置管理员凭据就回登录页，避免主界面先渲染再弹设置抽屉。
  try {
    const health = await api("/api/health");
    S.viewer = !!(health && health.viewer);
    if (S.viewer) document.body.classList.add("viewer");
    if (health && health.config_corrupt) {
      const bar = $("#configCorruptBar");
      if (bar) {
        bar.classList.remove("hidden");
        $("#configCorruptText").textContent =
          "配置文件损坏，已停止首次设置与配置写入。" +
          (health.config_backup ? " 可用恢复源：" + health.config_backup : " 未找到可用备份。");
        if (!health.config_restore_allowed) $("#btnRestoreConfig").hidden = true;
      }
    }
    if (health && (health.first_setup || health.must_change_password)) {
      location.replace((API_BASE || "") + "/login.html");
      return;
    }
  } catch (e) { /* 探不到就继续正常启动 */ }
  initTheme();
  bindEvents();
  const restoreCfgBtn = $("#btnRestoreConfig");
  if (restoreCfgBtn) {
    restoreCfgBtn.addEventListener("click", async () => {
      if (!confirm("从最近的配置备份恢复会覆盖当前 config.json，继续？")) return;
      restoreCfgBtn.disabled = true;
      restoreCfgBtn.textContent = "恢复中…";
      try {
        const r = await fetch(apiUrl("/api/config/restore-corrupt"), { method: "POST" });
        const j = await r.json().catch(() => ({}));
        if (!r.ok) throw new Error(j.error || ("HTTP " + r.status));
        toast("配置已恢复，正在重新载入", "ok");
        setTimeout(() => location.reload(), 700);
      } catch (e) {
        toast("恢复失败：" + e.message, "err");
        restoreCfgBtn.disabled = false;
        restoreCfgBtn.textContent = "从备份恢复配置";
      }
    });
  }
  // 手机：默认收起歌手栏，操作按钮先显示常用几项；桌面全部展开
  if (isNarrow()) { setSidebar(false); setMoreTools(false); } else { setMoreTools(true); }
  try { window.matchMedia("(max-width: 720px)").addEventListener("change", e => {
    if (e.matches) { setSidebar(false); setMoreTools(false); }
  }); } catch (e) { /* 老浏览器忽略 */ }
  // 浏览器 tab 切走再回来时，兜底刷新任务进度：防止切走期间后端已完成、
  // 轮询仍在跑但 DOM 被浏览器隐藏期间的中间态被丢掉，或用户在切走
  // 期间手点了「收起」又忘了进度条还在后台跑。
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") {
      if (S.jobId) loadStatus().catch(() => {});
      checkLibraryAutoRefresh().catch(() => {}); // 补一次曲库变化检测
    }
  });
  loadVersion();
  try {
    await loadConfig();
    await loadStatus();
    await loadLibrary();
    _libStatsSig = JSON.stringify(S.stats || {}); // 建立基线，避免首次轮询误报
    startLibraryAutoRefresh();
    // 首次使用引导：没有音乐目录时自动打开设置抽屉的「乐库目录」tab。
    // 首次安装直接在登录页设置管理员账号和密码，登录后在这里引导填音乐目录。
    if (!(S.config.music_dirs || []).length) {
      toast("首次使用：请先填写音乐库目录", "ok");
      setTimeout(() => openDrawer("library"), 600);
    }
  } catch (e) {
    toast("初始化失败：" + e.message, "err");
  }
})();
