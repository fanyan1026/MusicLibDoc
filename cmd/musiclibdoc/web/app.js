(function (MLD) {
/* 
 * @sideeffect 本段是状态层根：加载时就建好 MLD.state / pages / shared 容器
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* 乐库医生 MusicLibDoc —— 状态层
 *
 * 全局状态 S 的字段登记、专辑/目录两种浏览模式的快照与还原、统一写入口。
 * 状态对象本身只在本 IIFE 内声明，通过 `MLD.state` 暴露；各业务模块在顶部用
 * `const S = MLD.state;` 取到同一个对象引用，因此读写语义与拆分前一致。
 *
 * 为什么要有字段登记（STATE_SCHEMA）：
 *   1. 「切模式快照哪些字段、默认值是什么」只保留一份真相，避免
 *      MODE_STATE_KEYS 与 defaultsForMode 两处手写清单各自漂移（之前就出过漏字段）；
 *   2. 新增字段忘了登记时，?statecheck=1 能直接抓出来；
 *   3. dumpState() 给出可读快照，排查「切 tab 串台」不用再靠猜。
 */

const S = {
  // ---- 服务端数据 ----
  config: { music_dirs: [], providers: {}, min_match_score: 65 },
  lib: { artists: [], albums: [], orphan_count: 0 },
  tracks: {},
  tracksReady: false,      // 曲目全量是否已按需加载（首屏只拉专辑骨架）
  tracksError: "",         // 上一次拉 /api/tracks 的错误，供占位/重试按钮用
  libVersion: 0,           // 每次重建骨架 +1，供曲目筛选的 albumOf 缓存失效判断
  tracksVersion: 0,        // 每次重拉 /api/tracks +1，供目录树缓存失效判断
  stats: {},
  viewer: false,           // 飞牛网关普通用户：只读访客，隐藏写操作
  // ---- 任务跟随 ----
  jobId: null,
  jobKind: "",
  job: null,
  jobDetailOpen: false,
  pollTimer: null,
  jobWatchers: [],   // 支持多个任务同时被跟随，避免后来提交的任务把前一个弹窗的回调顶掉
  scanBusyRemote: false, // 后端全局扫描槽位占用（别的浏览器/设备启动的扫描、下载）
  // ---- 播放 ----
  player: null,
  // ---- 待整理工作台 ----
  toolPage: null,          // null | organize | cue | intake：左侧待整理下的独立页面
  toolFolders: { organize: "", cue: "" }, // 两个工具各自记住选中的子目录，互不干扰
  orgPreviewData: null,    // 最近一次预览整理结果：左侧目录树与文件夹过滤都基于它
  orgPreviewStale: false,  // 目录内容在预览后发生变化（自动入库/整理/扫描），下次进入需重算
  cueData: null,           // 最近一次 CUE 扫描结果
  intakeScope: "pending",  // 最近入库工作台：pending 待确认 | confirmed 已确认
  intakeConfirmedCount: 0, // 已确认记录数（侧栏/页签用）
  intakeOffset: 0,        // 当前分页已加载到第几条
  intakeHasMore: false,   // 是否还有更早的记录可加载
  intakeTotal: 0,         // 当前视图的总条数（分页提示用）
  // ---- 界面偏好 ----
  sideTab: "album",          // album | dir，两种互不干扰的浏览模式
  // 每种模式各自保存一套完整状态：切换时 saveMode 快照、restoreMode 还原，互不干扰。
  // 之前所有模式共用 S 顶层字段、切 tab 硬重置一堆字段，导致串台（切回专辑还是曲目视图）。
  modes: {
    album: null,             // 首次进入时用 defaultsForMode 初始化
    dir: null,
  },
  // ---- 浏览模式（每模式一份）----
  view: "albums",          // albums | detail | tracks | dirtracks
  dirFilter: "",             // 目录视图选中的目录路径，主视图只列这个目录（含子目录）的曲目
  currentAlbum: null,
  filter: "all",           // all / none / review / matched / missing / bad / warn
  artistFilter: "",        // 左树点「专辑艺术家」后，主视图只列该艺术家的专辑
  lastScopeArtist: "",     // 最近一次选中的艺术家；仅内部记忆，不再用于残留「范围」行
  statKind: null,
  statPage: 1,
  gridPage: 1,             // 专辑卡片分页：一页 24 张，避免几千张专辑拖垮页面
  search: "",
  treeSearch: "",
  dirSearch: "",          // 目录模式右侧搜索框：只过滤右侧曲目列表，与专辑模式 S.search 互不影响
  selTracks: new Set(),
  selAlbums: new Set(),
  selArtists: new Set(),
  openArtists: new Set(),
  dirCollapsed: new Set(),   // 目录视图里「用户手动折叠」的节点；默认全展开，扫描出新节点也展开
  // ---- 内部 ----
  rev: 0,                    // setState 的写入计数，仅用于调试追踪
};

/* ---------------- 前端模块命名空间 ----------------
 * 分段按 tools/split_web.py 的 CUTS 顺序拼成一个 app.js，但每块通过
 * window.MLD 暴露明确入口，内部函数留在各自的 IIFE 里，不再往全局堆符号。
 */
MLD.state = S;
MLD.pages = MLD.pages || {};
MLD.shared = MLD.shared || { refreshPromise: null, libStatsSig: null, modalRequestSeq: 0, catDirRows: [], cacheBusyTimer: null, drawerOpen: false };

/* 初始化钩子：只登记，真正执行交给 99-boot 的 run()。 */
const hooks = [];
function register(fn) {
  if (typeof fn === "function") hooks.push(fn);
}
async function run() {
  for (const fn of hooks) await fn();
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.init = MLD.init || {};
Object.assign(MLD.init, { hooks, register, run });
})(window.MLD = window.MLD || {});
(function (MLD) {
/*
 * @sideeffect 只在 ?statecheck=1 时把自检登记成钩子，登记动作本身发生在加载期
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* 状态字段登记、浏览模式快照与调试自检。状态对象在 00-state 里先建好。 */
const S = MLD.state;

/* ---------------- 字段登记 ---------------- */
// scope: server 服务端数据 / task 任务跟随 / player 播放 / ui 界面偏好 /
//        mode 每模式一份（参与快照） / internal 内部字段
// def 一律写成工厂函数：对象与 Set 必须每次新建，共享引用会导致两个模式互相污染。
// set: true 表示该字段是 Set 类型，快照时需要拷贝一份。
const STATE_SCHEMA = {
  // server
  config:          { scope: "server", def: () => ({ music_dirs: [], providers: {}, min_match_score: 65 }) },
  lib:             { scope: "server", def: () => ({ artists: [], albums: [], orphan_count: 0 }) },
  tracks:          { scope: "server", def: () => ({}) },
  tracksReady:     { scope: "server", def: () => false },
  tracksError:     { scope: "server", def: () => "" },
  libVersion:      { scope: "server", def: () => 0 },
  tracksVersion:   { scope: "server", def: () => 0 },
  stats:           { scope: "server", def: () => ({}) },
  viewer:          { scope: "server", def: () => false },
  // task
  jobId:           { scope: "task", def: () => null },
  jobKind:         { scope: "task", def: () => "" },
  job:             { scope: "task", def: () => null },
  jobDetailOpen:   { scope: "task", def: () => false },
  pollTimer:       { scope: "task", def: () => null },
  jobWatchers:     { scope: "task", def: () => [] },
  // player
  player:          { scope: "player", def: () => null },
  // ui
  toolPage:        { scope: "ui", def: () => null },
  toolFolders:     { scope: "ui", def: () => ({ organize: "", cue: "" }) },
  orgPreviewData:  { scope: "ui", def: () => null },
  orgPreviewStale: { scope: "ui", def: () => false },
  cueData:         { scope: "ui", def: () => null },
  intakeScope:     { scope: "ui", def: () => "pending" },
  intakeConfirmedCount: { scope: "ui", def: () => 0 },
  intakeOffset:    { scope: "ui", def: () => 0 },
  intakeHasMore:   { scope: "ui", def: () => false },
  intakeTotal:     { scope: "ui", def: () => 0 },
  sideTab:         { scope: "ui", def: () => "album" },
  modes:           { scope: "ui", def: () => ({ album: null, dir: null }) },
  // mode
  view:            { scope: "mode", def: (tab) => (tab === "dir" ? "dirtracks" : "albums") },
  dirFilter:       { scope: "mode", def: () => "" },
  currentAlbum:    { scope: "mode", def: () => null },
  filter:          { scope: "mode", def: () => "all" },
  artistFilter:    { scope: "mode", def: () => "" },
  lastScopeArtist: { scope: "mode", def: () => "" },
  statKind:        { scope: "mode", def: () => null },
  statPage:        { scope: "mode", def: () => 1 },
  gridPage:        { scope: "mode", def: () => 1 },
  search:          { scope: "mode", def: () => "" },
  treeSearch:      { scope: "mode", def: () => "" },
  dirSearch:       { scope: "mode", def: () => "" },
  selTracks:       { scope: "mode", def: () => new Set(), set: true },
  selAlbums:       { scope: "mode", def: () => new Set(), set: true },
  selArtists:      { scope: "mode", def: () => new Set(), set: true },
  openArtists:     { scope: "mode", def: () => new Set(), set: true },
  dirCollapsed:    { scope: "mode", def: () => new Set(), set: true },
  // internal
  rev:             { scope: "internal", def: () => 0 },
};

/* ---------------- 浏览模式：专辑模式 / 目录模式各自独立 ----------------
 * 需要隔离的状态：主视图(mode/view)、选中项、展开项、筛选、分页、搜索词。
 * saveMode 把当前这些字段打包进 S.modes[tab]；restoreMode 从目标模式还原。
 * 这样在目录模式选了目录/勾了歌，切到专辑模式做别的事，再切回来原样恢复。
 */
const MODE_ALL_KEYS = Object.keys(STATE_SCHEMA).filter(k => STATE_SCHEMA[k].scope === "mode");
const MODE_STATE_KEYS = MODE_ALL_KEYS.filter(k => !STATE_SCHEMA[k].set);
const MODE_SET_KEYS = MODE_ALL_KEYS.filter(k => STATE_SCHEMA[k].set);

function defaultsForMode(tab) {
  const out = {};
  MODE_ALL_KEYS.forEach(k => { out[k] = STATE_SCHEMA[k].def(tab); });
  return out;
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

/* ---------------- 统一写入口 ---------------- */
// 一次写多个字段，递增 S.rev 便于定位改动来源。
// Set 字段直接传新 Set（例如 { selAlbums: new Set() }），这里不再克隆 ——
// 保留「拿到 S.selAlbums 后原地 add()」的既有写法，不制造两套语义。
// 返回是否真的发生了值变化（引用比较），调用方据此决定要不要重绘。
function setState(patch) {
  let changed = false;
  for (const k in patch) {
    if (!Object.prototype.hasOwnProperty.call(patch, k)) continue;
    if (S[k] !== patch[k]) changed = true;
    S[k] = patch[k];
  }
  S.rev = (S.rev || 0) + 1;
  return changed;
}

/* ---------------- 调试与自检 ---------------- */
// 控制台里 MLD.stateApi.dumpState() 看可读快照（Set 展开为数组），排查串台用。
function dumpState() {
  const replacer = (k, v) => (v instanceof Set ? Array.from(v) : v);
  try { console.log(JSON.stringify(S, replacer, 2)); } catch (e) { console.log(S); }
  return S;
}

// ?statecheck=1 打开：核对 S 上的字段与登记表是否一致。
// 只做检查，不改变任何运行时行为。
function stateCheck() {
  const registered = Object.keys(STATE_SCHEMA);
  const actual = Object.keys(S);
  const missing = registered.filter(k => !(k in S));
  const unregistered = actual.filter(k => !registered.includes(k));
  const byScope = {};
  registered.forEach(k => {
    const s = STATE_SCHEMA[k].scope;
    byScope[s] = (byScope[s] || 0) + 1;
  });
  try {
    console.groupCollapsed("[state] schema self-check");
    console.log("scope distribution", byScope);
    if (missing.length) console.warn("registered but missing on S:", missing);
    if (unregistered.length) console.warn("present on S but not registered (add new fields to STATE_SCHEMA):", unregistered);
    if (!missing.length && !unregistered.length) console.log("schema is complete");
    console.groupEnd();
  } catch (e) { /* 控制台不可用时忽略 */ }
  return { missing, unregistered, byScope };
}

// 诊断只在 ?statecheck=1 时跑，登记成初始化钩子，避免段加载时就去读 document/location。
MLD.init.register(() => {
  try {
    if (location.search.indexOf("statecheck=1") >= 0) stateCheck();
  } catch (e) { /* 非浏览器环境忽略 */ }
});
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.stateApi = MLD.stateApi || {};
Object.assign(MLD.stateApi, { MODE_SET_KEYS, MODE_STATE_KEYS, STATE_SCHEMA, defaultsForMode, dumpState, restoreMode, saveMode, setState, stateCheck });
})(window.MLD = window.MLD || {});
(function (MLD) {
/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* 乐库医生 MusicLibDoc 前端 */
const $ = (s, r) => (r || document).querySelector(s);
const $$ = (s, r) => Array.from((r || document).querySelectorAll(s));

const GRID_PAGE_SIZE = 24;
const STAT_PAGE_SIZE = 30;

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
    // 显式覆盖优先：反代把应用挂在没有扩展名的路径下（如 /app/MusicLibDoc/index）时，
    // 自动推断分不清「目录前缀」和「文件名」。部署方可以写
    // <meta name="ld-api-base" content="/app/MusicLibDoc"> 或 window.LD_API_BASE 指定。
    const forced = (typeof window !== "undefined" && window.LD_API_BASE) ||
      (typeof document !== "undefined" && document.querySelector &&
        (document.querySelector('meta[name="ld-api-base"]') || {}).content);
    if (forced) return String(forced).replace(/\/+$/, "");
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
    throw new Error(MLD.i18n.tr("连不上服务：{url}\n当前页面：{page}\n常见原因：①端口没放行/没映射；②协议不对（页面是 https 而服务是 http，或反过来）；③经过反向代理时没转发子路径；④域名没解析到这台 NAS / 主机。\n原始错误：{error}", {
      url: url, page: location.href, error: e.message,
    }), { cause: e });
  }
  let data;
  try { data = await res.json(); } catch (e) { data = { error: MLD.i18n.tr("响应解析失败（HTTP {status}）", { status: res.status }) }; }
  if (res.status === 401) {
    // 会话过期 / 改了密码：直接回登录页（前缀与 API_BASE 一致，反代下也能命中）
    location.replace((API_BASE || "") + "/login.html");
    const err401 = new Error(MLD.i18n.trApi(data) || MLD.i18n.tr("未登录"));
    err401.code = data.code || "";
    err401.params = data.params || {};
    throw err401;
  }
  if (!res.ok || data.error) {
    const err = new Error(MLD.i18n.trApi(data) || ("HTTP " + res.status));
    // 调用方需要区分“文件已经移动但账本状态变了”(409) 和其它失败：
    // 前者不能显示成“移动失败”，否则用户会以为没搬而重复操作。
    err.status = res.status;
    // 稳定错误码：调用方按 code 判断业务分支，不再匹配中文文案。
    err.code = data.code || "";
    err.params = data.params || {};
    throw err;
  }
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
  NOTICE.msg = String(msg == null ? "" : msg);
  NOTICE.kind = kind || "ok";
  NOTICE.time = time || new Date().toLocaleString();
  const title = MLD.i18n.tr(kind === "err" ? MLD.i18n.tr("错误详情") : kind === "warn" ? MLD.i18n.tr("警告详情") : MLD.i18n.tr("提示详情"));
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
  const label = MLD.i18n.tr(kind === "err" ? MLD.i18n.tr("错误") : kind === "warn" ? MLD.i18n.tr("警告") : MLD.i18n.tr("提示"));
  const when = new Date().toLocaleTimeString();
  const long = String(msg || "").length > 52;
  item.innerHTML = `<div class="toast-head"><span>${label}</span><span class="t">${when}</span></div>` +
    `<div class="toast-body">${esc(msg)}</div>` +
    (long ? `<div class="toast-more">${MLD.i18n.tr("内容较长，点击查看全文 ›")}</div>` : "");
  const dismiss = () => item.remove();
  item.addEventListener("click", () => { openNotice(msg, kind, when); dismiss(); });
  box.appendChild(item);
  while (box.children.length > 4) box.firstElementChild.remove();
  let timer = setTimeout(dismiss, kind === "err" ? 9000 : kind === "warn" ? 7000 : 3600);
  item.addEventListener("mouseenter", () => clearTimeout(timer));
  item.addEventListener("mouseleave", () => { timer = setTimeout(dismiss, 2000); });
}

/* 字节数转人类可读：设置页缓存统计、审计记录都用它，与具体业务无关，放核心层。 */
function fmtBytes(n) {
  n = Number(n) || 0;
  if (n >= 1024 * 1024 * 1024) return (n / (1024 * 1024 * 1024)).toFixed(2) + " GB";
  if (n >= 1024 * 1024) return (n / (1024 * 1024)).toFixed(1) + " MB";
  if (n >= 1024) return (n / 1024).toFixed(1) + " KB";
  return n + " B";
}

/* 任务进度百分比：纯计算，任务列表/详情/气泡三处共用。
 * 完成的任务一律满格——单曲写入这类没有明确 total 的任务，
 * 只按 progress/total 算会永远停在 0%，看起来像没结束。
 * 从 08-jobs 下沉到这里：任务族三段的渲染都要它，留在业务段会连成环。
 */
function jobPct(j) {
  if (j.status === "done") return 100;
  return j.total ? Math.min(100, Math.round(j.progress / j.total * 100)) : 0;
}

/* 命令表：跨段「谁需要谁」反转的落点。
 * 渲染/刷新这类入口被动作段广泛调用，直接引用会把两个模块绑成环；
 * 改成 provider 在加载时 `onCmd("ns.name", fn)` 登记、consumer 用
 * `runCmd("ns.name", ...args)` 触发，依赖方向就只剩 provider 一侧的单向登记。
 * 未登记的键返回 undefined（含 Promise 语义：已登记时原样返回 handler 的返回值）。
 */
const commands = Object.create(null);
function onCmd(name, fn) {
  if (typeof name === "string" && typeof fn === "function") commands[name] = fn;
}
function runCmd(name, ...args) {
  const fn = commands[name];
  return typeof fn === "function" ? fn(...args) : undefined;
}

/* 模块入口：DOM 查询、网络请求、提示条。
 * 各业务模块用 `const { $, $$ } = MLD.dom;` 与
 * `const { esc, api, toast } = MLD.core;` 取本地别名，不再依赖全局函数。
 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.cmd = MLD.cmd || {};
MLD.core = MLD.core || {};
MLD.dom = MLD.dom || {};
MLD.ui = MLD.ui || {};
Object.assign(MLD.cmd, { on: onCmd, run: runCmd });
Object.assign(MLD.core, { API_BASE, GRID_PAGE_SIZE, NOTICE, STAT_PAGE_SIZE, api, apiUrl, closeNotice, esc, fmtBytes, jobPct, mediaUrl, openNotice, toast });
Object.assign(MLD.dom, { $, $$ });
Object.assign(MLD.ui, { closeNotice, openNotice, toast });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $, $$ } = MLD.dom;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* ---------------- 液态玻璃外观：自动 / 跟随系统 / 浅色 / 深色 ---------------- */
const THEME_KEY = "ld_theme";
const THEME_CHOICES = { auto: MLD.i18n.tr("自动"), system: MLD.i18n.tr("跟随系统"), light: MLD.i18n.tr("浅色"), dark: MLD.i18n.tr("深色") };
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
  const themeName = MLD.i18n.tr(THEME_CHOICES[pref]);
  const label = $("#themeLabel");
  if (label) label.textContent = MLD.i18n.tr("外观 · {theme}", { theme: themeName }) + (pref === "auto" || pref === "system" ? (resolved === "dark" ? MLD.i18n.tr("·夜") : MLD.i18n.tr("·日")) : "");
  const now = $("#themeNow");
  if (now) now.textContent = resolved === "dark" ? MLD.i18n.tr("深色玻璃") : MLD.i18n.tr("浅色玻璃");
  $$("#themeGrid .theme-card").forEach(b => {
    const on = b.getAttribute("data-theme-choice") === pref;
    b.classList.toggle("active", on);
    b.setAttribute("aria-pressed", on ? "true" : "false");
  });
  const btn = $("#btnTheme");
  if (btn) btn.title = MLD.i18n.tr("当前外观：{theme}（{mode}）", {
    theme: themeName,
    mode: resolved === "dark" ? MLD.i18n.tr("深色") : MLD.i18n.tr("浅色"),
  });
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

/* 外观：自动/跟随系统/浅色/深色，按分钟检查跨时段切换。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.core = MLD.core || {};
Object.assign(MLD.core, { THEME_CHOICES, THEME_KEY, applyTheme, currentThemePref, initTheme, markEmbedded, resolveTheme, scheduleThemeTimer, setThemePref, systemIsDark, timeIsDark });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $ } = MLD.dom;
const { tr } = MLD.i18n;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
const S = MLD.state;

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
    MLD.cmd.run("main.render");
    return;
  }
  if (S.statKind !== kind) S.selTracks.clear();
  S.statKind = kind;
  S.filter = kind;
  S.view = "tracks";       // 统一入口：所有状态类目都在主页里显示曲目列表
  S.currentAlbum = null;
  S.statPage = 1;          // 警告/提醒合并后可能很多，分页渲染，避免一次卡死
  MLD.cmd.run("main.render");
  window.scrollTo({ top: 0, behavior: "smooth" });
}

/* 顶栏统计、类目口径与统计页入口。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.library = MLD.library || {};
Object.assign(MLD.library, { hasInfoIssue, openStatTracks, renderStats, statRows });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { api } = MLD.core;
const { renderStats } = MLD.library;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

/* ---------------- 数据加载 ---------------- */
async function loadConfig() {
  S.config = await api("/api/config");
}

async function loadStatus() {
  const d = await api("/api/status");
  S.stats = d.stats || {};
  // 状态接口不再返回 config；需要配置时显式读 /api/config（loadConfig）。
  renderStats();
  MLD.cmd.run("jobs.renderJobList", d.running, d.queued);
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
    ordered.forEach(j => MLD.cmd.run("jobs.watch", j, true));
  }
}

async function loadLibrary() {
  // 首屏只要专辑清单（skeleton=1）：曲目明细等统计页/目录树真正需要时再按需拉一次。
  // 以前这里先 await loadTracks() 再拉骨架，万级曲库首屏等于传两份全量 JSON，
  // skeleton 省下的那部分又在 /api/tracks 上传了一遍。
  const d = await api("/api/library?skeleton=1");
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
  MLD.cmd.run("tree.renderTree");
  MLD.cmd.run("main.render");
}

/* 曲目明细按需补拉。
   首屏的专辑骨架不带 tracks，打开专辑/批量操作时按 id 补这一张；
   已经拉过的直接返回，避免来回请求。 */
async function ensureAlbumTracks(id) {
  const al = (S.lib.albums || []).find(a => a.id === id);
  if (!al) return null;
  if (Array.isArray(al.tracks)) return al;
  try {
    const r = await api("/api/library/album?id=" + encodeURIComponent(id));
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

/* 曲目全量与等待队列在 02b3（加载晚于本段），调用方走 MLD.library.*。 */

/* ---------------- 顶栏 ---------------- */

/* 库数据加载：配置、状态、专辑骨架与单张曲目补拉。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.library = MLD.library || {};
Object.assign(MLD.library, { ensureAlbumTracks, loadConfig, loadLibrary, loadStatus });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { api, esc } = MLD.core;

/* ---------------- 曲目全量（/api/tracks）按需加载 ----------------
   /api/tracks 在万级曲库下是 MB 级响应（每首带 issues/extra/路径）。首屏只拉专辑骨架，
   真正要用的时候再拉：统计/警告列表、目录树、按歌名搜索；专辑详情走 ensureAlbumTracks
   的单张补拉，不需要它。并发调用共用同一次请求，拉完统一通知等着的视图重绘。

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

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
  _tracksPromise = api("/api/tracks").then(d => {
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
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.library = MLD.library || {};
Object.assign(MLD.library, { ensureTracks, loadTracks, notifyTracksReady, onTracksReady, tracksPending });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { esc } = MLD.core;
const { tr } = MLD.i18n;

/* 「快速修改标签」弹窗的表单模板：说明、曲目预览、三个文本字段、封面选择与底部按钮。
 * 纯模板，不绑事件；打开与提交流程在 03a-dir-tags（加载早于本段）。
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
function dirTagsFormHtml(ctx) {
  const { folderName, guessArtist, tracks, writable, readonly, preview } = ctx;
  return `
    <div class="hint" style="font-size:13px;line-height:1.7;margin-bottom:10px">
      ${tr("已勾选 {n} 首（只改这些，不改整个文件夹），其中 {writable} 首格式支持写标签{readonlyPart}。统一写入专辑名、专辑艺人、演唱者标签，并可选统一修改专辑封面；不改每首歌的标题与音轨号。", {
        n: `<b>${tracks.length}</b>`,
        writable: `<b>${writable.length}</b>`,
        readonlyPart: readonly ? tr("，{n} 首会被跳过", { n: `<b>${readonly}</b>` }) : "",
      })}
    </div>
    <details class="hint" style="font-size:12px;margin-bottom:10px"><summary>${tr("查看将修改的曲目（{n} 首）", { n: tracks.length })}</summary><div style="max-height:160px;overflow:auto;margin-top:6px">${preview}</div></details>
    <label class="vfield" style="display:block;margin-bottom:10px"><span class="vlabel">${tr("专辑名（album）")}</span>
      <input id="dteAlbum" type="text" maxlength="200" style="width:100%" value="${esc(folderName)}"></label>
    <label class="vfield" style="display:block;margin-bottom:10px"><span class="vlabel">${tr("专辑艺人（album artist）")}</span>
      <input id="dteArtist" type="text" maxlength="200" style="width:100%" value="${esc(guessArtist)}" placeholder="${tr("留空则不改动这一项")}"></label>
    <label class="vfield" style="display:block;margin-bottom:10px"><span class="vlabel">${tr("演唱者（artist，逐首写入）")}</span>
      <input id="dtePerformer" type="text" maxlength="200" style="width:100%" value="" placeholder="${tr("留空则不改动这一项；填写后统一写入所有勾选曲目")}">
      <span class="hint muted" style="font-size:11px">${tr("目录里的曲目若没有专辑艺人标签，下次扫描会按演唱者重新投票专辑归属；同时填写「专辑艺人」可锁定分组。")}</span></label>
    <div class="vfield" style="display:block;margin-bottom:10px"><span class="vlabel">${tr("专辑封面（可选）")}</span>
      <div style="display:flex;align-items:center;gap:12px;margin-top:4px">
        <div id="dteCoverBox" style="width:72px;height:72px;border-radius:6px;border:1px solid var(--border,#d0d0d0);display:flex;align-items:center;justify-content:center;overflow:hidden;background:rgba(127,127,127,.08);flex:none">
          <span id="dteCoverEmpty" class="hint muted" style="font-size:11px;text-align:center">${tr("未选择")}</span>
          <img id="dteCoverImg" style="display:none;width:100%;height:100%;object-fit:cover">
        </div>
        <div style="display:flex;flex-direction:column;gap:6px">
          <div style="display:flex;gap:8px">
            <button type="button" class="btn small ghost" id="dteCoverPick">${tr("选择图片…")}</button>
            <button type="button" class="btn small ghost" id="dteCoverClear" style="display:none">${tr("清除")}</button>
          </div>
          <span class="hint muted" style="font-size:11px">${tr("留空则不动封面；选定后写入所有勾选曲目（jpg / png / webp，≤12MB）")}</span>
          <input id="dteCoverFile" type="file" accept="image/jpeg,image/png,image/webp" style="display:none">
        </div>
      </div></div>
    <div class="hint" style="font-size:12px;margin-top:10px">${tr("文本留空且未选封面则不写入。写入采用 staging + 校验，失败不破坏原文件；完成后会记录人工锁定，避免自动刮削再覆盖。")}</div>
    <div class="cand-foot" style="margin-top:14px">
      <button class="btn small ghost" data-dte="no">${tr("取消")}</button>
      <button class="btn small primary" data-dte="yes"${writable.length ? "" : " disabled"}>${tr("确认写入 {n} 首", { n: writable.length })}</button>
    </div>`;
}

/* 「快速修改标签」表单模板（纯模板）。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.tree = MLD.tree || {};
Object.assign(MLD.tree, { dirTagsFormHtml });
})(window.MLD = window.MLD || {});
(function (MLD) {
/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* 路径归一与比较口径：目录树构建/渲染、目录内取曲目、改标签弹窗共用。 */
function coreNormPath(p) {
  return String(p || "").replace(/\\/g, "/").replace(/\/+/g, "/").replace(/\/+$/, "");
}

/* 目录比较用的键。
   节点 path 保留原始大小写（要显示文件夹名），但比较必须用同一口径：
   NAS / Linux 的文件系统区分大小写，默认按真实字符串精确比较；
   Windows 文件系统本身不区分大小写，才统一转小写，否则同一目录的
   大小写差异会让右侧曲目列表变成 0 首。 */
const DIR_CASE_INSENSITIVE = (() => {
  const p = String((typeof navigator !== "undefined" && navigator.platform) || "");
  const ua = String((typeof navigator !== "undefined" && navigator.userAgent) || "");
  return /Win/i.test(p) || /Windows/i.test(ua);
})();

function dirKey(p) {
  const s = coreNormPath(p);
  return DIR_CASE_INSENSITIVE ? s.toLowerCase() : s;
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.tree = MLD.tree || {};
Object.assign(MLD.tree, { DIR_CASE_INSENSITIVE, coreNormPath, dirKey });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { coreNormPath, dirKey } = MLD.tree;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

let _dirTreeCache = null;

/* 目录树的纯构建：从曲目 album_dir 拼出节点树，不做渲染。
   路径归一与大小写口径在 03b-dir-tree-norm 里，加载晚于本段，统一走 MLD.tree 运行时取。 */
function buildDirTree() {
  // 配置里 music_dirs 可能是数组、单个字符串或缺失，统一成数组，避免 .filter 报错导致整棵树不渲染。
  const rawRoots = (S.config && S.config.music_dirs) || [];
  const rootList = Array.isArray(rawRoots) ? rawRoots : [rawRoots];
  const roots = rootList.filter(Boolean).map(d => String(d).replace(/[\\/]+$/, ""));
  const cacheKey = (S.tracksVersion || 0) + "|" + roots.map(r => coreNormPath(r)).join(" ; ");
  if (_dirTreeCache && _dirTreeCache.key === cacheKey) return _dirTreeCache.root;
  const root = { name: tr("音乐库"), path: "", children: {}, direct: [], count: 0, isRoot: true };
  const norm = p => coreNormPath(p);
  // 节点按 dirKey 归并；path 保留原样（显示文件夹名要用真实大小写）。
  const nodes = new Map();
  const ensure = (path) => {
    const k = dirKey(path);
    if (nodes.has(k)) return nodes.get(k);
    const node = { name: path.split(/[\\/]/).filter(Boolean).pop() || path, path, children: {}, direct: [], count: 0, isRoot: false };
    nodes.set(k, node);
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
    const adKey = dirKey(ad);
    roots.forEach(r => {
      const nr = norm(r);
      const nrKey = dirKey(r);
      if ((adKey === nrKey || adKey.startsWith(nrKey + "/")) && nr.length > best.length) best = nr;
    });
    let parts, makePath;
    if (best) {
      base = best;
      // 用 key 的长度切原始字符串（两者长度一致），保留真实的目录大小写用于显示。
      const rel = ad.slice(dirKey(best).length).replace(/^[/\\]+/, "");
      parts = rel.split("/").filter(Boolean);
      makePath = (i) => base + "/" + parts.slice(0, i + 1).join("/");
    } else {
      // 未落在任何已配置音乐根下的曲目：沿真实 album_dir 的前缀建节点，不再凭空加 "/"。
      // Windows 盘符（D:/Music/X）或相对路径（Rock/X）加了前缀就和 album_dir 对不上，
      // 点进去会是 0 首，勾选也命中不了。
      parts = ad.split("/").filter(Boolean);
      makePath = (i) => parts.slice(0, i + 1).join("/");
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
    const parent = parentPath && nodes.has(dirKey(parentPath)) ? nodes.get(dirKey(parentPath)) : root;
    parent.children[n.path] = n;
  });
  // 自底向上统计子树曲目数
  const countRec = (n) => {
    n.count = n.direct.length;
    Object.values(n.children).forEach(ch => { n.count += countRec(ch); });
    return n.count;
  };
  countRec(root);
  _dirTreeCache = { key: cacheKey, root };
  return root;
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.tree = MLD.tree || {};
Object.assign(MLD.tree, { buildDirTree });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { hasInfoIssue } = MLD.library;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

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
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { MENU_TABS, categoryCounts });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { esc } = MLD.core;
const { tr } = MLD.i18n;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* 专辑问题标签、名称附注与匹配状态徽标 */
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

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.main。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { albumIssueTags, albumNameLine, albumStateTags });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $ } = MLD.dom;
const { tr } = MLD.i18n;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
const S = MLD.state;

/* 分页：专辑网格与曲目清单共用一套页码与翻页按钮。 */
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
        MLD.cmd.run("detail.renderGrid");
      } else {
        S.statPage = p;
        // 目录模式下分页必须重绘目录曲目列表；以前固定走「统计结果」那一路，
        // 会在 statKind 为空时回退成「全库警告列表」，把主视图换掉。
        if (S.sideTab === "dir") MLD.cmd.run("library.renderDirTracks");
        else MLD.cmd.run("library.renderTrackResults");
      }
      window.scrollTo({ top: 0, behavior: "smooth" });
    });
  }
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.detail = MLD.detail || {};
Object.assign(MLD.detail, { pageMeta, pageNumbers, pagerHtml, setPager });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { esc } = MLD.core;
const { tr } = MLD.i18n;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* 下载预览的行级渲染：歌词逐行对比、候选动作标签。 */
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
  return `<div class="compare-lines">${rows || `<div class="compare-line"><span class="cl-text">${esc(q.empty || tr("没有内容"))}</span></div>`}</div>`;
}

function pvTrackMeta(it) {
  const a = it.action || "";
  if (a === "download") return { label: tr("缺歌词"), cls: "ok" };
  if (a === "cover") {
    if (it.diff && it.diff.upgrade) return { label: tr("补时间轴"), cls: "warn" };
    return { label: tr("差异大"), cls: "bad" };
  }
  if (a === "skip") return { label: tr("差异小"), cls: "skip" };
  if (a === "locked") return { label: tr("锁定"), cls: "locked" };
  if (a === "no_candidate") return { label: tr("无候选"), cls: "none" };
  if (a === "no_slot") return { label: tr("无槽位"), cls: "none" };
  if (a === "instrumental") return { label: tr("纯音乐"), cls: "none" };
  return { label: a || tr("未知"), cls: "none" };
}

function pvTrackPickable(it) {
  return ["download", "cover", "skip"].includes(it.action);
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { compareLyricLinesHTML, pvTrackMeta, pvTrackPickable });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { esc } = MLD.core;
const { tr } = MLD.i18n;
const { compareLyricLinesHTML, pvTrackMeta, pvTrackPickable } = MLD.actions;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* 下载预览的两块 HTML：右侧逐行对比、左侧整张曲目勾选。
   两者只生成字符串，勾选联动与提交在 06b1 里。 */
const pct = v => `${Math.round((Number(v) || 0) * 100)}%`;

function pvCompareRows(items, opts) {
  const q = opts || {};
  // 只把真正要写盘的曲目列出来：缺歌词、差异大待确认；差异不大/锁定/无候选不占列表。
  const actionable = items.filter(it => it.action === "download" || it.action === "cover");
  return actionable.map((it, i) => {
    const local = it.local || {};
    const cand = it.candidate || null;
    const diff = it.diff || null;
    const checked = it.action === "download" || (q.forceAll && it.action === "cover");
    const cb = `<input type="checkbox" data-pv-id="${esc(it.id)}"${checked ? " checked" : ""} aria-label="${tr("下载 {name}", { name: esc(it.name || "") })}">`;
    const isCover = it.action === "cover";
    const upgradeAxis = isCover && diff && diff.upgrade;
    const badge = isCover ? (upgradeAxis ? tr("补时间轴") : tr("差异大")) : tr("缺歌词");
    const badgeCls = isCover ? (upgradeAxis ? "warn" : "bad") : "ok";
    const localMeta = it.status === "missing"
      ? tr("本地暂无 .lrc")
      : tr("本地 {n} 行{cover}{untimed}", {
          n: local.lines || 0,
          cover: local.coverage != null ? tr(" · 覆盖 {pct}", { pct: pct(local.coverage) }) : "",
          untimed: Number(local.coverage || 0) <= 0.01 ? tr(" · 无时间轴") : "",
        });
    const candMeta = cand
      ? tr("{source} · {score} 分 · {lines} 行 · 覆盖 {pct}", {
          source: esc(cand.source || tr("平台")), score: Number(cand.score || 0).toFixed(1),
          lines: cand.lines || 0, pct: pct(cand.coverage),
        })
      : tr("平台没有可用候选");
    let diffText = esc(it.reason || "");
    if (diff) {
      const sign = diff.line_delta > 0 ? "+" : "";
      diffText = tr("相似度 {sim} · 行数差 {delta} · 时间轴覆盖 {before} → {after}", {
        sim: pct(diff.sim), delta: sign + diff.line_delta,
        before: pct(diff.coverage_before), after: pct(diff.coverage_after),
      });
      if (diff.upgrade) diffText += tr(" · 正文基本一致，候选可补时间轴");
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
          <div class="compare-head"><span class="compare-label">${tr("本地歌词")}</span><span class="compare-meta">${localMeta}</span></div>
          ${compareLyricLinesHTML(local.text, { empty: tr("本地没有 .lrc，将直接下载平台歌词") })}
        </section>
        <div class="compare-vs">VS</div>
        <section class="compare-side remote${isCover ? " diff" : ""}">
          <div class="compare-head"><span class="compare-label">${tr("平台候选")}</span><span class="compare-meta">${candMeta}</span></div>
          ${compareLyricLinesHTML((cand && cand.text) || it.reason, { empty: tr("没有可用候选") })}
        </section>
      </div>
    </div>`;
  }).join("");
}

function pvTrackRows(items, opts) {
  const q = opts || {};
  return items.map((it, i) => {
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
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { pvCompareRows, pvTrackRows });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { api } = MLD.core;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* ---------------- 重命名预览 ---------------- */
/* ---------------- 候选弹窗 ---------------- */
/* 弹窗只认「关闭」按钮：背景/窗口里的任何点击都不关，避免候选看到一半、编辑的字还没保存就消失。
   Esc 保留为键盘快捷关闭（通知详情 → 弹窗 → 设置抽屉 依次关）。 */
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

/* 弹窗 request 与后台查询任务的绑定、关闭时取消。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { cancelModalJobs, trackModalJob });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $ } = MLD.dom;
const { esc, toast } = MLD.core;
const { tr } = MLD.i18n;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* 专辑版本手动查询条：表单渲染与回车/按钮绑定 */
function versionSearchHtml(v) {
  const q = v || {};
  const plat = ["all", "qq", "netease"].includes(q.platforms) ? q.platforms : "all";
  return `<div class="vsearch">
    <div class="hint">${tr("名字不对、或者平台上换了名字？直接改下面两个框，手动再查一次（留空 = 用本地标签里的名字）。")}</div>
    <div class="vsearch-row">
      <label class="vfield"><span class="vlabel">${tr("专辑名")}</span><input id="mVName" type="text" placeholder="${tr("专辑名，如 光辉岁月-二十周年精选")}" value="${esc(q.name || "")}"></label>
      <label class="vfield"><span class="vlabel">${tr("歌手")}</span><input id="mVArtist" type="text" placeholder="${tr("歌手，如 BEYOND")}" value="${esc(q.artist || "")}"></label>
      <label class="vfield"><span class="vlabel">${tr("查询平台")}</span><select id="mVPlat">
        <option value="all"${plat === "all" ? " selected" : ""}>${tr("两个平台都查")}</option>
        <option value="qq"${plat === "qq" ? " selected" : ""}>${tr("只查 QQ音乐")}</option>
        <option value="netease"${plat === "netease" ? " selected" : ""}>${tr("只查 网易云")}</option>
      </select></label>
      <button class="btn small primary" id="mVGo">${tr("手动查询")}</button>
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
    if (!name && !who) return toast(tr("先填一个专辑名或歌手名"), "err");
    MLD.cmd.run("actions.openVersions", albumId, { album_name: name, artist: who, platforms: plat, matchOnly: q2.matchOnly });
  });
  ["mVName", "mVArtist"].forEach(id => {
    const el = $("#" + id);
    if (el) el.addEventListener("keydown", ev => { if (ev.key === "Enter") goBtn.click(); });
  });
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.actions。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { bindVersionSearch, versionSearchHtml });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { api, esc, toast } = MLD.core;
const { loadLibrary } = MLD.library;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

/* 取消专辑平台匹配：确认、提交与局部刷新 */
// 取消专辑的平台匹配：只清匹配元数据，不动音频标签/歌词/扫描分组。
// 若这张卡是同平台合并出来的，把被合并的 album_id 一起清掉，否则其中一张
// 仍留着旧匹配，重新打开又会合回来。
async function unmatchAlbum(al) {
  if (!al) return;
  const ids = [al.id].concat((al.merged_ids || []).map(String).filter(Boolean));
  MLD.cmd.run("ui.confirmDo", tr("取消匹配"), tr("确定取消「{name}」的平台匹配吗？<br>只清除平台映射，恢复为未匹配状态；<b>不会</b>改动音频标签、歌词或已写入的封面，之后可重新选版本。", { name: esc(al.name || "") }), tr("取消匹配"), async () => {
    try {
      await api("/api/album/unmatch", { method: "POST", body: JSON.stringify({ ids }) });
    } catch (e) {
      return toast(tr("取消匹配失败：{error}", { error: e.message }), "err");
    }
    toast(tr("已取消匹配"));
    try {
      await loadLibrary();
      MLD.cmd.run("main.render");
    } catch (e) {
      toast(tr("已取消匹配，但刷新列表失败，请刷新页面查看"), "warn");
    }
  });
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.actions。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { unmatchAlbum });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { esc } = MLD.core;
const { tr, trApi } = MLD.i18n;

/* 平台专辑候选列表渲染：版本卡片、本地多出/平台多出提示、歌手其它专辑。
 * 纯模板拼装，不发请求；查询与选版流程在 06e3-version-picker（加载晚于本段）。
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
function versionListHtml(d, q2, al) {
  const src = d || {};
  // 后端在专辑已不在曲库时会返回 versions=null；直接读 .length 会抛
  // “Cannot read properties of null (reading 'length')”，这里统一兜成空数组。
  const versions = Array.isArray(src.versions) ? src.versions : [];
  const artistAlbums = Array.isArray(src.artist_albums) ? src.artist_albums : [];
  const localCount = Number(src.local_count || 0);
  const cur = src.current && src.current.name || "";

  let html = "";
  if (src.error) html += `<div class="empty">${esc(trApi(src))}</div>`;
  if (!versions.length) {
    html += `<div class="empty">${tr("没找到名字对得上的专辑，上面可以手动改名字再查一次；也可以不走专辑匹配，直接按这张专辑的曲目逐首查询并下载歌词。")}
      <div style="margin-top:10px"><button class="btn small primary" id="vTrackFallback">${tr("按单曲逐首匹配歌词")}</button></div></div>`;
  }
  html += versions.map((v, i) => {
    const hitLine = v.has_detail
      ? tr("本地命中 {hits}/{local} 首 · 平台共 {total} 首", { hits: v.title_hits, local: localCount, total: v.tracks_total })
      : tr("平台未提供曲目列表（仅按名字与曲目数估算，平台 {total} 首）", { total: v.tracks_total });
    const diff = (v.songs_only_local || []).length
      ? `<div class="hint">${tr("本地多出（平台这张没有）：{names}", { names: esc(v.songs_only_local.join("、")) })}</div>` : "";
    const miss = (v.songs_only_remote || []).length
      ? `<div class="hint muted">${tr("平台多出（本地缺）：{names}", { names: esc(v.songs_only_remote.join("、")) })}</div>` : "";
    const isCur = cur && cur === v.name;
    return `<div class="cand ${i === 0 ? "rec" : ""}">
      <div class="cand-head">
        <span class="src">${esc((v.sources && v.sources.length > 1 ? v.sources : [v.source]).join(" + "))}</span>
        ${i === 0 ? `<span class="rec-tag">${tr("推荐")}</span>` : ""}
        ${v.match_by === "tracks" ? `<span class="tag ok">${tr("按曲目表识别")}</span>` : ""}
        ${isCur ? `<span class="tag ok">${tr("当前")}</span>` : ""}
        <h4>${esc(v.name)}</h4>
        <span class="muted">${esc(v.artist)}${v.year ? " · " + v.year : ""}</span>
        <span class="score">${tr("匹配 {score} · 曲目 {n}", { score: `<b>${v.score}</b>`, n: v.tracks_total })}</span>
      </div>
      <div class="reasons"><span class="reason">${esc(hitLine)}</span></div>
      ${diff}${miss}
      <div class="preview">${esc((v.songs_sample || []).join(" / "))}</div>
      <div class="cand-foot">
        <button class="btn small primary" data-pick="${i}">${isCur ? tr("仍用这张") : (q2 && q2.matchOnly ? tr("用这张匹配") : tr("选这张并预览"))}</button>
      </div>
    </div>`;
  }).join("");
  const others = artistAlbums.filter(a => !versions.some(
    v => String(v.id) === String(a.id) && v.source === a.source));
  if (others.length) {
    html += `<h4 class="modal-sec">${tr("该歌手的其它专辑（点「指定」直接拿来匹配本专辑）")}</h4>`
      + others.map((a, i) => `<div class="cand compact">
          <div class="cand-head"><span class="src">${esc(a.source)}</span>
            <h4>${esc(a.name)}</h4>
            <span class="muted">${esc(a.artist || "")}${a.year ? " · " + a.year : ""}${a.size ? tr(" · {n} 首", { n: a.size }) : ""}</span>
          </div>
          <div class="cand-foot"><button class="btn small ghost" data-manual="${i}">${tr("指定")}</button></div>
        </div>`).join("");
  }
  html += `<div class="hint">${tr("同一张专辑的白金版/豪华版/再版曲目数不同，按上面「本地命中」挑最贴合的即可。")}${q2 && q2.matchOnly ? tr("选定后只记住平台专辑和曲目表，不下载歌词；需要歌词再点「预览补缺 / 整张预览」。") : tr("选定后进入下载预览，确认后才写盘。")}</div>`;
  return { html, versions, others, al };
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { versionListHtml });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $ } = MLD.dom;
const { cancelModalJobs } = MLD.actions;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

function showModal(title, sub, html, footer) {
  const request = ++MLD.shared.modalRequestSeq;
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
  return request === MLD.shared.modalRequestSeq && !$("#modal").classList.contains("hidden");
}

function hideModal() {
  const closing = MLD.shared.modalRequestSeq;
  MLD.shared.modalRequestSeq++;
  // 关闭弹窗即取消它启动的后台查询任务（查询类任务只为渲染弹窗，关了就没意义）。
  cancelModalJobs(closing);
  if (S.player) { try { S.player.pause(); } catch (e) {} S.player = null; }
  $("#modal").classList.add("hidden");
}

/* 弹窗基础入口：所有弹窗共用，业务模块按需取本地别名。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.ui = MLD.ui || {};
Object.assign(MLD.ui, { hideModal, isCurrentModalRequest, showModal });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr, trApiItem, trServer } = MLD.i18n;
const { $ } = MLD.dom;
const { api, toast } = MLD.core;
const { trackModalJob } = MLD.actions;
const { isCurrentModalRequest } = MLD.ui;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;
/* 动作基础层：曲目查找、标记、可修动作、dry-run、任务提交。内嵌歌词两动作在 06a1。 */
function trackById(id) {
  for (const a of (S.lib.albums || [])) {
    const t = (a.tracks || []).find(x => x.id === id);
    if (t) return t;
  }
  return S.tracks[id] || { id };
}

async function flagTrack(id, flag, value) {
  try {
    const r = await api("/api/track/flag", {
      method: "POST", body: JSON.stringify(withDryRun({ id, flag, value }))
    });
    toast(r.message_code
      ? trApiItem({ code: r.message_code, params: r.message_params, message: r.message })
      : (trServer(r.message) || tr("已更新标记")), "ok");
    if (r.track) MLD.cmd.run("main.patchLocalTrack", r.track);
    if (S.view === "detail") MLD.cmd.run("detail.renderDetail");
    MLD.cmd.run("main.render");
    MLD.cmd.run("settings.refreshData");
  } catch (e) {
    toast(tr("标记失败：{error}", { error: e.message }), "err");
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
    if (job && job.id) MLD.cmd.run("jobs.watch", job, false, onDone);
    return job;
  } catch (e) {
    toast(tr("{desc}：{error}", { desc, error: e.message }), "err");
  }
}

// 查询类任务（候选/专辑版本/下载预览）提交后秒回，结果放在 job.summary。
// 这个函数提交任务、等它跑到终态，再把 summary 交给调用方渲染弹窗。
// 与通用的 watchJob 不同：它返回 Promise，便于沿用原有的 async/await 渲染流程。
function runQueryJob(promise, desc, request) {
  return new Promise((resolve) => {
    promise.then(job => {
      if (!job || !job.id) return resolve({ __error__: tr("{desc}：任务未创建", { desc }) });
      // 弹窗在任务创建前就已关闭：立刻取消，别让任务条空转。
      if (request && !isCurrentModalRequest(request)) {
        api("/api/job/cancel", { method: "POST", body: JSON.stringify({ id: job.id }) }).catch(() => {});
        return resolve({ __error__: tr("任务已取消") });
      }
      trackModalJob(request, job.id);
      MLD.cmd.run("jobs.watch", job, true, (j) => {
        if (j.status === "error") {
          const logs = j.logs || [];
          const last = [...logs].reverse().find(l => l.level === "error" || l.l === "error");
          resolve({ __error__: tr((last && (last.m || last.message || last.msg)) || j.stage || j.message || tr("{desc}：任务失败", { desc })) });
        } else if (j.status === "cancelled") {
          resolve({ __error__: tr("任务已取消") });
        } else {
          resolve(j.summary || {});
        }
      });
    }).catch(e => resolve({ __error__: tr("{desc}：{error}", { desc, error: e.message }) }));
  });
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.actions。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { dryRunNow, flagTrack, hasFixable, localActionsFor, runQueryJob, startJob, syncJobbarSpace, trackById, withDryRun });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr, trApiItem, trId, trServer } = MLD.i18n;
const { $ } = MLD.dom;
const { api, esc, toast } = MLD.core;
const { ensureAlbumTracks } = MLD.library;
const { withDryRun } = MLD.actions;
const { showModal } = MLD.ui;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;
/* 选中状态与批量标记：选择信息、局部回写、批量标记、专辑标记 */
function updateSelInfo() {
  const n = S.selAlbums.size, m = S.selTracks.size;
  const parts = [];
  if (n) parts.push(tr("{n} 张专辑", { n }));
  if (m) parts.push(tr("{n} 首曲目", { n: m }));
  $("#selInfo").textContent = parts.length ? tr("已选 {items}", { items: parts.join(" / ") }) : tr("未选择");
  const dl = $("#btnAlbumDownload");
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
    MLD.cmd.run("main.render");
    MLD.cmd.run("settings.refreshData");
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

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.main。 */

MLD.cmd.on("main.patchLocalTrack", patchLocalTrack);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { albumScopeIds, flagTracks, markAlbums, patchLocalTrack, showFlagSkipped, updateSelInfo });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $, $$ } = MLD.dom;
const { esc, toast } = MLD.core;
const { updateSelInfo } = MLD.main;
const { MENU_TABS, categoryCounts } = MLD.main;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

/* 类目菜单与类目点击：切换全库/范围、专辑/曲目两种口径。
   类目计数与类目表在 04b1 里，加载早于本段。 */
function renderMenu() {
  // 目录模式是独立模式：顶部不显示专辑类目 chips（那些会切到专辑模式），
  // 只留目录专属动作栏，避免两个模式的入口混在一起。
  if (S.sideTab === "dir") {
    $("#filterChips").innerHTML = `<div class="menu-row"><span class="menu-empty">${tr("目录模式 · 从左侧选文件夹，可整夹修改标签")}</span></div>`;
    MLD.cmd.run("main.renderToolActions");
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
      MLD.cmd.run("tree.renderTree");
      try {
        MLD.cmd.run("main.render");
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
    MLD.cmd.run("tree.renderTree");
    try {
      MLD.cmd.run("main.render");
      window.scrollTo({ top: 0, behavior: "smooth" });
    } catch (e) {
      toast(tr("列表加载失败：{error}", { error: e.message }), "err");
    }
  }));
  MLD.cmd.run("main.renderToolActions");
  const activeTab = $("#filterChips .menu-tab.active");
  if (activeTab) activeTab.scrollIntoView({ block: "nearest", inline: "nearest" });
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { renderMenu });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $, $$ } = MLD.dom;
const { toast } = MLD.core;
const { dirKey } = MLD.tree;
const { renderMenu } = MLD.main;

/*


 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

function bindDirTree() {
  const tree = $("#tree");
  $$(".dir-caret", tree).forEach(c => {
    c.addEventListener("click", e => {
      e.stopPropagation();
      const p = c.getAttribute("data-dir-toggle");
      // 语义反转：dirCollapsed 存「折叠」的节点，点一下切换折叠状态。
      if (S.dirCollapsed.has(p)) S.dirCollapsed.delete(p); else S.dirCollapsed.add(p);
      MLD.cmd.run("tree.renderDirTree");
    });
  });
  $$(".dir-node", tree).forEach(row => {
    row.addEventListener("click", e => {
      if (e.target.closest(".dir-caret")) return;
      const p = row.getAttribute("data-dir");
      S.dirFilter = p;
      S.dirCollapsed.delete(p);   // 点开目录时确保它是展开的
      S.view = "dirtracks";
      // 切目录会清空勾选（不同目录的曲目混在一起批量写标签会写错文件夹），
      // 但必须明确告诉用户，否则从别的目录切回来发现勾选全没了，像是界面丢状态。
      if (S.selTracks.size) toast(tr("已清空 {n} 首之前的勾选", { n: S.selTracks.size }), "ok");
      S.selTracks.clear();
      MLD.cmd.run("main.render");
      MLD.cmd.run("tree.renderTree");
      window.scrollTo({ top: 0, behavior: "smooth" });
    });
  });
}

// 目录视图：选中目录（含子目录）下的所有曲目，按真实路径取，不走 album_id 分组
function tracksInDir(dir) {
  // 与 buildDirTree 用同一个 dirKey：以前这里另外 toLowerCase()，
  // NAS 上同时存在 Music/ABBA 与 Music/abba 时，点哪个都会把两个目录的曲目
  // 一起列出来，接着「全选 → 快速修改标签/统一封面」就会写进另一个文件夹。
  const normDir = dirKey(dir);
  return Object.values(S.tracks || {}).filter(t => {
    // 与 buildDirTree 同一套兜底：album_dir 为空的老曲目用 path 父目录，
    // 否则左栏树里可见（还带计数）、点进右侧却 0 首，勾选也无法命中。
    let raw = t.album_dir || "";
    if (!raw && t.path) raw = t.path.replace(/[\\/][^\\/]*$/, "");
    const ad = dirKey(raw);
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
        MLD.cmd.run("tree.renderTree");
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
      MLD.cmd.run("main.render");
      MLD.cmd.run("tree.renderTree");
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
      MLD.cmd.run("tree.renderTree"); MLD.cmd.run("main.render");
    });
  });
  $$(".al-check", tree).forEach(cb => {
    cb.addEventListener("change", e => {
      e.stopPropagation();
      const id = cb.getAttribute("data-album");
      if (cb.checked) S.selAlbums.add(id); else S.selAlbums.delete(id);
      MLD.cmd.run("tree.renderTree"); MLD.cmd.run("main.render");
    });
  });
  $$(".album-row", tree).forEach(row => {
    row.addEventListener("click", e => {
      if (e.target.matches("input")) return;
      MLD.cmd.run("detail.openAlbum", row.getAttribute("data-album"));
    });
  });
}

/* 目录树事件绑定与目录内曲目取数。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.tree = MLD.tree || {};
Object.assign(MLD.tree, { bindDirTree, bindTree, tracksInDir });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $, $$ } = MLD.dom;
const { esc } = MLD.core;
const { tracksPending } = MLD.library;
const { bindTree, tracksInDir } = MLD.tree;
const { updateSelInfo } = MLD.main;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

function albumOfTrack(t) {
  if (!t) return null;
  return (S.lib.albums || []).find(a => a.id === t.album_id) || null;
}

/* 目录视图专属：只改右侧勾选的曲目（必须在当前目录内），写 album / album_artist 标签。
   预填文件夹名作专辑名、所选第一首的专辑艺人作艺人，用户确认后走后端按 id 精确写。
   2.3.14 起：支持可选统一修改专辑封面（选一张图片，写入所有勾选曲目的内嵌封面）。 */

function selectedTracksInDir(dir) {
  const inDir = new Set(tracksInDir(dir).map(t => t.id));
  return Array.from(S.selTracks).map(id => S.tracks[id]).filter(t => t && inDir.has(t.id));
}

/* ---------------- 音乐库树（左栏两个视图：歌手/专辑、目录） ---------------- */
function renderTree() {
  if (S.sideTab === "dir") return MLD.cmd.run("tree.renderDirTree");
  return renderAlbumTree();
}

function renderAlbumTree() {
  const kw = S.treeSearch.trim().toLowerCase();
  const tree = $("#tree");
  const artists = S.lib.artists || [];
  if (!artists.length) {
    tree.innerHTML = `<div class="empty">${tr("还没有曲目数据，点右上角「扫描音乐库」")}</div>`;
    updateSelInfo();
    return;
  }
  // 专辑列表不再带曲目明细，按歌名搜索改用 /api/tracks 的全量曲目：
  // 先算出命中的专辑 id，树里再按 id 匹配，否则「搜歌名」会一条都搜不到。
  const trackHit = new Set();
  if (kw && !S.tracksReady) {
    // 按歌名搜索依赖曲目全量：还没拉到就先显示“正在加载”，
    // 不要先用空表算一遍“没有匹配的歌手/专辑”再跳变。
    if (tracksPending(tree, () => { if (S.treeSearch.trim()) renderTree(); })) {
      updateSelInfo();
      return;
    }
  }
  if (kw) {
    Object.values(S.tracks || {}).forEach(t => {
      const n = ((t.name || "") + " " + (t.title || "")).toLowerCase();
      if (n.includes(kw)) trackHit.add(t.album_id);
    });
  }
  let html = "";
  let shown = 0;
  artists.forEach(a => {
    const all = (a.albums || []).filter(al =>
      !kw || a.name.toLowerCase().includes(kw) ||
      al.name.toLowerCase().includes(kw) ||
      trackHit.has(al.id)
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
        ${missCount ? `<span class="badge miss">${tr("缺{n}", { n: missCount })}</span>` : ""}
        <span class="badge">${all.length}</span>
      </div>
      <div class="albums ${open ? "open" : ""}">
        ${albumRows}
        ${singles.length ? `<div class="single-group">
          <div class="single-head"><span>${tr("单曲")}</span><span class="badge">${singles.length}</span></div>
          ${singleRows}
        </div>` : ""}
      </div>
    </div>`;
  });
  tree.innerHTML = shown ? html : `<div class="empty">${tr("没有匹配的歌手 / 专辑")}</div>`;
  $$(".a-check", tree).forEach(cb => { if (cb.getAttribute("data-indet")) cb.indeterminate = true; });
  updateSelInfo();
  bindTree();
}

/* ---------------- 目录视图：按真实路径逐级展开 ---------------- */
// 从曲目 album_dir 拼出目录树，绕开 album_id 归并（同一 album_id 的不同文件夹会分开）。
// 每个节点携带 dir 路径、直接曲目数、子树曲目数。
/* 目录树缓存：建树要遍历全部曲目，折叠/展开一次也整树重算的话，万级库会明显卡。
   只有曲目版本（每次重拉 /api/tracks +1）或音乐根配置变化才重建。 */

/* 目录树基础：专辑归属、目录勾选、两套树的总入口。 */

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("tree.renderTree", renderTree);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.tree = MLD.tree || {};
Object.assign(MLD.tree, { albumOfTrack, renderAlbumTree, renderTree, selectedTracksInDir });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { apiErrTexts, tr } = MLD.i18n;
const { $, $$ } = MLD.dom;
const { api, esc, toast } = MLD.core;
const { loadLibrary } = MLD.library;
const { renderTree, selectedTracksInDir } = MLD.tree;
const { coreNormPath } = MLD.tree;
const { withDryRun } = MLD.actions;
const { hideModal, showModal } = MLD.ui;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;
// 表单模板在 03a1-dir-tags-form，加载晚于本段：运行时取。
const dirTagsFormHtml = (...a) => MLD.tree.dirTagsFormHtml(...a);

const DIR_TAGS_COVER_MAX = 12 << 20; // 与后端 media.CoverEmbedMax 保持一致

function openDirTagsEditor(dir, trackIds) {
  // trackIds 来自「专辑详情 → 整张改标签」：不改用户当前勾选状态，只改这一批。
  const tracks = Array.isArray(trackIds) && trackIds.length
    ? trackIds.map(x => (typeof x === "string" ? S.tracks[x] : x)).filter(Boolean)
    : selectedTracksInDir(dir);
  if (!tracks.length) return toast(tr("请先在右侧勾选要修改的曲目"), "err");
  const folderName = coreNormPath(dir).split("/").filter(Boolean).pop() || dir;
  const writable = tracks.filter(t => t.tag_writable);
  const readonly = tracks.length - writable.length;
  const first = tracks[0] || {};
  const guessArtist = first.album_artist_tag || first.album_artist || first.artist || "";
  const preview = tracks.slice(0, 12).map(t => `<div class="cand-row" style="padding:3px 0">${esc(t.name || t.title || t.id)}</div>`).join("")
    + (tracks.length > 12 ? `<div class="hint muted" style="padding:3px 0">${tr("…还有 {n} 首", { n: tracks.length - 12 })}</div>` : "");
  let coverData = ""; // 选中的封面 data URL；空 = 不动封面
  showModal(tr("快速修改标签"), tr("文件夹：{path}", { path: coreNormPath(dir) }),
    dirTagsFormHtml({ path: coreNormPath(dir), folderName, guessArtist, tracks, writable, readonly, preview }));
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
    if (!/^image\/(jpeg|png|webp)$/.test(f.type)) return toast(tr("只支持 jpg / png / webp 图片"), "err");
    if (f.size > DIR_TAGS_COVER_MAX) return toast(tr("图片太大（{mb}MB），上限 12MB", { mb: (f.size / 1048576).toFixed(1) }), "err");
    const rd = new FileReader();
    rd.onload = () => showCover(String(rd.result || ""));
    rd.onerror = () => toast(tr("读取图片失败"), "err");
    rd.readAsDataURL(f);
  });
  $$("#modalBody [data-dte]").forEach(b => b.addEventListener("click", async () => {
    if (b.getAttribute("data-dte") === "no") return hideModal();
    if (b.disabled) return;
    const albumName = ($("#dteAlbum") || {}).value.trim() || "";
    const albumArtist = ($("#dteArtist") || {}).value.trim() || "";
    const performer = ($("#dtePerformer") || {}).value.trim() || "";
    if (!albumName && !albumArtist && !performer && !coverData) return toast(tr("专辑名、专辑艺人、演唱者、封面至少填/选一个"), "err");
    const btn = b; btn.disabled = true; const old = btn.textContent; btn.textContent = tr("写入中…");
    try {
      const payload = withDryRun({ dir, ids: tracks.map(t => t.id), album_name: albumName, album_artist: albumArtist, artist: performer });
      if (coverData) {
        // 预检只需要「会有封面改动」这个事实：12MB 图 base64 后约 16MB，
        // 传一遍只为拿回“将会写入”，请求体和耗时都不划算。
        payload.has_cover = true;
        if (!payload.dry_run) payload.cover_data = coverData;
      }
      const r = await api("/api/tracks/tags/edit", { method: "POST", body: JSON.stringify(payload) });
      hideModal();
      await loadLibrary();
      renderTree(); MLD.cmd.run("main.render");
      const failed = r.failed || [];
      // 预检模式后端没写盘，必须如实说「未写入」，不能沿用「已写入」文案。
      if (r.dry_run) {
        toast(tr("预检：将写入 {n} 首（未写入）{failedPart}", {
          n: r.changed || 0,
          failedPart: failed.length ? tr("，{n} 首会被跳过/失败", { n: failed.length }) : "",
        }), failed.length ? "err" : "ok");
      } else {
        toast(tr("已写入 {n} 首{failedPart}", {
          n: r.changed || 0,
          failedPart: failed.length ? tr("，{n} 首失败", { n: failed.length }) : "",
        }), failed.length ? "err" : "ok");
      }
      if (failed.length) MLD.cmd.run("ui.confirmDo", tr("部分曲目写入失败"), apiErrTexts(r, failed.length).map(x => `<div>${esc(x)}</div>`).join(""), tr("知道了"), () => {});
    } catch (e) {
      toast(tr("写入失败：{error}", { error: e.message }), "err");
      btn.disabled = false; btn.textContent = old;
    }
  }));
}

/* 目录快速改标签：批量写专辑名/艺人/封面；表单模板见 03a1。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.tree = MLD.tree || {};
Object.assign(MLD.tree, { openDirTagsEditor });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { esc } = MLD.core;
const { tracksPending } = MLD.library;
const { buildDirTree } = MLD.tree;
const { bindDirTree } = MLD.tree;
const { updateSelInfo } = MLD.main;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

/* 目录树渲染：搜索命中标记、展开/折叠、选中态与空库提示。
   节点树由 03b-dir-tree-build 构建，本段加载在其后。 */
function renderDirTree() {
  const tree = $("#tree");
  // 整棵目录树都由曲目的真实路径拼出来，曲目全量还没按需加载时先拉一次，
  // 不要显示成“还没有目录数据”（那会让用户以为库是空的）。
  if (tracksPending(tree, () => { MLD.cmd.run("tree.renderTree"); MLD.cmd.run("main.render"); })) {
    updateSelInfo();
    return;
  }
  const kw = S.treeSearch.trim().toLowerCase();
  const root = buildDirTree();
  const allNodes = [root];
  const walk = (n) => { Object.values(n.children).forEach(c => { allNodes.push(c); walk(c); }); };
  walk(root);
  // 重建后选中的目录可能已经不存在（被删/改名）：清掉过滤，否则右侧一直显示
  // “这个目录下没有曲目”，左侧树却已经没有对应节点，只能手动点「返回目录树」。
  if (S.dirFilter && !allNodes.some(n => n.path === S.dirFilter)) S.dirFilter = "";
  // 目录树默认全展开；S.dirCollapsed 只记录「用户手动折叠」的节点。
  // 这样扫描后新出现的节点天然展开，不再需要 dirsInit 一次性标记（那个标记
  // 在曲库加载前就消费掉，导致扫描后全折叠、只能靠搜索才展开）。
  if (allNodes.length <= 1) {
    const total = Object.keys(S.tracks || {}).length;
    const withDir = Object.values(S.tracks || {}).filter(t => t.album_dir || t.path).length;
    tree.innerHTML = `<div class="empty">${tr("还没有目录数据")}<br><span style="font-size:11px">${tr("曲库 {total} 首，其中有路径信息 {withDir} 首", { total, withDir })}</span></div>`;
    updateSelInfo();
    return;
  }
  // 搜索命中一次后序遍历算好：节点自己命中（名字/路径/直属曲目歌名·演唱者）
  // 或子树里有命中都标在 _kwHit 上。以前每个节点都递归重扫子树，
  // 搜索状态下是 O(节点数 × 曲目数)，万级库一输入就卡。
  const markHit = (n) => {
    let hit = !!kw && (
      n.name.toLowerCase().includes(kw)
      || n.path.toLowerCase().includes(kw)
      || (n.direct || []).some(t =>
        (t.name || "").toLowerCase().includes(kw)
        || (t.title || "").toLowerCase().includes(kw)
        || (t.artist || "").toLowerCase().includes(kw))
    );
    Object.values(n.children).forEach(ch => { if (markHit(ch)) hit = true; });
    // 子孙命中时父辈也要显示，否则搜索专辑名会被中间层挡掉。
    n._kwHit = hit;
    return hit;
  };
  markHit(root);
  const subtreeMatch = (n) => !kw || n._kwHit;
  const renderNode = (n, depth) => {
    if (!subtreeMatch(n) && !n.isRoot) return "";
    const children = Object.values(n.children);
    // 默认展开；只有用户手动折叠过的节点才收起。搜索时强制全部展开。
    const open = !S.dirCollapsed.has(n.path) || !!kw;
    const selected = !n.isRoot && S.dirFilter === n.path;
    const pad = n.isRoot ? 0 : depth;
    let html = `<div class="dir-node${selected ? " sel" : ""}" data-dir="${esc(n.path)}" style="padding-left:${8 + pad * 15}px">`
      + (children.length ? `<span class="caret dir-caret ${open ? "open" : ""}" data-dir-toggle="${esc(n.path)}">▶</span>` : '<span class="caret-dir-space"></span>')
      + `<span class="dir-name" title="${esc(n.path)}">${esc(n.isRoot ? tr("音乐库") : n.name)}</span>`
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
  if (!Object.keys(root.children).length && !kw) html = `<div class="empty">${tr("还没有目录数据")}<br><span style="font-size:11px">${tr("曲库 {n} 首", { n: Object.keys(S.tracks || {}).length })}</span></div>`;
  tree.innerHTML = html || `<div class="empty">${tr("没有匹配的目录")}</div>`;
  bindDirTree();
  updateSelInfo();
}

MLD.cmd.on("tree.renderDirTree", renderDirTree);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.tree = MLD.tree || {};
Object.assign(MLD.tree, { renderDirTree });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { localActionsFor } = MLD.actions;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;
/* 专辑动作与问题选择：专辑状态、勾选集合、批量修复问题码。
 * 卡片按钮与多张专辑处理计划（视图层）在 04c-album-plan，加载晚于本段。 */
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

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.main。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { albumUiState, selectedDownloadTrackIds, selectedIssueCodes, selectedTrackIds });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { hasFixable } = MLD.actions;

/* 单曲动作计划：给定一首曲目与渲染选项，算出「主按钮 / 次按钮 / 更多动作」三组动作及
 * 按钮文案。纯计算，不碰 DOM、不发请求；模板渲染在 05b（加载早于本段）。
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

function trackFixLabel(t) {
  const issue = (t.issues || []).find(i => i.fix && !i.manual && i.fix !== "download_lyric" && i.fix !== "replace_lyric") || {};
  const byAction = {
    rename_lrc: tr("重命名歌词"),
    adopt_named_lrc: tr("改用同名歌词"),
    rename_audio: tr("重命名音频"),
    fix_lrc_meta: tr("补齐抬头"),
    fix_tags: tr("修复标签"),
    merge_bilingual: tr("整理双语"),
    convert_encoding: tr("修复编码"),
    repair_timeline: tr("修复时间轴"),
    adopt_lrc: tr("配对歌词"),
    to_simplified: tr("转简体"),
    to_traditional: tr("转繁体"),
  };
  const byCode = {
    tag_mismatch: tr("修复标签"),
    lrc_no_title: tr("补齐抬头"),
    bilingual_unmerged: tr("整理双语"),
    lyric_duplicated: tr("整理重复行"),
    encoding_bad: tr("修复编码"),
    timeline_invalid: tr("修复时间轴"),
    filename_mismatch: tr("重命名歌词"),
    lrc_orphan: tr("配对歌词"),
    traditional_text: tr("转简体"),
  };
  return byAction[issue.fix] || byCode[issue.code] || tr("修复此问题");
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
  if (!hasLrc && !inst) primary = { act: "cand", label: tr("智能匹配"), title: tr("这首歌没有歌词，先检索候选") };
  else if (needsReplace) primary = { act: "cand", label: tr("智能匹配"), title: tr("当前歌词疑似错配，重新检索候选") };
  else if (fixable) primary = { act: "fix", label: trackFixLabel(t), title: tr("只按这首歌当前的问题做本地修复"), code: fixCode };
  else if (compareBad) primary = { act: "preview", label: tr("预览对比"), title: tr("查看本地歌词与平台差异") };
  else primary = { act: "play", label: tr("试听核对"), title: tr("边听边核对歌词时间轴") };
  let secondary = null;
  if (hasLrc) {
    if (primary.act === "play") secondary = { act: "preview", label: tr("预览"), title: tr("查看当前 .lrc 内容") };
    else secondary = { act: "play", label: tr("试听核对"), title: tr("边听边核对歌词时间轴") };
  }
  const more = [];
  const seen = new Set([primary.act, secondary && secondary.act].filter(Boolean));
  const add = (act, label, title, disabled, code) => {
    if (seen.has(act)) return;
    seen.add(act);
    more.push({ act, label, title, disabled: !!disabled, code: code || "" });
  };
  add("cand", tr("智能匹配"), tr("多源检索并评估歌词"));
  if (fixable) add("fix", tr("修复"), tr("按当前问题做本地修复"), false, fixCode);
  if (hasLrc) add("inwrite", tr("写入内嵌"), tr("把同名 .lrc 写入音频内嵌歌词，会先备份并确认"));
  if (hasInline) add("inexport", tr("导出 lrc"), tr("把音频内嵌歌词导出成同名 .lrc"));
  add("preview", tr("预览"), tr("查看当前 .lrc 内容"));
  add("edit", tr("编辑"), tr("编辑当前 .lrc 并保存"));
  add("play", tr("试听核对"), tr("边听边核对歌词时间轴"));
  add("inst", inst ? tr("取消纯音乐") : tr("标纯音乐"), inst ? tr("取消纯音乐标记") : tr("纯音乐：写占位歌词；若已有错配歌词会先备份再替换为占位，不再按缺歌词处理"));
  add("perf", t.perfect ? tr("取消已处理") : tr("标已处理"), tr("歌词文件不变就不再处理这首歌"));
  if (t.notbilingual || (t.issues || []).some(i => i.code === "bilingual_unmerged")) {
    add(t.notbilingual ? "unnb" : "nb", t.notbilingual ? tr("取消非双语") : tr("不是双语"), tr("这首的中英同行不是译文，标记后不再报双语未整理"));
  }
  if (q.showAlbum && t.album_id) add("album", tr("查看专辑"), tr("打开这首歌所属的专辑"));
  if (S.config.rename_audio_with_lrc && t.tag_title) add("renaudio", tr("重命名音频"), tr("按音频元数据的「音轨号 - 歌名 - 歌手」重命名；文件名已一致时跳过"));
  add("meta", tr("编辑标签"), tr("只改这一首的标题/演唱者/专辑/专辑艺人/轨号；写入前备份，不动其他曲目"));
  add("tag", tr("刮削标签"), tr("用平台专辑元数据写专辑/演唱者，并嵌入封面；不改歌词"));
  return { primary, secondary, more, hasLrc, inst, fixable };
}

/* 曲目动作计划（纯计算）。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.detail = MLD.detail || {};
Object.assign(MLD.detail, { trackActionPlan, trackFixLabel });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr, trIssueLabel, trLyricReview, trServer } = MLD.i18n;
const { esc } = MLD.core;
const { trackActionPlan } = MLD.detail;

/* 曲目卡片与按钮模板。动作计划（主/次/更多动作怎么算）在 05b1，加载晚于本段，
 * 因此按钮渲染只在调用时取 trackActionPlan。
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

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
  const st = ({ bad: tr("严重"), warn: tr("警告"), ok: tr("正常") })[t.status] || esc(t.status || "");
  const meta = [];
  if (t.duration) meta.push(Number(t.duration).toFixed(0) + "s");
  if (t.title) meta.push(esc(t.title));
  if (t.artist_raw && t.artist_raw !== al.artist) meta.push(tr("艺人 {name}", { name: esc(t.artist_raw) }));
  if (t.compare && t.compare.verdict) {
    const verdict = {
      same: tr("与平台一致"), local_better: tr("本地更优"), remote_better: tr("平台更优"),
      text_wrong: tr("正文不符"), doubt: tr("存疑"), axis_ok: tr("时间轴达标"), axis_short: tr("时间轴偏短")
    }[t.compare.verdict] || t.compare.verdict;
    const color = ["doubt", "text_wrong", "axis_short"].includes(t.compare.verdict) ? "var(--amber)" : "var(--muted)";
    meta.push(`<span title="${esc(trServer(t.compare.detail || ""))}" style="color:${color}">${tr("已比对：{verdict}", { verdict: esc(verdict) })}</span>`);
  }
  if (t.instrumental) meta.push(tr("纯音乐"));
  if (t.lyric_review) meta.push(`<span style="color:var(--amber)" title="${esc(trLyricReview(t))}">${tr("待确认")}</span>`);
  if (t.perfect) meta.push(`<span style="color:var(--lime)">${tr("已处理")}</span>`);
  if (t.notbilingual) meta.push(`<span style="color:var(--muted)" title="${tr("人工标记：这首不按双语处理")}">${tr("非双语")}</span>`);
  if (t.verify && ["ok", "warn", "wrong"].includes(t.verify.status)) {
    const vs = t.verify.status === "wrong" ? tr(" 错配") : (t.verify.status === "warn" ? tr(" 疑似") : "");
    meta.push(`<span style="color:${t.verify.status === "ok" ? "var(--lime)" : "var(--amber)"}">${tr("已核对{state} {pct}%", { state: vs, pct: Math.round((t.verify.sim || 0) * 100) })}</span>`);
  }
  const safeIssues = t.issues || [];
  const issues = safeIssues.length ? `<div class="album-issues">${safeIssues.map(i =>
    `<span class="issue ${i.level === "high" ? "bad" : ""}${i.level === "info" ? " info" : ""}" title="${esc(trServer(i.detail))}">${i.level === "info" ? tr("提醒 · ") : ""}${esc(trIssueLabel(i))}<small> · ${esc(trServer(i.detail))}</small></span>`).join("")}</div>`
    : `<div class="sr-sub muted">${tr("无问题")}</div>`;
  const disc = (al.discs || 0) > 1 ? `<small class="muted">${tr("CD{disc} · {track}　", { disc: t.disc || 1, track: esc(t.track_no || "") })}</small>` : "";
  return `<div class="stat-row album-track">
    <div class="sr-check"><input type="checkbox" data-tk="${t.id}" ${S.selTracks.has(t.id) ? "checked" : ""} aria-label="${tr("选择 {name}", { name: esc(t.name) })}"></div>
    <div class="sr-main">
      <div class="sr-name">${disc}${esc(t.name)}</div>
      <div class="sr-sub">${meta.join(" · ")}</div>
      ${issues}
    </div>
    <div class="sr-mid"><span class="sr-status"><span class="status-dot ${esc(t.status)}"></span>${esc(st)}</span></div>
    <div class="sr-tools">${albumTrackToolsHtml(t)}</div>
  </div>`;
}

/* 曲目卡片模板。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.detail = MLD.detail || {};
Object.assign(MLD.detail, { albumTrackCardHtml, albumTrackToolsHtml, trackActionButtons });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { esc, api, toast } = MLD.core;
const { tr } = MLD.i18n;
const { trackById, dryRunNow, withDryRun } = MLD.actions;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* 内嵌歌词的单曲动作：写入音频、导出为 .lrc。
   两者都必须走确认弹窗（属 manual 动作，不并入「修复」批量）。
   trackById / dryRunNow / withDryRun 来自 06a，加载早于本段。 */
async function inlineWrite(tid) {
  const t = trackById(tid);
  if (!t) return;
  if (!(t.lrc_name || t.lrc_path)) {
    toast(tr("这首没有同名 .lrc，没有可写入的歌词：先下载或导入一份 .lrc"), "err");
    return;
  }
  if (t.tag_writable === false) {
    toast(tr("这个音频格式暂不支持写入内嵌歌词（支持 FLAC / MP3），可以改用「导出 lrc」反向同步"), "err");
    return;
  }
  const dry = dryRunNow();
  const hasInline = !!t.inline_key || (t.issues || []).some(i => i.code === "inline_mismatch");
  MLD.cmd.run("ui.confirmDo", tr("写入音频内嵌歌词"),
    `${hasInline ? tr("音频<b>已有内嵌歌词</b>，本次会替换它。") : tr("音频<b>目前没有内嵌歌词</b>，本次会新写入一份。")}<br>
     ${tr("写入内容 = 当前同名 .lrc（{name}）：所有键名里带 LYRIC 的字段（LYRICS、LYRIC、UNSYNCEDLYRICS、SYNCEDLYRICS、自定义 LYRICS-* 等）全部清掉，最后只保留一份 LYRICS。作词人 LYRICIST 属于人员信息，会保留。", { name: `<code>${esc(t.lrc_name || "")}</code>` })}<br>
     ${tr("写入前会先在原目录留底，写完读回校验，校验不过自动还原；写入中途中断不会写坏原文件，通过后留底即删。")}<br>
     ${dry ? `<span style="color:var(--amber)">${tr("注意：当前勾选了「仅预检不写入」，本次只会预检，不会真的写入。")}</span>` : ""}`,
    tr("确认写入"), async () => {
      try {
        const r = await api("/api/fix", {
          method: "POST",
          body: JSON.stringify(withDryRun({ ids: [tid], actions: ["write_inline_lyrics"],
            force_actions: ["write_inline_lyrics"], force: true,
            overwrite: true, title: tr("写入音频内嵌歌词") })),
        });
        if (r && r.id) MLD.cmd.run("jobs.watch", r);
        toast(tr("已提交：写入音频内嵌歌词"), "ok");
      } catch (e) { toast(tr("提交失败：{error}", { error: e.message }), "err"); }
    });
}

async function inlineExport(tid) {
  const t = trackById(tid);
  const hasLrc = !!(t.lrc_name || t.lrc_path);
  const dry = dryRunNow();
  MLD.cmd.run("ui.confirmDo", tr("内嵌歌词导出为 .lrc"),
    `${tr("将把音频里内嵌的歌词导出成与音频同名的 .lrc。")}
     ${hasLrc ? `<br><strong style="color:var(--amber)">${tr("同名 .lrc「{name}」已存在，继续会覆盖它", { name: esc(t.lrc_name || "") })}</strong>${tr("（覆盖前自动备份原文件）。")}`
             : `<br>${tr("当前没有同名 .lrc，会新建一份。")}`}
     <br>${dry ? `<span style="color:var(--amber)">${tr("注意：当前勾选了「仅预检不写入」，本次只会预检。")}</span>` : ""}`,
    hasLrc ? tr("确认覆盖并导出") : tr("确认导出"), async () => {
      try {
        const r = await api("/api/fix", {
          method: "POST",
          body: JSON.stringify(withDryRun({ ids: [tid], actions: ["export_inline_lyrics"],
            overwrite: true, title: tr("内嵌歌词导出") })),
        });
        if (r && r.id) MLD.cmd.run("jobs.watch", r);
        toast(tr("已提交：内嵌歌词导出"), "ok");
      } catch (e) { toast(tr("提交失败：{error}", { error: e.message }), "err"); }
    });
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { inlineExport, inlineWrite });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $, $$ } = MLD.dom;
const { api, esc, toast } = MLD.core;
const { startJob, withDryRun } = MLD.actions;
const { pvTrackPickable } = MLD.actions;
const { pvCompareRows, pvTrackRows } = MLD.actions;
const { hideModal, showModal } = MLD.ui;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

// 行级对比与候选标签在 06b0-download-row，两块 HTML 在 06b1a，均先于本段加载。

function renderDownloadPreview(d, opts) {
  const q = opts || {};
  const items = Array.isArray(d.items) ? d.items : [];
  const counts = d.counts || {};
  const coverable = items.filter(it => it.action === "cover").length;
  const locked = items.filter(it => it.action === "locked").length;
  const similarSkip = items.filter(it => it.action === "skip" && it.diff).length;
  const noCand = items.filter(it => it.action === "no_candidate" || it.action === "no_slot").length;
  const rows = pvCompareRows(items, q);
  const trackRows = pvTrackRows(items, q);
  const pickableCount = items.filter(pvTrackPickable).length;

  const summary = tr("平台 {platform} · 缺歌词 {missing} · 差异大待确认 {coverable} · 差异不大跳过 {similar} · 锁定 {locked} · 无候选 {noCand}", {
    platform: esc((d.platform && (d.platform.source + " · " + d.platform.name)) || ""),
    missing: counts.missing || 0, coverable, similar: similarSkip, locked, noCand,
  });
  const title = q.forceAll ? tr("重新下载整张专辑歌词") : tr("下载整张专辑歌词");
  const hint = q.forceAll
    ? tr("重新下载整张：左侧列出整张专辑曲目并默认勾选可下载项；perfect / manual 仍锁定，不会被覆盖。")
    : tr("左侧是整张专辑曲目，勾选决定这次写入哪几首；右侧只展开缺歌词和差异大的对比。perfect / manual 已锁定。");
  showModal(title, `${d.album_name || ""}${d.artist ? " · " + d.artist : ""}`, `
    <div class="hint" style="margin-bottom:8px">${summary}</div>
    <div class="hint" style="margin-bottom:10px">${hint}</div>
    <div class="album-download-layout">
      <aside class="album-track-panel">
        <div class="atp-head">
          <label class="atp-all"><input type="checkbox" data-pv-master> ${tr("全选")}</label>
          <span class="atp-count" id="pvPickCount">${tr("已选 0 / {n}", { n: items.length })}</span>
        </div>
        <div class="atp-list">${trackRows || `<div class="empty">${tr("专辑没有曲目")}</div>`}</div>
      </aside>
      <div class="preview-list">${rows || `<div class="empty">${tr("没有需要展开对比的曲目")}</div>`}</div>
    </div>`,
    `<div class="tool-actions">
      <button class="btn small primary-ghost" data-pv="run">${tr("执行下载")}</button>
      <button class="btn small ghost" data-pv="cancel">${tr("取消")}</button>
      <span class="hint" id="pvCount"></span>
    </div>`);

  const trackBoxes = () => $$("#modalBody [data-pv-track]").filter(cb => !cb.disabled);
  const selIds = () => trackBoxes().filter(cb => cb.checked).map(cb => cb.getAttribute("data-pv-track"));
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
    if (btn) btn.textContent = sel.length ? tr("执行下载 · {n} 首", { n: sel.length }) : tr("执行下载");
    const cnt = $("#pvCount");
    if (cnt) cnt.textContent = tr("共 {total} 首 · 可下载 {pickable} 首 · 已选 {sel} 首", { total: items.length, pickable: pickableCount, sel: sel.length });
    const pickCnt = $("#pvPickCount");
    if (pickCnt) pickCnt.textContent = tr("已选 {sel} / {total}", { sel: sel.length, total: items.length });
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
    if (!sel.length) return toast(tr("先勾选要下载的曲目"));
    const selSet = new Set(sel);
    const overwrites = items.filter(it => selSet.has(it.id) && it.status !== "missing").map(it => it.id);
    const body = withDryRun({
      ids: sel,
      mode: "selected",
      overwrite_ids: overwrites,
    });
    hideModal();
    await startJob(api("/api/download", { method: "POST", body: JSON.stringify(body) }),
      tr("下载歌词（{n} 首）", { n: sel.length }));
  }));
}

/* 下载预览：逐行对比、曲目勾选、执行下载。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { renderDownloadPreview });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { api, esc, toast } = MLD.core;
const { runQueryJob } = MLD.actions;
const { renderDownloadPreview } = MLD.actions;
const { isCurrentModalRequest, showModal } = MLD.ui;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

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
  return { qq: tr("QQ音乐"), netease: tr("网易云") }[s] || s || tr("平台");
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
  MLD.cmd.run("main.render");
  if (view) view.scrollTop = top;
}

function autoMatchAlbum(al) {
  if (!al) return toast(tr("专辑不在当前曲库"), "err");
  if (albumIsMatched(al)) {
    return toast(tr("已匹配{platform} · {name}{songs}", {
      platform: albumPlatformLabel(al), name: al.name || "",
      songs: al.songs_total ? tr(" · 平台 {n} 首", { n: al.songs_total }) : "",
    }));
  }
  MLD.cmd.run("actions.resolveAlbums", [al.id], true);
}

function downloadAlbumFlow(albumId, opts) {
  const q = opts || {};
  const al = albumById(albumId);
  if (!al) return toast(tr("专辑不在当前曲库"), "err");
  // 未匹配：直接进版本列表，选完后直接进下载对比，不再多弹一层确认。
  if (!albumIsMatched(al)) return MLD.cmd.run("actions.openVersions", albumId, {});
  return previewAlbumDownload(albumId, q);
}

// 预览失败不能只剩一句错误：保留重试和改选版本，用户不用关掉弹窗重走一遍。
function showPreviewError(title, albumId, q, msg) {
  showModal(title, tr("预览失败"), `<div class="empty">${esc(msg)}</div>
    <div class="cand-foot">
      <button class="btn small primary" id="pvRetry">${tr("重试预览")}</button>
      <button class="btn small ghost" id="pvVersions">${tr("改选专辑版本")}</button>
    </div>`);
  const retry = $("#pvRetry");
  if (retry) retry.addEventListener("click", () => previewAlbumDownload(albumId, q));
  const vers = $("#pvVersions");
  if (vers) vers.addEventListener("click", () => MLD.cmd.run("actions.openVersions", albumId, {}));
}

async function previewAlbumDownload(albumId, opts) {
  const q = opts || {};
  const title = q.forceAll ? tr("重新下载整张专辑歌词") : tr("下载整张专辑歌词");
  const request = showModal(title, tr("正在比对本地歌词和平台候选…"),
            `<div class="empty"><span class="spin"></span>${tr("检索平台歌词，逐首生成差异，不会写盘…")}</div>`);
  try {
    // 整张预览改为后台任务，避免网关 504；结果从 job.summary 取回。
    const d = await runQueryJob(api("/api/album/download/preview", {
      method: "POST",
      body: JSON.stringify({ album_id: albumId, force_all: !!q.forceAll }),
    }), tr("生成整张专辑预览"), request);
    if (!isCurrentModalRequest(request)) return;
    if (d.__error__) {
      showPreviewError(title, albumId, q, d.__error__);
      return;
    }
    if (!d.matched) return MLD.cmd.run("actions.openVersions", albumId, {});
    renderDownloadPreview(d, q);
  } catch (e) {
    if (!isCurrentModalRequest(request)) return;
    showPreviewError(title, albumId, q, e.message);
  }
}

/* 专辑下载入口：匹配判定、直播结果回填、预览请求与失败重试。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { albumById, albumIsMatched, albumPlatformLabel, applyLiveAlbumMatch, applyLiveResolveItems, autoMatchAlbum, downloadAlbumFlow, previewAlbumDownload, renderMainKeepScroll, showPreviewError });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { api, toast } = MLD.core;
const { ensureAlbumTracks } = MLD.library;
const { selectedTrackIds } = MLD.main;
const { dryRunNow, localActionsFor, startJob, withDryRun } = MLD.actions;
const { albumById, albumIsMatched, albumPlatformLabel } = MLD.actions;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;
/* 专辑批量动作：匹配、核对、快速修复、批量修复 */
async function resolveAlbums(ids, force) {
  if (!ids.length) return toast(tr("请先选择专辑"), "err");
  // 改为后台任务：后端在单次请求里串行访问外部平台，专辑多时会被飞牛网关
  // 超时掐断（504），前端拿到的不是 JSON 而是网关错误页。任务化后接口秒回，
  // 进度在任务条显示，完成提示由 watchJob 按 summary 定制。
  await startJob(api("/api/albums/resolve", {
    method: "POST",
    body: JSON.stringify({ album_ids: ids, force: !!force }),
  }), tr("自动匹配专辑"));
}

/* 专辑级匹配不到时的兜底：按专辑范围逐首检索候选，只补缺歌词，已有 .lrc 一律保留。 */
async function fallbackAlbumTracks(albumIds) {
  if (!albumIds || !albumIds.length) return;
  try {
    await startJob(api("/api/download", {
      method: "POST",
      body: JSON.stringify(withDryRun({ album_ids: albumIds, mode: "missing" })),
    }), tr("单曲匹配歌词"));
  } catch (e) {
    toast(tr("单曲匹配提交失败：{error}", { error: e.message }), "err");
  }
}

async function verifyContent(ids, trackIds) {
  try {
    const body = trackIds && trackIds.length ? { ids: trackIds } : (ids && ids.length ? { album_ids: ids } : {});
    const job = await api("/api/verify", {
      method: "POST",
      body: JSON.stringify(body),
    });
    if (job && job.id) MLD.cmd.run("jobs.watch", job);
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
    if (job && job.id) MLD.cmd.run("jobs.watch", job);
  } catch (e) {
    toast(e.message, "err");
  }
}

async function batchFixTracks(codes, onlyIds) {
  const ids = onlyIds || selectedTrackIds();
  if (!ids.length) return toast(tr("先勾选或全选曲目"), "err");
  await quickFix(codes, [], { zh: S.zhMode }, ids);
}

async function batchFixAlbums(ids) {
  if (!ids.length) return toast(tr("请先勾选专辑"), "err");
  const albums = (S.lib.albums || []).filter(a => ids.includes(a.id));
  const tids = [];
  const failed = [];
  for (const al of albums) {
    await ensureAlbumTracks(al.id);
    // 读不出曲目不能当「没有问题」跳过：那样会在用户不知情时只修一半专辑。
    if (!Array.isArray(al.tracks)) { failed.push(al.name || al.id); continue; }
    al.tracks.forEach(t => {
      if (localActionsFor(t).length) tids.push(t.id);
    });
  }
  if (failed.length) {
    const shown = failed.slice(0, 3).join("、") + (failed.length > 3 ? "…" : "");
    return toast(tr("有 {n} 张专辑的曲目读取失败（{shown}），本次未提交修复；请稍后重试或刷新曲库", { n: failed.length, shown }), "err");
  }
  if (!tids.length) return toast(tr("选中的专辑没有可本地修复的问题"));
  // 不再把整张专辑的动作并集发给后端：每首歌按自己的 issue 决定修复动作，
  // 避免一首歌的 replace_lyric 被套到整张专辑。
  await startJob(api("/api/fix", {
    method: "POST", body: JSON.stringify(withDryRun({ ids: tids }))
  }), tr("批量修复"));
}

async function matchAlbums(ids) {
  if (!ids.length) return toast(tr("请先勾选专辑"), "err");
  const unmatched = ids.map(id => albumById(id)).filter(al => al && !albumIsMatched(al)).map(al => al.id);
  if (!unmatched.length) {
    return toast(tr("已匹配{platform} · {name}；要换版本请用「手动匹配专辑」", { platform: albumPlatformLabel(albumById(ids[0])), name: (albumById(ids[0]) && albumById(ids[0]).name) || "" }));
  }
  // 卡片「匹配专辑」= 自动匹配逻辑：不再先弹版本列表，直接搜最佳结果并记录。
  await resolveAlbums(unmatched, true);
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.actions。 */

MLD.cmd.on("actions.resolveAlbums", resolveAlbums);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { batchFixAlbums, batchFixTracks, fallbackAlbumTracks, matchAlbums, quickFix, resolveAlbums, verifyContent });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { api, toast } = MLD.core;
const { selectedDownloadTrackIds, selectedIssueCodes, selectedTrackIds } = MLD.main;
const { withDryRun } = MLD.actions;
const { batchFixTracks } = MLD.actions;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

/* 批量修复：本地修歌词 + 顺手补下载。 */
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
    if (job && job.id) MLD.cmd.run("jobs.watch", job);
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
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { autoDownloadForFix, batchFixSelected });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { api, toast } = MLD.core;
const { ensureAlbumTracks } = MLD.library;
const { localActionsFor, startJob, withDryRun } = MLD.actions;
const { albumById, albumIsMatched } = MLD.actions;
const { quickFix } = MLD.actions;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

async function downloadAlbums(ids) {
  if (!ids.length) return toast(tr("请先勾选专辑"), "err");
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
    title: tr("下载歌词（{n} 张专辑）", { n: ids.length }),
  });
  await startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }),
    tr("下载歌词（{n} 张专辑）", { n: ids.length }));
}

async function downloadTracks(ids) {
  if (!ids.length) return toast(tr("先勾选或全选缺歌词的曲目"), "err");
  // 缺歌词页不直接写盘：先按专辑归组，走“匹配专辑 → 预览补缺”的计划。
  const albumIds = [];
  ids.forEach(id => {
    const t = S.tracks[id];
    if (t && t.album_id && !albumIds.includes(t.album_id)) albumIds.push(t.album_id);
  });
  if (!albumIds.length) return toast(tr("这些曲目没有所属专辑信息"), "err");
  MLD.cmd.run("main.openAlbumPlan", albumIds, false, "download");
}

async function fixAlbum(al) {
  if (!al) return;
  if (al.id) await ensureAlbumTracks(al.id);
  if (!Array.isArray(al.tracks)) {
    return toast(tr("读取这张专辑的曲目失败：{error}，请刷新后重试", { error: al.tracksError || tr("未知原因") }), "err");
  }
  const ids = [];
  (al.tracks || []).forEach(t => {
    if (localActionsFor(t).length) ids.push(t.id);
  });
  if (!ids.length) return toast(tr("这张专辑没有可本地修复的问题"));
  await startJob(api("/api/fix", {
    method: "POST",
    body: JSON.stringify(withDryRun({ ids }))
  }), tr("修复本专辑"));
}

async function fixTracks(ids) {
  const tracks = ids.map(id => S.tracks[id]).filter(Boolean);
  if (!tracks.some(t => localActionsFor(t).length)) return toast(tr("该曲目没有可本地修复的问题"));
  await startJob(api("/api/fix", {
    method: "POST",
    body: JSON.stringify(withDryRun({ ids })),
  }), tr("修复"));
}

async function fixTrackCode(id, code) {
  // 行内「修复标签 / 整理双语」只修当前这一种问题，不顺手把同曲其它问题一起改。
  if (!code) return fixTracks([id]);
  await quickFix(code, [], { zh: S.zhMode }, [id]);
}

async function renameAudioTrack(id) {
  if (!S.config.rename_audio_with_lrc) {
    return toast(tr("请先在设置里开启「允许重命名音频文件」"), "err");
  }
  await startJob(api("/api/fix", {
    method: "POST",
    body: JSON.stringify(withDryRun({ ids: [id], actions: ["rename_audio"] })),
  }), tr("重命名音频"), () => MLD.cmd.run("settings.refreshData"));
}

/* 批量下载、专辑/曲目修复与重命名音频。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { downloadAlbums, downloadTracks, fixAlbum, fixTrackCode, fixTracks, renameAudioTrack });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $$ } = MLD.dom;
const { esc, toast } = MLD.core;
const { albumUiState } = MLD.main;
const { albumById, albumIsMatched, autoMatchAlbum, previewAlbumDownload } = MLD.actions;
const { fixAlbum } = MLD.actions;
const { verifyContent } = MLD.actions;
const { hideModal, showModal } = MLD.ui;

/* 专辑卡片按钮与「逐张处理」计划弹窗：只负责按钮文案与弹窗渲染，状态口径统一取
 * albumUiState（04c 定义）。

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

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

/* 多张专辑不复制详情页那排按钮：只生成一张逐张处理的计划 */
function openAlbumPlan(ids, overwrite, mode) {
  const wantDownload = mode === "download";
  const list = ids.map(id => albumById(id)).filter(Boolean);
  if (!list.length) return toast(tr("先勾选专辑"), "err");
  if (list.length === 1) {
    const al = list[0];
    if (!albumIsMatched(al)) {
      // 从「下载歌词」进来：先选平台专辑（元数据），选完直接进歌词预览。
      // 从「整理所选」进来：只匹配，不下载。
      return MLD.cmd.run("actions.openVersions", al.id, wantDownload ? {} : { matchOnly: true });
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
      if (al && !albumIsMatched(al)) MLD.cmd.run("actions.openVersions", id, {});
      else previewAlbumDownload(id, { forceAll: !!overwrite });
    }
    else if (act === "match") autoMatchAlbum(albumById(id));
    else if (act === "fix") fixAlbum(albumById(id));
    else if (act === "verify") verifyContent([id]);
    else previewAlbumDownload(id, { forceAll: !!overwrite });
  }));
}

/* 专辑卡片动作与多选计划弹窗（视图层）。 */

MLD.cmd.on("main.openAlbumPlan", openAlbumPlan);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { albumCardActions, openAlbumPlan });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $$ } = MLD.dom;
const { api, toast } = MLD.core;
const { loadLibrary } = MLD.library;
const { previewAlbumDownload } = MLD.actions;
const { hideModal, isCurrentModalRequest } = MLD.ui;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

/* 选版提交：禁用候选按钮、记录平台映射、刷新曲库并衔接下载预览 */
async function pickAlbumVersion(albumId, v, q2, request) {
  // 连点不同版本会并发发多个 /api/album/name，最终存下哪个取决于服务端完成顺序，
  // 不一定是用户最后点的那个。提交期间把所有候选按钮一起禁用。
  const btns = $$("#modalBody [data-pick], #modalBody [data-manual], #vTrackFallback");
  if (btns.some(b => b.disabled)) return;
  btns.forEach(b => { b.disabled = true; });
  try {
    toast(tr("正在记录平台专辑匹配…"));
    const r = await api("/api/album/name", { method: "POST", body: JSON.stringify({
      album_id: albumId, name: v.name, artist: v.artist, year: v.year,
      source: v.source, album_meta_id: v.id, tracks_total: v.tracks_total,
      score: v.score || 0, title_rate: v.title_rate || 0,
      download: false,
    }) });
    if (!isCurrentModalRequest(request)) return;
    hideModal();
    const afterClose = MLD.shared.modalRequestSeq;
    await loadLibrary(); MLD.cmd.run("main.render");
    const base = tr("已设为「{name}」{year}{songs}", {
      name: v.name,
      year: v.year ? tr("（{year}）", { year: v.year }) : "",
      songs: r.songs ? tr(" · 平台曲目 {n}", { n: r.songs }) : "",
    });
    toast(base);
    // 曲库刷新期间若已打开其它弹窗，旧选版流程不得再抢回弹窗。
    if (!q2.matchOnly && afterClose === MLD.shared.modalRequestSeq) previewAlbumDownload(albumId, {});
  } catch (e) {
    toast(tr("设置失败：{error}", { error: e.message }), "err");
    if (isCurrentModalRequest(request)) btns.forEach(b => { b.disabled = false; });
  }
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.actions。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { pickAlbumVersion });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $, $$ } = MLD.dom;
const { api, esc } = MLD.core;
const { runQueryJob } = MLD.actions;
const { fallbackAlbumTracks } = MLD.actions;
const { bindVersionSearch, versionSearchHtml } = MLD.actions;
const { versionListHtml } = MLD.actions;
const { pickAlbumVersion } = MLD.actions;
const { hideModal, isCurrentModalRequest, showModal } = MLD.ui;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;
/* 专辑版本候选查询与选版流程；候选列表模板在 06e3-version-list（加载早于本段）。
 * 06e3 排在该段之前，用段首解构安全。 */

async function openVersions(albumId, opts) {
  const al = (S.lib.albums || []).find(a => a.id === albumId) || {};
  const q2 = opts || {};
  const sub = tr("本地 {n} 首 · 文件夹「{dir}」 · {mode}", {
    n: al.stats ? al.stats.tracks : "", dir: al.dir_name || "",
    mode: q2.matchOnly ? tr("选定后只建立平台映射") : tr("先选平台专辑（元数据），再进入歌词预览"),
  });
  const request = showModal(q2.matchOnly ? tr("手动匹配专辑") : tr("选择平台专辑并下载歌词"), sub,
            `<div class="empty"><span class="spin"></span>${tr("正在查平台上的各个版本并比对曲目…")}</div>`);
  const qs = ["album_id=" + encodeURIComponent(albumId)];
  if (q2.album_name) qs.push("album_name=" + encodeURIComponent(q2.album_name));
  if (q2.artist) qs.push("artist=" + encodeURIComponent(q2.artist));
  if (q2.platforms) qs.push("platforms=" + encodeURIComponent(q2.platforms));
  try {
    // 专辑版本查询改为后台任务，避免网关 504；结果从 job.summary 取回。
    const d = (await runQueryJob(api("/api/album/versions?" + qs.join("&")), tr("查询专辑版本"), request)) || {};
    if (!isCurrentModalRequest(request)) return;
    const searchBar = versionSearchHtml({
      name: q2.album_name || (d && (d.query || d.hint)) || al.name || "",
      artist: q2.artist || (d && d.artist) || al.artist || "",
      platforms: q2.platforms || "all",
    });
    if (d.__error__) {
      $("#modalBody").innerHTML = searchBar + `<div class="empty">${tr("版本查询失败：{error}", { error: esc(d.__error__) })}</div>`;
      bindVersionSearch(albumId, q2);
      return;
    }
    const { html: listHtml, versions, others } = versionListHtml(d, q2, al);
    $("#modalBody").innerHTML = searchBar + listHtml;
    bindVersionSearch(albumId, q2);
    const fbBtn = $("#vTrackFallback");
    if (fbBtn) fbBtn.addEventListener("click", () => {
      hideModal();
      fallbackAlbumTracks([albumId]);
    });
    $$("#modalBody [data-pick]").forEach(b => b.addEventListener("click", () =>
      pickAlbumVersion(albumId, versions[Number(b.getAttribute("data-pick"))] || {}, q2, request)));
    $$("#modalBody [data-manual]").forEach(b => b.addEventListener("click", () => {
      const a = others[Number(b.getAttribute("data-manual"))];
      pickAlbumVersion(albumId, { name: a.name, artist: a.artist, year: a.year, source: a.source,
                    id: a.id, tracks_total: a.size || 0, score: 0, title_rate: 0 }, q2, request);
    }));
  } catch (e) {
    if (!isCurrentModalRequest(request)) return;
    $("#modalBody").innerHTML = versionSearchHtml({
      name: q2.album_name || al.name || "",
      artist: q2.artist || al.artist || "",
      platforms: q2.platforms || "all",
    }) + `<div class="empty">${tr("版本查询失败：{error}", { error: esc(e.message) })}</div>`;
    bindVersionSearch(albumId, q2);
  }
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.actions。 */

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("actions.openVersions", openVersions);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { openVersions });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { esc } = MLD.core;
const { tr } = MLD.i18n;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
// 候选弹窗的手动查询条：检索失败时也要保留，否则只能关掉弹窗从头再来。
function candidateSearchBar(t, q2, hint) {
  const text = hint || tr("歌名/标签不对？手动写个名字再搜一次（留空 = 用本地标签，回车即查）。");
  return `<div class="vsearch">
    <div class="hint">${esc(text)}</div>
    <div class="vsearch-row">
      <label class="vfield"><span class="vlabel">${tr("歌曲名")}</span><input id="mCName" type="text" placeholder="${tr("歌名，如 海阔天空")}" value="${esc((q2 && q2.title) || (t && t.title) || "")}"></label>
      <label class="vfield"><span class="vlabel">${tr("歌手")}</span><input id="mCArtist" type="text" placeholder="${tr("歌手，如 BEYOND")}" value="${esc((q2 && q2.artist) || (t && t.artist) || "")}"></label>
      <label class="vfield"><span class="vlabel">${tr("专辑名")}</span><input id="mCAlbum" type="text" placeholder="${tr("专辑（可空）")}" value="${esc((q2 && q2.album) || (t && t.album) || "")}"></label>
      <button class="btn small primary" id="mCGo">${tr("手动查询")}</button>
    </div>
  </div>`;
}

/* 候选卡片列表：来源、推荐标记、综合分/元数据分、命中原因与前 12 行预览。
 * 按钮不带行为，展开/纯音乐/使用 的分派由 07a 绑定。 */
function candidateCardsHtml(list) {
  return list.map((c, i) => `
      <div class="cand ${c.recommended ? "rec" : ""}">
        <div class="cand-head">
          <span class="src">${esc(c.source)}</span>
          ${c.recommended ? '<span class="rec-tag">' + tr("推荐") + "</span>" : ""}
          <h4>${esc(c.title)}</h4>
          <span class="muted">${esc(c.artist)}${c.duration ? " · " + c.duration.toFixed(0) + "s" : ""}</span>
          <span class="score">${tr("综合 {score} / 元数据 {meta}", { score: "<b>" + c.final_score + "</b>", meta: c.metadata_score })}</span>
        </div>
        <div class="reasons">${(c.reasons || []).map(r => '<span class="reason">' + esc(r) + "</span>").join("")}</div>
        <div class="preview">${esc((c.preview || "").split("\n").slice(0, 12).join("\n"))}</div>
        <div class="cand-foot">
          <button class="btn small ghost" data-toggle="${i}">${tr("展开全文")}</button>
          <button class="btn small ghost" data-inst="${i}" title="${tr("这首歌没有真人声/平台只给了说明文字：标记纯音乐并写占位歌词，之后不再报缺歌词")}">${tr("这是纯音乐")}</button>
          <button class="btn small primary" data-use="${i}">${i === 0 ? tr("使用这份歌词") : tr("改用这份")}</button>
        </div>
      </div>`).join("");
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.ui = MLD.ui || {};
Object.assign(MLD.ui, { candidateCardsHtml, candidateSearchBar });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { apiErrTexts, tr, trApiItem, trServer } = MLD.i18n;
const { $, $$ } = MLD.dom;
const { api, esc, toast } = MLD.core;
const { runQueryJob, startJob, withDryRun } = MLD.actions;
const { hideModal, isCurrentModalRequest, showModal } = MLD.ui;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

// 手动查询条与候选卡片模板在 07a1 里（加载晚于本段，运行时取）。
const candidateSearchBar = (...a) => MLD.ui.candidateSearchBar(...a);
const candidateCardsHtml = (...a) => MLD.ui.candidateCardsHtml(...a);

async function openCandidates(trackId, opts) {
  const t = S.tracks[trackId];
  const q2 = opts || {};
  const request = showModal(tr("智能匹配歌词"), (t ? `${t.artist} - ${t.title}` : ""), `<div class="empty"><span class="spin"></span>${tr("正在多源检索并评估歌词质量…")}</div>`);
  const qs = ["track_id=" + encodeURIComponent(trackId)];
  ["title", "artist", "album"].forEach(k => { if (q2[k]) qs.push(k + "=" + encodeURIComponent(q2[k])); });
  try {
    // 多源检索改为后台任务，避免网关 504；结果从 job.summary 取回。
    const d = await runQueryJob(api("/api/candidates?" + qs.join("&")), tr("检索歌词候选"), request);
    if (!isCurrentModalRequest(request)) return;
    if (d.__error__) {
      const qFail = d.query || {};
      $("#modalBody").innerHTML = candidateSearchBar(t, {
        title: q2.title || qFail.title,
        artist: q2.artist || qFail.artist,
        album: q2.album || qFail.album,
      }) + `<div class="empty">${tr("检索失败：{error}", { error: esc(d.__error__) })}</div>`;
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
      tr("已找到 {n} 个可下载候选，按综合分排序。歌名/标签不对？手动写个名字再搜一次（留空 = 用文件标签，回车即查）。", { n: list.length }));
    if (!list.length) {
      $("#modalBody").innerHTML = bar + `<div class="empty">${tr("没有找到候选")}${d.errors && d.errors.length ? "<br><small>" + esc(apiErrTexts(d, 10).join("; ")) + "</small>" : ""}<br><small>${tr("如果这首本来就是纯音乐，直接在曲目行点「标纯音乐」即可。")}</small></div>`;
      bindCandidateSearch(trackId, q2);
      return;
    }
    $("#modalBody").innerHTML = bar + candidateCardsHtml(list) + (d.errors && d.errors.length ? `<div class="hint">${tr("部分源不可用：{errors}", { errors: esc(apiErrTexts(d, 10).join("; ")) })}</div>` : "");

    bindCandidateSearch(trackId, opts);
    $$("#modalBody [data-toggle]").forEach(btn => btn.addEventListener("click", () => {
      const i = +btn.getAttribute("data-toggle");
      const box = btn.closest(".cand").querySelector(".preview");
      const full = list[i].preview || "";
      if (box.dataset.full) { box.textContent = full.split("\n").slice(0, 12).join("\n"); box.dataset.full = ""; btn.textContent = tr("展开全文"); }
      else { box.textContent = full; box.dataset.full = "1"; btn.textContent = tr("收起"); }
    }));
    $$("#modalBody [data-inst]").forEach(btn => btn.addEventListener("click", async () => {
      $$("#modalBody [data-use], #modalBody [data-inst]").forEach(b => b.disabled = true);
      btn.textContent = tr("处理中…");
      try {
        const r = await api("/api/track/flag", {
          method: "POST", body: JSON.stringify({ id: trackId, flag: "instrumental", value: true })
        });
        toast(r.message_code
          ? trApiItem({ code: r.message_code, params: r.message_params, message: r.message })
          : (trServer(r.message) || tr("已标记纯音乐")), "ok");
        if (isCurrentModalRequest(request)) hideModal();
        await MLD.cmd.run("settings.refreshData");
      } catch (e) {
        toast(tr("标记失败：{error}", { error: e.message }), "err");
        if (!isCurrentModalRequest(request)) return;
        $$("#modalBody [data-use], #modalBody [data-inst]").forEach(b => b.disabled = false);
        btn.textContent = tr("这是纯音乐");
      }
    }));
    $$("#modalBody [data-use]").forEach(btn => btn.addEventListener("click", async () => {
      const c = list[+btn.getAttribute("data-use")];
      if (!c) return toast(tr("候选已经失效，请重新检索"), "err");
      $$("#modalBody [data-use]").forEach(b => b.disabled = true);
      const oldText = btn.textContent;
      btn.textContent = tr("写入中…");
      try {
        const job = await startJob(api("/api/candidates/save", {
          method: "POST",
          body: JSON.stringify(withDryRun({
            track_id: trackId,
            choice: { source: c.source, id: c.id, title: c.title, artist: c.artist, score: c.final_score, text: c.text || "" },
          })),
        }), tr("写入歌词"));
        if (!isCurrentModalRequest(request)) return;
        if (job) hideModal();
        else {
          $$("#modalBody [data-use]").forEach(b => b.disabled = false);
          btn.textContent = oldText;
        }
      } catch (e) {
        toast(tr("写入失败：{error}", { error: e.message }), "err");
        if (!isCurrentModalRequest(request)) return;
        $$("#modalBody [data-use]").forEach(b => b.disabled = false);
        btn.textContent = oldText;
      }
    }));
  } catch (e) {
    if (!isCurrentModalRequest(request)) return;
    $("#modalBody").innerHTML = candidateSearchBar(t, q2) +
      `<div class="empty">${tr("检索失败：{error}", { error: esc(e.message) })}</div>`;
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
    if (!title && !artist) return toast(tr("先填一个歌名或歌手"), "err");
    openCandidates(trackId, { title, artist, album });
  };
  go.addEventListener("click", fire);
  ["mCName", "mCArtist", "mCAlbum"].forEach(id => {
    const el = $("#" + id);
    if (el) el.addEventListener("keydown", ev => { if (ev.key === "Enter") fire(); });
  });
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.ui = MLD.ui || {};
Object.assign(MLD.ui, { openCandidates });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr, trApiItem } = MLD.i18n;
const { $, $$ } = MLD.dom;
const { api, esc, toast } = MLD.core;
const { hideModal, isCurrentModalRequest, showModal } = MLD.ui;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

async function openEditor(trackId) {
  let d;
  try { d = await api("/api/lrc/edit?track_id=" + encodeURIComponent(trackId)); }
  catch (e) { return toast(tr("读取歌词失败：{error}", { error: e.message }), "err"); }
  const st = d.stats || {};
  const samples = (st.bad_samples || []).map((b, i) =>
    `<button class="chip" data-jump="${b.line}">${tr("第 {n} 行", { n: b.line })}</button>`).join("");
  // 记住这次弹窗的序号：保存是异步的，中途用户可能关掉或换成另一首歌的编辑框。
  const req = showModal(tr("编辑歌词"), d.track.name, `
    <div class="ed-meta">
      <span>${tr("编码：{enc}{convert}", { enc: `<b>${esc((d.lrc_info && d.lrc_info.encoding) || tr("无歌词"))}</b>`, convert: d.lrc_info && d.lrc_info.needs_convert ? tr(" · 建议保存为 UTF-8") : "" })}</span>
      <span>${tr("行数：{n}", { n: `<b id="edLines">${st.lines || 0}</b>` })}</span>
      <span>${tr("疑似乱码：{n} 行", { n: `<b style="color:${st.bad_lines ? "var(--amber)" : "var(--lime)"}">${st.bad_lines || 0}</b>` })}</span>
      <span class="muted" title="${esc(d.path || "")}">${esc((d.path || tr("（还没有歌词文件，保存即新建）")).split(/[\\/]/).pop())}</span>
    </div>
    ${samples ? `<div class="ed-bad">${tr("跳到乱码行：{chips}", { chips: samples })}</div>` : ""}
    <div class="ed-tools">
      <input id="edFind" placeholder="${tr("乱码原文（可只填那个字）")}">
      <input id="edRepl" placeholder="${tr("替换成")}">
      <button id="edAll">${tr("全部替换")}</button>
      <label class="chk"><input type="checkbox" id="edRegex"> ${tr("正则")}</label>
    </div>
    <textarea id="lrcText" class="lrc-edit" spellcheck="false" placeholder="${tr("每行格式：[00:12.34]歌词文本")}">${esc(d.text || "")}</textarea>
    <div class="ed-foot">
      <span class="muted" id="edStat">${tr("{lines} 行 / {chars} 字符", { lines: st.lines || 0, chars: (d.text || "").length })}</span>
      <span style="flex:1"></span>
      <button id="edReload">${tr("重新载入")}</button>
      <button id="edDry" class="ghost">${tr("仅预检")}</button>
      <button id="edSave" class="primary">${tr("保存歌词")}</button>
    </div>`);
  const ta = $("#lrcText");
  const stat = () => {
    const lines = ta.value.split("\n").length;
    $("#edStat").textContent = tr("{lines} 行 / {chars} 字符", { lines, chars: ta.value.length });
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
    toast(tr("已选中第 {n} 行", { n }), "ok");
  }));
  $("#edAll").addEventListener("click", () => {
    const find = $("#edFind").value;
    const repl = $("#edRepl").value;
    if (!find) return toast(tr("先填要替换的原文"), "err");
    let out, hits = 0;
    if ($("#edRegex").checked) {
      try {
        const re = new RegExp(find, "g");
        out = ta.value.replace(re, () => { hits++; return repl; });
      } catch (e) { return toast(tr("正则不合法：{error}", { error: e.message }), "err"); }
    } else {
      out = ta.value.split(find).join(repl);
      hits = ta.value.split(find).length - 1;
    }
    ta.value = out;
    stat();
    toast(hits ? tr("替换了 {n} 处", { n: hits }) : tr("没找到这段文字"), hits ? "ok" : "err");
  });
  $("#edReload").addEventListener("click", () => openEditor(trackId));
  $("#edDry").addEventListener("click", e => saveEditor(trackId, ta.value, true, req, e.currentTarget));
  $("#edSave").addEventListener("click", e => saveEditor(trackId, ta.value, false, req, e.currentTarget));
}

async function saveEditor(trackId, text, dryRun, req, btn) {
  // 重入保护：写盘+校验要几秒，双击「保存」会重复提交两次 /api/lrc/save；
  // 两个按钮一起禁用，任意一个在途时直接忽略后续点击。
  const btns = [$("#edDry"), $("#edSave")].filter(Boolean);
  if (btns.some(b => b.disabled) || (btn && btn.disabled)) return;
  btns.forEach(b => { b.disabled = true; });
  const reqId = req == null ? MLD.shared.modalRequestSeq : req;
  try {
    const r = await api("/api/lrc/save", { method: "POST", body: JSON.stringify({ id: trackId, text, dry_run: dryRun }) });
    // 保存结果文案优先按后端 message_code 本地化；旧后端没有码时回退中文查表。
    const savedMsg = trApiItem({ code: r.message_code, params: r.message_params, message: r.message });
    // 保存期间用户可能已经关掉这个编辑框、又打开了另一首歌：
    // 这时只如实提示这次保存的结果，绝不能替用户关掉新弹窗，也不按旧数据刷新界面。
    if (!isCurrentModalRequest(reqId)) {
      toast(savedMsg + (dryRun ? "" : tr("（{lines} 行 / {bytes} 字节，已转 UTF-8）", { lines: r.lines, bytes: r.bytes })), "ok");
      if (!dryRun && r.job && r.job.id) MLD.cmd.run("jobs.watch", r.job);
      return;
    }
    toast(savedMsg + (dryRun ? "" : tr("（{lines} 行 / {bytes} 字节，已转 UTF-8）", { lines: r.lines, bytes: r.bytes })), "ok");
    if (!dryRun) {
      hideModal();
      if (r.job && r.job.id) MLD.cmd.run("jobs.watch", r.job);
      await MLD.cmd.run("settings.refreshData");
    }
  } catch (e) { toast(tr("保存失败：{error}", { error: e.message }), "err"); }
  finally { btns.forEach(b => { b.disabled = false; }); }
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.ui = MLD.ui || {};
Object.assign(MLD.ui, { openEditor, saveEditor });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* 封面选择：本地图片压缩到 1200px JPEG，附带属性转义。 */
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
      if (!/^image\//.test(f.type)) return reject(new Error(tr("不是图片文件")));
      if (f.size > 20 * 1024 * 1024) return reject(new Error(tr("图片超过 20MB")));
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
      img.onerror = () => { URL.revokeObjectURL(url); reject(new Error(tr("图片解码失败"))); };
      img.src = url;
    });
    inp.click();
  });
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.ui = MLD.ui || {};
Object.assign(MLD.ui, { cssAttr, pickImageAsJPEG });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { mediaUrl, toast } = MLD.core;
const { pickImageAsJPEG } = MLD.ui;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

/* 单曲标签编辑里的封面块：只对「单首」出现，选图后压 JPEG 只嵌入这一首。
   HTML 生成与选择/恢复的绑定都在这里，保存时由 07b 取 pending 结果。 */
function metaCoverBlock(oneTrack) {
  if (!oneTrack) return "";
  return `
    <div class="me-cover">
      <img id="meCoverImg" src="${mediaUrl("/api/track/cover?track_id=" + encodeURIComponent(oneTrack.id))}" alt="" onerror="this.classList.add('empty')">
      <div class="me-cover-side">
        <b>${tr("封面")}</b>
        <span class="hint">${tr("当前这首歌的封面。选图后会压成 JPEG，只嵌入这一首，不动同专辑其他曲目。")}</span>
        <div class="me-cover-actions">
          <button class="ghost" id="meCoverPick">${tr("选择图片")}</button>
          <button class="ghost" id="meCoverReset" disabled>${tr("恢复原封面")}</button>
          <span class="muted" id="meCoverState">${tr("未更换")}</span>
        </div>
      </div>
    </div>`;
}

/* 绑定封面交互，返回一个读取器：保存时调用拿到 base64，未更换则为 null。 */
function wireMetaCover(oneTrack) {
  let pendingCover = null;
  if (!oneTrack) return () => null;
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
      coverState.textContent = tr("已选择新封面，写入后生效");
      coverReset.disabled = false;
    } catch (e) {
      toast(tr("读取图片失败：{error}", { error: e.message }), "err");
    }
  });
  coverReset.addEventListener("click", () => {
    pendingCover = null;
    coverImg.src = originalCover;
    coverImg.classList.remove("empty");
    coverState.textContent = tr("未更换");
    coverReset.disabled = true;
  });
  return () => pendingCover;
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.ui = MLD.ui || {};
Object.assign(MLD.ui, { metaCoverBlock, wireMetaCover });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { apiErrTexts, tr } = MLD.i18n;
const { $ } = MLD.dom;
const { api, esc, toast } = MLD.core;
const { loadLibrary } = MLD.library;
const { hideModal, showModal } = MLD.ui;
const { openEditor } = MLD.ui;
const { cssAttr } = MLD.ui;
const { metaCoverBlock, wireMetaCover } = MLD.ui;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

async function previewTrack(trackId) {
  try {
    const d = await api("/api/preview?track_id=" + encodeURIComponent(trackId));
    showModal(tr("歌词预览"), d.track.name, `<div class="hint">${tr("编码：{enc}{convert}", { enc: esc(d.lrc_info.encoding || tr("无歌词")), convert: d.lrc_info.needs_convert ? tr("（建议转 UTF-8）") : "" })}</div>
      <div class="preview" style="max-height:52vh">${esc(d.lrc || tr("（无歌词文件）"))}</div>
      ${S.viewer ? "" : `<div class="cand-foot"><button class="primary" id="pvEdit">${tr("编辑歌词")}</button></div>`}`);
    const editBtn = $("#pvEdit");
    if (editBtn) editBtn.addEventListener("click", () => openEditor(trackId));
  } catch (e) { toast(e.message, "err"); }
}

/* 标签编辑：只按每一首歌改，不提供“整张专辑一起改” */
function openTrackMetaEditor(t, preview) {
  if (!t || !t.id) return toast(tr("曲目不存在"), "err");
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
      <input class="me-title" data-tid="${esc(t.id)}" value="${esc(t.title || t.name || "")}" placeholder="${esc(p.suggest_title || tr("标题"))}">
      <input class="me-artist" data-tid="${esc(t.id)}" value="${esc(t.artist || "")}" placeholder="${tr("演唱者，可写 A / B")}">
      <input class="me-album" data-tid="${esc(t.id)}" value="${esc(pAlbum.name || t.album || t.album_name || "")}" placeholder="${tr("专辑名")}">
      <input class="me-album-artist" data-tid="${esc(t.id)}" value="${esc(pAlbum.artist || t.album_artist_tag || "")}" placeholder="${tr("专辑艺人")}">
      <input class="me-track" data-tid="${esc(t.id)}" value="${esc(p.suggest_no || t.track_no || "")}" placeholder="${tr("轨号")}">
    </div>`;
  }).join("");
  const summary = pv.matched
    ? tr("刮削结果：平台专辑「{album}」 / 艺人「{artist}」", { album: esc(pv.album && pv.album.name || ""), artist: esc(pv.album && pv.album.artist || "") })
    : tr("当前专辑还没有匹配平台专辑，下面是本地现有标签");
  const oneTrack = tracks.length === 1 ? tracks[0] : null;
  // 封面块与其交互在 07b3 里，加载晚于本段，运行时取用。
  const coverBlock = metaCoverBlock(oneTrack);
  // sub 由 showModal 用 textContent 写入，这里不能再 esc，否则 & ' 会显示成实体。
  showModal(tracks.length === 1 ? tr("编辑歌曲标签") : tr("确认刮削结果"), opts.sub || "", `
    <div class="ed-meta">
      <span>${summary}</span>
      <span>${tr("每首单独写入，不会整张专辑一起覆盖")}</span>
      <span>${tr("写入前留底、写后校验，不通过自动还原")}</span>
    </div>
    <p class="hint" style="margin:0 0 8px">${tr("只改这一首的标签和封面；专辑名/专辑艺人留空则保持原值。平台建议的曲名会显示在输入框的提示里，不会自动覆盖本地标题。")}</p>
    ${coverBlock}
    <div class="meta-head"><span>#</span><span>${tr("标题")}</span><span>${tr("演唱者")}</span><span>${tr("专辑名")}</span><span>${tr("专辑艺人")}</span><span>${tr("轨号")}</span></div>
    <div class="meta-tracks">${rows}</div>
    <div class="ed-foot">
      <span class="muted">${tr("只写有变化的字段，未改的曲目不会重写")}</span>
      <span style="flex:1"></span>
      <button class="ghost" id="meCancel">${tr("取消")}</button>
      <button class="primary" id="meSave">${tr("写入标签")}</button>
    </div>`);
  const getCover = wireMetaCover(oneTrack);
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
          ...(oneTrack && t.id === oneTrack.id && getCover() ? { cover_data: getCover() } : {}),
        };
      }).filter(Boolean),
    };
    const btn = $("#meSave");
    btn.disabled = true;
    btn.textContent = tr("写入中…");
    try {
      const r = await api("/api/album/meta/edit", { method: "POST", body: JSON.stringify(payload) });
      hideModal();
      await loadLibrary();
      MLD.cmd.run("tree.renderTree");
      MLD.cmd.run("main.render");
      const failed = (r.failed || []);
      toast(tr("已写入 {ok} 首{failed}", {
        ok: r.changed || 0,
        failed: failed.length ? tr("，{n} 首失败", { n: failed.length }) : "",
      }), failed.length ? "err" : "ok");
      if (failed.length) {
        MLD.cmd.run("ui.confirmDo", tr("部分曲目写入失败"), apiErrTexts(r, failed.length).map(x => `<div>${esc(x)}</div>`).join(""), tr("知道了"), () => {});
      }
    } catch (e) {
      btn.disabled = false;
      btn.textContent = tr("写入标签");
      toast(tr("写入失败：{error}", { error: e.message }), "err");
    }
  });
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.ui = MLD.ui || {};
Object.assign(MLD.ui, { openAlbumTagPreview, openMetaEditor, openTrackMetaEditor, previewTrack });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { api, toast } = MLD.core;
const { ensureAlbumTracks, loadLibrary } = MLD.library;
const { startJob, withDryRun } = MLD.actions;
const { openAlbumTagPreview } = MLD.ui;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;
/* 自动处理与标签刮削：确认建议、自动处理、标签预览/刮削 */
// 「待确认」徽标旁的一键确认：直接采用自动匹配留下的建议版本，
// 只写专辑映射（manual=true），不下载歌词、不写标签。
async function confirmAlbumSuggestion(al) {
  if (!al || al.state !== "review" || !al.suggest) return toast(tr("没有可确认的建议版本"), "err");
  if (!al.platform_id || !al.name_source) {
    return toast(tr("建议版本缺少平台信息，请点「手动选版本」重新选一次"), "err");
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
  } catch (e) {
    // 提交阶段失败：服务端确实没改成。
    return toast(tr("确认失败：{error}", { error: e.message || tr("请求失败") }), "err");
  }
  toast(tr("已确认匹配「{name}」", { name: al.suggest }));
  try {
    await loadLibrary();
    MLD.cmd.run("main.render");
  } catch (e) {
    // 已经写入成功，只是列表没刷新出来：不要报「确认失败」让人重复点。
    toast(tr("已确认匹配，但刷新列表失败，请刷新页面查看"), "warn");
  }
}

async function autoProcessAlbums(ids, label) {
  if (!ids.length) return toast(tr("请先勾选专辑"), "err");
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
    title: label || tr("自动处理（{n} 张专辑）", { n: ids.length }),
  });
  await startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }), label || tr("自动处理 {n} 张专辑", { n: ids.length }));
}

async function previewAlbumTags(albumId) {
  const found = (S.lib.albums || []).find(a => a.id === albumId);
  if (!found) return toast(tr("专辑不存在"), "err");
  // 首屏是骨架数据（不带 tracks），直接在卡片上点「刮削标签」会拿到空曲目表，
  // 提交后写入 0 首还不报错。预览前先按 album_id 补拉一次曲目。
  const al = (await ensureAlbumTracks(albumId)) || found;
  let d;
  try {
    d = await api("/api/album/tag/preview?album_id=" + encodeURIComponent(albumId));
  } catch (e) {
    return toast(tr("读取刮削结果失败：{error}", { error: e.message }), "err");
  }
  openAlbumTagPreview(al, d);
}

async function scrapeAlbumTags(ids) {
  if (!ids.length) return toast(tr("请先勾选专辑"), "err");
  // 单张专辑先展示刮削结果，用户确认/修改后再写；批量仍走原来的直接刮削。
  if (ids.length === 1) return previewAlbumTags(ids[0]);
  const label = tr("刮削标签与封面（{n} 张专辑）", { n: ids.length });
  // 必须走 withDryRun：勾了「仅预检不写入」时后端 tag_fix 默认仍会真写标签和封面。
  const body = withDryRun({
    local_fix: false, download: false, tag_fix: true, album_match: true,
    instrumental: false, fill_meta: true, album_ids: ids, title: label,
  });
  await startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }), label);
}

async function scrapeTrackTags(idOrIds) {
  const ids = Array.isArray(idOrIds) ? idOrIds : (idOrIds ? [idOrIds] : []);
  if (!ids.length) return;
  const label = tr("刮削标签与封面（{n} 首）", { n: ids.length });
  const body = withDryRun({
    local_fix: false, download: false, tag_fix: true, album_match: true,
    instrumental: false, fill_meta: true, ids, title: label,
  });
  await startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }), label);
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.actions。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { autoProcessAlbums, confirmAlbumSuggestion, previewAlbumTags, scrapeAlbumTags, scrapeTrackTags });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { esc } = MLD.core;
const { hasInfoIssue } = MLD.library;
const { trackActionButtons } = MLD.detail;
const { flagTrack, trackById } = MLD.actions;
const { inlineExport, inlineWrite } = MLD.actions;
const { fixTrackCode, renameAudioTrack } = MLD.actions;
const { scrapeTrackTags } = MLD.actions;
const { openCandidates } = MLD.ui;
const { openTrackMetaEditor, previewTrack } = MLD.ui;
const { openEditor } = MLD.ui;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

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
  return trackActionButtons(t, "data-ttool", { showAlbum: true });
}

/* 曲目行的动作按钮分发：统计页和目录页共用一份。
   以前两处各写一遍 14 个分支，新增动作只改一处就会在另一个视图里静默失效。 */
function handleTrackTool(act, id, el) {
  const t = S.tracks[id];
  if (act === "cand") return openCandidates(id);
  if (act === "fix") return fixTrackCode(id, el.getAttribute("data-code"));
  if (act === "renaudio") return renameAudioTrack(id);
  if (act === "inst") return flagTrack(id, "instrumental", !(t && t.manual && t.manual.instrumental));
  if (act === "perf") return flagTrack(id, "perfect", !(t && t.perfect));
  if (act === "tag") return scrapeTrackTags(id);
  if (act === "meta") return openTrackMetaEditor(t || trackById(id), null);
  if (act === "nb") return flagTrack(id, "notbilingual", true);
  if (act === "unnb") return flagTrack(id, "notbilingual", false);
  if (act === "inwrite") return inlineWrite(id);
  if (act === "inexport") return inlineExport(id);
  if (act === "preview") return previewTrack(id);
  if (act === "edit") return openEditor(id);
  if (act === "play") return MLD.cmd.run("ui.playTrack", id);
  if (act === "album" && t && t.album_id) return MLD.cmd.run("detail.openAlbum", t.album_id);
  return undefined;
}

/* 曲目行 HTML 与行内动作分发：统计页、目录页共用。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.library = MLD.library || {};
Object.assign(MLD.library, { handleTrackTool, statRowHtml });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $, $$ } = MLD.dom;
const { esc, STAT_PAGE_SIZE } = MLD.core;
const { statRows } = MLD.library;
const { handleTrackTool, statRowHtml } = MLD.library;
const { updateSelInfo } = MLD.main;
const { pageMeta, pagerHtml, setPager } = MLD.detail;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;
// tracksPending 由 02b3 定义、加载晚于本段：运行时取，避免加载时拿到 undefined。
const tracksPending = (el, rerender) => MLD.library.tracksPending(el, rerender);

const STAT_LABEL = { all: tr("全部曲目"), missing: tr("缺少歌词"), bad: tr("严重问题"), warn: tr("警告提醒"), ok: tr("正常") };

function renderTrackResults() {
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
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.library = MLD.library || {};
Object.assign(MLD.library, { renderTrackResults });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $, $$ } = MLD.dom;
const { esc, STAT_PAGE_SIZE } = MLD.core;
const { handleTrackTool, statRowHtml } = MLD.library;
const { albumOfTrack } = MLD.tree;
const { coreNormPath } = MLD.tree;
const { tracksInDir } = MLD.tree;
const { updateSelInfo } = MLD.main;
const { pageMeta, pagerHtml, setPager } = MLD.detail;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;
// tracksPending 由 02b3 定义、加载晚于本段：运行时取。
const tracksPending = (el, rerender) => MLD.library.tracksPending(el, rerender);

/* 目录视图的主视图：列出该目录（含子目录）下的曲目，共享 statRowHtml 的逐首操作 */
function renderDirTracks() {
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
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.library = MLD.library || {};
Object.assign(MLD.library, { renderDirTracks });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $, $$ } = MLD.dom;
const { esc, GRID_PAGE_SIZE, mediaUrl } = MLD.core;
const { renderDirTracks } = MLD.library;
const { updateSelInfo } = MLD.main;
const { renderMenu } = MLD.main;
const { albumCardActions } = MLD.main;
const { albumIssueTags, albumNameLine, albumStateTags } = MLD.main;
const { pageMeta, pagerHtml, setPager } = MLD.detail;
const { albumById, autoMatchAlbum } = MLD.actions;
const { verifyContent } = MLD.actions;
const { confirmAlbumSuggestion, scrapeAlbumTags } = MLD.actions;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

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
function refocusSearch(input) {
  const again = input || $("#gridSearch");
  if (!again) return;
  again.focus();
  const v = again.value;
  again.setSelectionRange(v.length, v.length);
}

/* 专辑网格、分页与视图内搜索。 */
// 分页器与详情页都要重绘网格；登记成命令把「网格 → 分页器」这条边也反转掉。
MLD.cmd.on("detail.renderGrid", renderGrid);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.detail = MLD.detail || {};
Object.assign(MLD.detail, { bindGridSearch, refocusSearch, renderGrid, viewAlbums });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { esc } = MLD.core;
const { renderTrackResults } = MLD.library;
const { renderDirTracks } = MLD.library;
const { updateSelInfo } = MLD.main;
const { renderMenu } = MLD.main;
const { renderGrid } = MLD.detail;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

/* 主视图：根据当前模式选择目录网格 / 类目结果 / 专辑详情。
   类目菜单在 04b2 里，加载晚于本段，统一走 renderMenu 运行时取。 */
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
  if (S.view === "detail" && S.currentAlbum) return MLD.cmd.run("detail.renderDetail");
  $("#mainView").onclick = null;
  return renderGrid();
}

function menuBtn(act, label, opts) {
  const o = opts || {};
  return `<button class="btn small ${o.primary ? "primary-ghost" : "ghost"}${o.extra ? " extra" : ""}" data-mact="${act}"${o.disabled ? " disabled" : ""}${o.title ? ` title="${esc(o.title)}"` : ""}>${label}</button>`;
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.main。 */
// 被多个动作段当「刷新入口」调用，登记成命令，调用方只依赖 MLD.cmd。
MLD.cmd.on("main.render", renderMain);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { menuBtn, renderMain });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { statRows } = MLD.library;
const { selectedTracksInDir } = MLD.tree;
const { tracksInDir } = MLD.tree;
const { menuBtn } = MLD.main;

/* 工具动作栏的三类视图：目录模式、统计曲目模式、专辑模式。
 * 只算「该显示哪些按钮」，不读写勾选状态；分发在 04d1-tool-actions（加载早于本段）。
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

function toolActionsDirHtml(nT) {
  // 目录模式固定显示目录专属工具，不随专辑模式的 view 变化。
  const rows = S.dirFilter ? tracksInDir(S.dirFilter).length : 0;
  // 快速修改标签只认右侧勾选的曲目，不再默认整夹全选。
  const chosen = S.dirFilter ? selectedTracksInDir(S.dirFilter).length : 0;
  return menuBtn("dir_edittags", tr("快速修改标签{state}", { state: chosen ? tr("（选中 {n} 首）", { n: chosen }) : tr("（先勾选曲目）") }), { primary: true, disabled: !chosen, title: tr("只对右侧勾选的曲目写专辑名 / 专辑艺人 / 演唱者标签，可选统一替换专辑封面；不走专辑匹配分组") })
    + menuBtn("sel_all", tr("全选（{n} 首）", { n: rows }), { disabled: !rows })
    + menuBtn("sel_none", tr("取消全选"), { disabled: !rows || !nT });
}

function toolActionsTracksHtml(kind, nT) {
  const rows = statRows(kind).length;
  const noneT = nT === 0;
  const tabName = { missing: tr("缺歌词"), bad: tr("严重"), warn: tr("警告"), ok: tr("正常"), info: tr("提醒") }[kind] || tr("曲目");
  const sufT = nT ? tr("（{n} 首）", { n: nT }) : "";
  let html = "";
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
  return html || `<span class="menu-empty">${tr("当前类目没有可用动作")}</span>`;
}

function toolActionsAlbumsHtml(sub, nA, rowCount) {
  const noneA = nA === 0;
  const sufA = nA ? tr("（{n} 张）", { n: nA }) : "";
  const sufRow = rowCount ? tr("（{n} 张）", { n: rowCount }) : "";
  let html = "";
  if (sub === "none") {
    html += menuBtn("album_match", tr("匹配所选") + sufA, { primary: true, disabled: noneA, title: tr("只建立平台专辑映射，不下载歌词；失败保持未匹配") })
      + menuBtn("album_download", tr("下载歌词") + sufA, { disabled: noneA, title: tr("直接启动后台任务：先匹配平台专辑（元数据），再按整张专辑补歌词/补时间轴") })
      + menuBtn("sel_all", tr("全选未匹配") + sufRow, { disabled: !rowCount })
      + menuBtn("sel_none", tr("取消全选"), { disabled: noneA });
  } else if (sub === "matched") {
    html += menuBtn("album_download", tr("下载歌词") + sufA, { primary: true, disabled: noneA, title: tr("直接启动后台任务：按整张专辑补缺/补时间轴；已有且差异不大的歌词保留") })
      + menuBtn("album_verify", tr("核对歌词") + sufA, { disabled: noneA, title: tr("只读核对，不改歌词") })
      + menuBtn("sel_all", tr("全选已匹配") + sufRow, { disabled: !rowCount })
      + menuBtn("sel_none", tr("取消全选"), { disabled: noneA });
  } else {
    html += menuBtn("album_download", tr("下载歌词") + sufA, { primary: true, disabled: noneA, title: tr("直接启动后台任务：未匹配先匹配平台专辑（元数据），已匹配按整张专辑补缺/补时间轴") })
      + menuBtn("album_plan", tr("整理所选") + sufA, { disabled: noneA, title: tr("直接启动完整自动整理，不再逐张弹计划窗") })
      + menuBtn("album_verify", tr("核对歌词") + sufA, { disabled: noneA, title: tr("只读核对，不改歌词") })
      + menuBtn("sel_all", tr("全选专辑") + sufRow, { disabled: !rowCount })
      + menuBtn("sel_none", tr("取消全选"), { disabled: noneA });
  }
  return html + menuBtn("album_tag", tr("刮削标签") + sufA, { disabled: noneA, title: tr("用平台专辑元数据写专辑/演唱者标签并嵌入封面；不改歌词") });
}

/* 工具动作栏三类视图（纯计算）。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { toolActionsAlbumsHtml, toolActionsDirHtml, toolActionsTracksHtml });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { statRows } = MLD.library;
const { tracksInDir } = MLD.tree;
const { toolActionsAlbumsHtml, toolActionsDirHtml, toolActionsTracksHtml } = MLD.main;
const { viewAlbums } = MLD.detail;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;
/* 工具动作栏分发与当前列表全选；三类视图的按钮文案在 04d1a-tool-views（加载晚于本段）。 */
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
  if (S.sideTab === "dir") {
    box.innerHTML = toolActionsDirHtml(nT);
    return;
  }
  if (S.view === "tracks" && S.statKind) {
    box.innerHTML = toolActionsTracksHtml(S.statKind, nT);
    return;
  }
  if (S.view === "detail") {
    box.innerHTML = "";
    box.classList.add("hidden");
    if (body) body.classList.add("hidden");
    return;
  }
  const rowCount = viewAlbums().length;
  box.innerHTML = toolActionsAlbumsHtml(S.filter || "all", nA, rowCount);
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
  MLD.cmd.run("tree.renderTree");
  MLD.cmd.run("main.render");
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.main。 */

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("main.renderToolActions", renderToolActions);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { renderToolActions, selectCurrentList });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { toast } = MLD.core;
const { openDirTagsEditor } = MLD.tree;
const { albumUiState } = MLD.main;
const { flagTrack, trackById } = MLD.actions;
const { inlineExport, inlineWrite } = MLD.actions;
const { autoMatchAlbum, downloadAlbumFlow } = MLD.actions;
const { fixAlbum, fixTrackCode, renameAudioTrack } = MLD.actions;
const { verifyContent } = MLD.actions;
const { confirmAlbumSuggestion, scrapeAlbumTags, scrapeTrackTags } = MLD.actions;
const { unmatchAlbum } = MLD.actions;
const { openCandidates } = MLD.ui;
const { openTrackMetaEditor, previewTrack } = MLD.ui;
const { openEditor } = MLD.ui;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

/* 专辑详情页的两块逻辑：整张动作计划、按钮点击分派。
   详情页渲染与页脚绑定在 05 里，本段加载在其后。 */

function albumDetailPlan(al) {
  const ui = albumUiState(al);
  let primary, secondary;
  if (!ui.matched) {
    primary = { act: "autoresolve", label: tr("匹配专辑"), title: tr("只建立平台专辑映射，不下载歌词") };
    // 未匹配也保留下载入口：先选平台专辑（元数据），再进入歌词预览。
    secondary = { act: "dlalbum", label: tr("下载歌词"), title: tr("先选平台专辑（元数据），再进入歌词预览；确认后才写盘") };
  } else {
    primary = {
      act: "dlalbum",
      label: ui.missing ? tr("下载歌词（补缺 {n} 首）", { n: ui.missing }) : tr("下载歌词"),
      title: tr("按整张专辑生成补缺与差异预览；已有且差异不大的歌词默认保留，确认后才写盘"),
    };
    secondary = { act: "verifyalbum", label: tr("核对歌词"), title: tr("只读核对，不改文件") };
  }
  const more = [];
  const seen = new Set([primary.act, secondary && secondary.act].filter(Boolean));
  const add = (act, label, title, disabled) => {
    if (seen.has(act)) return;
    seen.add(act);
    more.push({ act, label, title, disabled: !!disabled });
  };
  add("versions", tr("手动选版本"), tr("从平台候选挑一个版本，只建立映射；要下载再点「下载歌词」"));
  add("tagalbum", tr("刮削标签与封面"), tr("先读取平台结果，逐首确认/修改后再写入；不改歌词"));
  add("editalbumtags", tr("整张改标签"), tr("把这张专辑的所有曲目一起改专辑名、专辑艺人、演唱者与封面；标题和轨号不动"));
  if (ui.fixable) add("fixalbum", tr("修复本专辑（{n} 首）", { n: ui.fixable }), tr("只做本地确定性修复"));
  add("verifyalbum", tr("核对歌词"), tr("只读核对，不改文件"));
  if (ui.matched) add("redownloadalbum", tr("强制重新下载"), tr("覆盖整张专辑的非锁定歌词；先在预览里确认"), false);
  if (ui.matched) add("unmatchalbum", tr("取消匹配"), tr("清除平台匹配，恢复为未匹配；不动音频标签和歌词"));
  return { primary, secondary, more };
}

/* 详情页所有 data-act 的分派；专辑级动作用 al，曲目级动作读按钮上的 data-track。 */
function handleDetailAction(al, act, btn) {
  if (act === "back") {
    S.view = "albums"; S.currentAlbum = null; S.selTracks.clear(); S.filter = "all"; S.statKind = null;
    MLD.cmd.run("main.render");
  }
  else if (act === "dlalbum") MLD.cmd.run("main.openAlbumPlan", [al.id], false, "download");
  else if (act === "redownloadalbum") downloadAlbumFlow(al.id, { forceAll: true });
  else if (act === "autoresolve") autoMatchAlbum(al);
  else if (act === "confirmalbum") confirmAlbumSuggestion(al);
  else if (act === "versions") MLD.cmd.run("actions.openVersions", al.id, { matchOnly: true });
  else if (act === "unmatchalbum") unmatchAlbum(al);
  else if (act === "fixalbum") fixAlbum(al);
  else if (act === "tagalbum") scrapeAlbumTags([al.id]);
  else if (act === "editalbumtags") {
    // 整张改标签：把这张专辑的曲目直接交给批量编辑器，不改用户当前的勾选。
    const dir = al.dir || al.path || "";
    if (!dir) toast(tr("这张专辑没有目录路径，无法整张改标签"), "err");
    else openDirTagsEditor(dir, (al.tracks || []).map(t => S.tracks[t.id] || t));
  }
  else if (act === "verifyalbum") verifyContent([al.id]);
  else if (act === "cand") openCandidates(btn.getAttribute("data-track"));
  else if (act === "preview") previewTrack(btn.getAttribute("data-track"));
  else if (act === "edit") openEditor(btn.getAttribute("data-track"));
  else if (act === "play") MLD.cmd.run("ui.playTrack", btn.getAttribute("data-track"));
  else if (act === "fix") fixTrackCode(btn.getAttribute("data-track"), btn.getAttribute("data-code"));
  else if (act === "inwrite") inlineWrite(btn.getAttribute("data-track"));
  else if (act === "inexport") inlineExport(btn.getAttribute("data-track"));
  else if (act === "inst" || act === "uninst") {
    const id = btn.getAttribute("data-track"), current = trackById(id);
    flagTrack(id, "instrumental", act === "uninst" ? false : !(current && current.manual && current.manual.instrumental));
  } else if (act === "perf" || act === "unperf") {
    const id = btn.getAttribute("data-track"), current = trackById(id);
    flagTrack(id, "perfect", act === "unperf" ? false : !(current && current.perfect));
  }
  else if (act === "nb") flagTrack(btn.getAttribute("data-track"), "notbilingual", true);
  else if (act === "unnb") flagTrack(btn.getAttribute("data-track"), "notbilingual", false);
  else if (act === "tag") scrapeTrackTags(btn.getAttribute("data-track"));
  else if (act === "renaudio") renameAudioTrack(btn.getAttribute("data-track"));
  else if (act === "meta") openTrackMetaEditor(trackById(btn.getAttribute("data-track")), null);
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.detail = MLD.detail || {};
Object.assign(MLD.detail, { albumDetailPlan, handleDetailAction });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $, $$ } = MLD.dom;
const { esc, mediaUrl } = MLD.core;
const { ensureAlbumTracks } = MLD.library;
const { updateSelInfo } = MLD.main;
const { renderMenu } = MLD.main;
const { albumStateTags } = MLD.main;
const { renderGrid } = MLD.detail;
const { albumDetailPlan, handleDetailAction } = MLD.detail;
const { setPager } = MLD.detail;
const { albumTrackCardHtml } = MLD.detail;
const { hideModal, showModal } = MLD.ui;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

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
  if (b) b.textContent = open ? tr("收起设置") : tr("更多设置");
}

async function openAlbum(id) {
  S.currentAlbum = id;
  S.view = "detail";
  S.filter = "all";
  S.statKind = null;
  if (isNarrow()) setSidebar(false);
  renderMenu();
  // 曲目明细不在首屏下发：先画专辑头，补拉曲目后再画曲目列表。
  S.detailLoading = true;
  renderDetail();
  await ensureAlbumTracks(id);
  // 补拉期间用户可能已切回网格或打开了另一张专辑：此时不能再画这张旧视图，
  // 也不能把新专辑的 detailLoading 提前清掉。
  if (S.view !== "detail" || S.currentAlbum !== id) return;
  S.detailLoading = false;
  renderDetail();
}

/* 详情页渲染：头信息、整张动作按钮、曲目列表与按钮绑定。
   动作计划与分派在 05a0 里，加载晚于本段，统一走 MLD.detail 运行时取。 */
function renderDetail() {
  setPager("");
  const al = (S.lib.albums || []).find(a => a.id === S.currentAlbum);
  if (!al) { S.view = "albums"; return renderGrid(); }
  $("#mainView").innerHTML = `
    <div class="detail-head">
      ${al.cover ? `<img src="${mediaUrl(al.cover)}" onerror="this.style.display='none'">` : ""}
      <div>
        <h2>${esc(al.name)} ${albumStateTags(al)}</h2>
        <p>${esc(al.artist)} · ${tr("{n} 首", { n: al.stats.tracks })}${(al.discs || 0) > 1 ? tr(" · {n} 碟（已合并不拆分）", { n: al.discs }) : ""} · ${tr("{n} 首缺歌词 · {issues} 处问题", { n: al.stats.missing, issues: al.stats.issues })}</p>
        ${(al.songs_total || 0) > 0 && al.stats.tracks > al.songs_total ? `<p style="font-size:12px;color:var(--amber);margin:2px 0 0">${tr("提醒：本地 {local} 首，平台专辑 {platform} 首；多出的 {extra} 首没有平台槽位，不会按歌名换源。", { local: al.stats.tracks, platform: al.songs_total, extra: al.stats.tracks - al.songs_total })}</p>` : ""}
        ${al.name_source ? `<p class="muted" style="font-size:12px">${tr("专辑名来源：{source}", { source: esc(al.name_source) })}${al.platform_id ? " · id " + esc(al.platform_id) : ""}${al.year ? " · " + al.year : ""}${al.dir_name && al.dir_name !== al.name ? tr("｜文件夹名：{name}", { name: esc(al.dir_name) }) : ""}</p>` : ""}
        <p class="muted" style="font-size:12px">${esc(al.dir || al.path || "")}</p>
      </div>
      <div class="spacer"></div>
      <div class="detail-actions-wrap">
        <button class="btn small ghost" data-act="back">${tr("← 返回专辑")}</button>
        ${(() => {
          const plan = albumDetailPlan(al);
          const all = [plan.primary, plan.secondary, ...plan.more].filter(Boolean);
          return `<div class="row-actions">${all.map((x, i) =>
            `<button class="btn small ${i === 0 ? "primary" : "ghost"}" data-act="${x.act}"${x.disabled ? " disabled" : ""}${x.title ? ` title="${esc(x.title)}"` : ""}>${x.label}</button>`).join("")}</div>`;
        })()}
      </div>
    </div>
    <div class="stat-list album-track-list">
      ${S.detailLoading ? `<div class="empty">${tr("正在读取曲目…")}</div>` : (al.tracks || []).map(t => albumTrackCardHtml(t, al)).join("")}
    </div>`;
  $$("#mainView [data-act]").forEach(b => b.addEventListener("click", () => {
    handleDetailAction(al, b.getAttribute("data-act"), b);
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
      <button class="btn small ghost" data-cfm="no">${tr("取消")}</button>
      <button class="btn small primary" data-cfm="yes">${esc(okText || tr("确定"))}</button>
    </div>`);
  $$("#modalBody [data-cfm]").forEach(b => b.addEventListener("click", () => {
    const yes = b.getAttribute("data-cfm") === "yes";
    hideModal();
    if (yes) onOk();
  }));
}

/* 专辑详情页、手机端布局与确认框。 */

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("detail.openAlbum", openAlbum);

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("detail.renderDetail", renderDetail);

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("ui.confirmDo", confirmDo);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.detail = MLD.detail || {};
MLD.ui = MLD.ui || {};
Object.assign(MLD.detail, { isNarrow, openAlbum, renderDetail, setMoreTools, setSidebar });
Object.assign(MLD.ui, { confirmDo });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr, trApi } = MLD.i18n;
const { api, toast } = MLD.core;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

/* 试听加载失败时，除了浏览器的 error 事件，还要区分「文件不在」与「无权限」：
   1) 带 Range 的 GET 拿后端错误 JSON（HEAD 没有 body，只能看到 HTTP 404）；
   2) 拉 /api/diag/audio 把 stat / ACL / uid / mode 一起摊开。
   失败路径本身不再抛错：诊断接口失败时只显示主提示。 */
async function reportAudioError(audio, trackId) {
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
      detail = trApi(d) || ("HTTP " + res.status);
    }
  } catch (e) { detail = tr("连不上音频服务"); }
  // 同时拉诊断接口，把 stat/ACL/权限错误码一起显示，直接区分「文件不在」和「无权限」。
  let diag = "";
  try {
    const dr = await api("/api/diag/audio?track=" + encodeURIComponent(trackId));
    const bits = [];
    if (dr.stat_error) bits.push(tr("stat失败:{error}", { error: dr.stat_error }));
    if (dr.stat_ok) bits.push(tr("stat成功 size={size}", { size: dr.size }));
    if (dr.safe_inside === false) bits.push(tr("不在音乐目录"));
    if (dr.acl_allows === false) bits.push(tr("用户ACL拒绝"));
    // stat 能过但 open 报 permission denied 时，几乎都是应用账号（musiclibdoc）
    // 不是文件属主、且文件没有 others/group 读权限。把两边 uid 和权限位带出来，
    // 一眼就能判断该去飞牛授权还是改文件权限。
    if (dr.process_uid >= 0) bits.push(tr("进程uid={uid}:{gid}", { uid: dr.process_uid, gid: dr.process_gid }));
    if (dr.file_uid >= 0) bits.push(tr("文件uid={uid}:{gid} mode={mode}", { uid: dr.file_uid, gid: dr.file_gid, mode: dr.file_mode || "-" }));
    if (dr.open_error) bits.push(tr("open失败:{error}", { error: dr.open_error }));
    if (dr.step) bits.push(tr("阶段:{step}", { step: dr.step }));
    if (dr.name) bits.push(tr("文件:{name}", { name: dr.name }));
    diag = bits.join("; ");
  } catch (e) { /* 诊断失败不影响主提示 */ }
  toast(tr("试听加载失败：{detail}{diag}", {
    detail: detail || tr("浏览器无法解码该音频，或应用账号读不到文件"),
    diag: diag ? tr("\n诊断：{diag}", { diag }) : "",
  }), "err");
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.ui = MLD.ui || {};
Object.assign(MLD.ui, { reportAudioError });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { api } = MLD.core;
const { applyLiveResolveItems, renderMainKeepScroll } = MLD.actions;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

function fmtTimeCS(sec) {
  const cs = Math.max(0, Math.round((Number(sec) || 0) * 100));
  return String(Math.floor(cs / 6000)).padStart(2, "0") + ":" +
    String(Math.floor(cs / 100) % 60).padStart(2, "0") + "." + String(cs % 100).padStart(2, "0");
}

function offsetLabel(ms) {
  const value = (Number(ms) || 0) / 1000;
  return (value > 0 ? "+" : "") + tr("{n} 秒", { n: value.toFixed(1) });
}

/* ---------------- 任务面板 ---------------- */
const JOB_FINAL = ["done", "error", "cancelled"];

// jobPct 已下沉到 01-core（任务列表/详情/气泡三段都要它，留在本段会连成环）。

// 关闭按钮的可见性只看当前显示的任务：正在跑时藏起来（避免把进度条关掉后再也
// 找不到入口），排队/已结束时显示。以前每次 watchJob 都无条件隐藏、finish 又
// 无条件显示，多个任务并发时按钮会来回闪，而且旧任务还在跑时用户关不掉任务条。
function syncJobClose() {
  const el = $("#jobClose");
  if (!el || !el.style) return;
  const busy = !!(S.job && (S.job.status === "running" || S.job.status === "cancelling"));
  el.style.display = busy ? "none" : "";
}

/* 全局任务轮询：所有跟随者共用一次 /api/jobs。
   以前每个 watcher 各起一个 1 秒定时器并各自重绘任务列表：扫描 + 全自动并发时
   每秒要发 2 次 /api/jobs（后端每次都要快照全部任务与日志），任务列表 DOM 每秒
   被整体重写 2 次。现在只保留一个定时器，一次请求分发给所有 watcher。 */
let _jobPollTimer = null;
let _jobPollBusy = false;

function liveWatchers() {
  return (S.jobWatchers || []).filter(w => !w.done);
}

function ensureJobPoller() {
  if (_jobPollTimer) return;
  if (!MLD.cmd.run("jobs.liveWatchers").length) return;
  _jobPollTimer = setInterval(pollWatchersOnce, 1000);
  S.pollTimer = _jobPollTimer;
  pollWatchersOnce();
}

function stopJobPollerIfIdle() {
  if (MLD.cmd.run("jobs.liveWatchers").length) return;
  if (_jobPollTimer) {
    clearInterval(_jobPollTimer);
    _jobPollTimer = null;
    S.pollTimer = null;
  }
}

async function pollWatchersOnce() {
  if (_jobPollBusy) return;
  _jobPollBusy = true;
  try {
    const live = MLD.cmd.run("jobs.liveWatchers");
    if (!live.length) return;
    let d = null;
    try { d = await api("/api/jobs"); } catch (e) { d = null; }
    if (d) MLD.cmd.run("jobs.renderJobList", d.running, d.queued);
    if (d) {
      S.scanBusyRemote = !!d.scan_busy;
      MLD.cmd.run("jobs.syncScanBusy");
    }
    const running = (d && d.running) || [];
    const queued = (d && d.queued) || [];
    for (const w of live) {
      if (w.done) continue;
      let j = running.find(x => x.id === w.id) || queued.find(x => x.id === w.id) || null;
      if (!j) {
        // 不在运行/排队列表里：任务可能已经结束被摘掉，单独取一次终态与 summary。
        try {
          j = await api("/api/job?id=" + encodeURIComponent(w.id));
        } catch (e) {
          j = null;
        }
      }
      if (j) {
        w.fails = 0;
        await MLD.jobs.applyWatcherJob(w, j);
        continue;
      }
      // 两条请求都拿不到：连续失败到 5 次就以错误终态收尾，别让调用方永远等。
      w.fails++;
      if (w.fails >= 5) MLD.cmd.run("jobs.finishWatcherWithError", w);
    }
  } finally {
    _jobPollBusy = false;
    stopJobPollerIfIdle();
  }
}

async function applyWatcherJob(w, j) {
  if (w.done || !j) return;
  w.last = j;
  if (w.id === S.jobId) MLD.cmd.run("jobs.renderJob", j);
  // 匹配过程中静默更新当前列表：只改动已命中的专辑卡片，不弹提示、不整库拉取。
  if (w.kind === "resolve") {
    const liveChanged = applyLiveResolveItems(j, w);
    if (liveChanged && (S.view === "albums" || S.view === "detail")) renderMainKeepScroll();
  }
  if (JOB_FINAL.includes(j.status)) await MLD.cmd.run("jobs.finishWatcher", w, j);
}

/* 任务轮询：列表、定时器、跟随者分发。扫描槽位在 08-jobs2 里，本段加载在其后。 */

// 任务族内部互相调用，登记成命令后各自只依赖 MLD.cmd。
MLD.cmd.on("jobs.liveWatchers", liveWatchers);
MLD.cmd.on("jobs.ensureJobPoller", ensureJobPoller);
MLD.cmd.on("jobs.syncJobClose", syncJobClose);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.jobs = MLD.jobs || {};
Object.assign(MLD.jobs, { JOB_FINAL, applyWatcherJob, ensureJobPoller, fmtTimeCS, liveWatchers, offsetLabel, syncJobClose });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { esc } = MLD.core;
const { fmtTimeCS, offsetLabel } = MLD.jobs;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

/* 一句歌词可能带译文（后端把同一时间轴的中文/英文合并成一条，用 \n 分隔）
   inter：主句 + 译文小字两行；merge：拼成一行；std：不合并，原样一句一行 */
function lyricHtml(text, mode) {
  const parts = String(text || "♪").split("\n").map(s => s.trim()).filter(Boolean);
  if (!parts.length) return "♪";
  if (mode === "merge") return esc(parts.join(" / "));
  if (mode === "std") return esc(parts.join(" "));
  return esc(parts[0]) + parts.slice(1).map(s => `<span class="lxt">${esc(s)}</span>`).join("");
}

/* 偏移工具条：只在有带时间轴歌词时出现；保存按钮初始禁用，
   实际可用状态由 07c 的 applyOffset 负责刷新。 */
function offsetToolsHtml(savedOffset) {
  return '<div class="offset-tools">' +
    "<span>" + tr("整体偏移") + "</span>" +
    '<button class="mini" data-offset="-500">' + tr("-0.5 秒") + "</button>" +
    '<button class="mini" data-offset="-100">' + tr("-0.1 秒") + "</button>" +
    '<output id="plOffsetValue">' + offsetLabel(savedOffset) + "</output>" +
    '<button class="mini" data-offset="100">' + tr("+0.1 秒") + "</button>" +
    '<button class="mini" data-offset="500">' + tr("+0.5 秒") + "</button>" +
    '<button class="mini" id="plOffsetReset">' + tr("归零") + "</button>" +
    '<span style="flex:1"></span>' +
    '<button class="mini primary" id="plOffsetSave" disabled>' + tr("保存偏移") + "</button>" +
    '<span class="offset-hint">' + tr("正数让歌词更晚，负数让歌词更早；调整立即用于本页试听，保存后才写入 LRC 的 [offset:]。") + "</span>" +
  "</div>";
}

/* 歌词行：每行带 data-i / data-t，供点击跳转与 timeupdate 逐句高亮使用。 */
function lyricRowsHtml(lines, mode) {
  return lines.map((l, i) =>
    '<div class="lyric-line" data-i="' + i + '" data-t="' + l.t + '">' +
      '<span class="lt">' + esc(fmtTimeCS(l.t)) + '</span><span class="lx">' + lyricHtml(l.text, mode) + "</span>" +
    "</div>").join("");
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.ui = MLD.ui || {};
Object.assign(MLD.ui, { lyricHtml, lyricRowsHtml, offsetToolsHtml });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr, trApiItem } = MLD.i18n;
const { $, $$ } = MLD.dom;
const { api, apiUrl, esc, mediaUrl, toast } = MLD.core;
const { showModal } = MLD.ui;
const { lyricRowsHtml, offsetToolsHtml } = MLD.ui;
const { reportAudioError } = MLD.ui;
const { fmtTimeCS, offsetLabel } = MLD.jobs;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

/* 试听 + 歌词联动：点歌词行可跳到对应时间，逐句核对对不对。
   歌词行与偏移工具条在 07c1 里生成，加载失败诊断在 07c2 里，均为运行时取用。 */
async function playTrack(trackId) {
  let d;
  try { d = await api("/api/lyrics?track=" + encodeURIComponent(trackId)); }
  catch (e) { return toast(tr("读取歌词失败：{error}", { error: e.message }), "err"); }
  const mode = S.bi || "inter";
  // 标准：原样每句一行；交错/合并：同一时间轴的中英两句并成一条
  const lines = (mode === "std" ? (d.plain || d.lines) : d.lines) || [];
  const BI_LABEL = { inter: tr("交错"), merge: tr("合并"), std: tr("标准") };
  let savedOffset = parseInt((d.meta || {}).offset, 10) || 0;
  let previewOffset = savedOffset;
  let baseTimes = lines.map(l => Number(l.t) || 0);
  const offsetTools = lines.length ? offsetToolsHtml(savedOffset) : "";
  const lyricList = lines.length ? lyricRowsHtml(lines, mode)
    : '<div class="empty">' + tr("这首歌没有可联动的歌词") + (d.raw ? tr("，只有文本预览") : "") + "</div>";
  const body = `
    <div class="player">
      <audio id="plAudio" controls preload="metadata" src="${mediaUrl(apiUrl("/api/audio") + "?track=" + encodeURIComponent(trackId))}"></audio>
      <div class="player-meta">
        <span>${esc(d.encoding || tr("无歌词"))}</span>
        <span>${lines.length ? tr("{n} 句带时间轴", { n: lines.length }) : tr("没有时间轴")}</span>
        ${d.bilingual ? "<span>" + tr("中英对照 · {mode}", { mode: BI_LABEL[mode] || tr("交错") }) + "</span>" : ""}
        ${d.play && d.play.fix ? '<span class="badge">' + tr("已修复封面元数据（原文件 Chrome 打不开）") + "</span>" : ""}
        ${d.play && d.play.dsd && d.play.ffmpeg_missing ? '<span class="badge">' + tr("服务器缺少 ffmpeg，DSD 无法试听") + "</span>" : ""}
        ${d.play && d.play.transcode ? '<span class="badge">' + tr("已转码试听（{rate} Hz / {bits} bit → 48k/16bit）", { rate: esc(String(d.play.sample_rate || "?")), bits: esc(String(d.play.bits || "?")) }) + "</span>" : ""}
        <span class="muted">${tr("点任意一句跳到该时间，边听边核对")}</span>
      </div>
      ${offsetTools}
      <div class="lyric-list" id="plList">
        ${lyricList}
      </div>
      ${lines.length ? "" : '<div class="preview" style="max-height:30vh">' + esc(d.raw || tr("（无歌词文件）")) + "</div>"}
    </div>`;
  showModal(tr("试听核对"), d.track || "", body);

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
        const r = await api("/api/lrc/offset", { method: "POST", body: JSON.stringify({ id: trackId, offset_ms: previewOffset }) });
        savedOffset = previewOffset;
        baseTimes = lines.map(l => l.t);
        savingOffset = false;
        applyOffset();
        // 后端 message 之前没人读：这里按 message_code 本地化，旧后端回退中文查表。
        toast(trApiItem({ code: r.message_code, params: r.message_params, message: r.message }), "ok");
        MLD.cmd.run("settings.refreshData").catch(() => {});
      } catch (e) {
        savingOffset = false;
        applyOffset();
        toast(tr("保存偏移失败：{error}", { error: e.message }), "err");
      }
    });
  }
  audio.addEventListener("error", () => { reportAudioError(audio, trackId); });
  S.player = audio;
  // 「试听核对」按钮本身是用户手势，打开后直接起播；浏览器若拦截自动播放则静默忽略。
  audio.play().catch(() => {});
}

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("ui.playTrack", playTrack);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.ui = MLD.ui || {};
Object.assign(MLD.ui, { playTrack });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { api } = MLD.core;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

/* 扫描槽位：扫描/全自动按钮的锁定与跨客户端占用探测。
   与任务轮询分开：轮询只关心跟随者的进度，槽位只在按钮可用性上体现。 */
function setScanBusy(on, label) {
  const scan = $("#btnScan"), auto = $("#btnAuto");
  if (scan) {
    scan.disabled = !!on;
    scan.textContent = on ? (label || tr("扫描中…")) : tr("扫描音乐库");
  }
  if (auto) auto.disabled = !!on;
}

// 扫描/全自动按钮的锁定状态由所有正在被跟随的任务共同决定。
// 以前只看全局 S.jobKind：扫描中点一次候选检索，扫描完成后按钮会永久卡在禁用态。
// 这些任务类型都占用后端的扫描槽位（ScanJobBusy），只要有一个在跑，再点扫描
// 只会拿到 409，所以按钮必须一起锁住。download / cue_tag 也在 NewJob 里置了
// HoldsScanSlot（下载要独占扫描槽位），漏加就会出现「按钮能点、后端 409」。
const SCAN_SLOT_KINDS = ["scan", "auto", "watchscan", "fix", "organize", "cue", "cue_tag", "download"];
function syncScanBusy() {
  // 本地跟随的任务 + 后端全局槽位占用：另一台设备/另一个浏览器启动扫描或下载时，
  // 本页面没有对应的 watcher，只看本地会把按钮放出来，点下去就是 409。
  const local = (S.jobWatchers || []).filter(w => !w.done &&
    SCAN_SLOT_KINDS.includes(w.kind));
  const scanning = local.some(w => w.kind === "scan" || w.kind === "auto" || w.kind === "watchscan");
  // 占槽位的也可能是下载/整理，此时显示「任务进行中」，不要谎称正在扫描。
  setScanBusy(local.length > 0 || !!S.scanBusyRemote, scanning ? tr("扫描中…") : tr("任务进行中…"));
}

/* 跨客户端扫描槽位探测：本页面没有跟随任何任务时，1 秒轮询是停的，看不到别的
   浏览器/设备启动的扫描或下载。这里低频读后端全局 scan_busy，只更新按钮可用性，
   不渲染别人的任务（它们的日志/进度不属于当前页面）。 */
let _scanBusyTimer = null;
function ensureScanBusyPoll() {
  if (_scanBusyTimer) return;
  _scanBusyTimer = setInterval(async () => {
    if (document.hidden || MLD.cmd.run("jobs.liveWatchers").length) return; // 本地任务由 1 秒轮询顺带更新
    try {
      const d = await api("/api/jobs");
      const next = !!(d && d.scan_busy);
      if (next !== !!S.scanBusyRemote) {
        S.scanBusyRemote = next;
        MLD.cmd.run("jobs.syncScanBusy");
      }
    } catch (e) { /* 网络抖动忽略，下次再试 */ }
  }, 4000);
}

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("jobs.syncScanBusy", syncScanBusy);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.jobs = MLD.jobs || {};
Object.assign(MLD.jobs, { SCAN_SLOT_KINDS, ensureScanBusyPoll, setScanBusy, syncScanBusy });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { API_BASE, esc } = MLD.core;
const { tr, trAction, trApiItem, trFixDetails, trJobResult, trServer } = MLD.i18n;

/* 任务结果汇总：把 job.summary 翻成「一行统计 + 明细表 + 折叠块」的 HTML。
 * 纯计算，不读 DOM；由 08a-job-detail 的 renderJob 决定是否显示。
 * 本段源码是 ES module（首个试点）：构建时由 build_web.py 自动包回 IIFE。
 */
function jobResultHtml(j, finished) {
  const sum = j.summary || {};
  const bits = [];
  if (j.kind === "scan" || sum.reused != null) {
    if (sum.reused != null) bits.push(tr("复用 {n}", { n: sum.reused }));
    if (sum.checked != null) bits.push(tr("重检 {n}", { n: sum.checked }));
    if (sum.added != null) bits.push(tr("新增 {n}", { n: sum.added }));
    if (sum.removed) bits.push(tr("移除 {n}", { n: sum.removed }));
    if (sum.instrumental) bits.push(tr("纯音乐 {n}", { n: sum.instrumental }));
    if (sum.cover_failed) bits.push(tr("封面落盘失败 {n}", { n: sum.cover_failed }));
    if (sum.skipped_count) bits.push(tr("目录读取失败 {n}", { n: sum.skipped_count }));
    if (sum.full) bits.push(tr("全量模式"));
  }
  if (j.kind === "verify") {
    const thisRun = sum.this_run != null ? sum.this_run :
      ((sum.ok || 0) + (sum.warn || 0) + (sum.wrong || 0) + (sum.unknown || 0));
    if (thisRun) bits.push(tr("本次比对 {n}", { n: thisRun }));
    if (sum.ok) bits.push(tr("相似 {n}", { n: sum.ok }));
    if (sum.warn) bits.push(tr("偏低 {n}", { n: sum.warn }));
    if (sum.wrong) bits.push(tr("疑似错配 {n}", { n: sum.wrong }));
    if (sum.unknown) bits.push(tr("未核对 {n}", { n: sum.unknown }));
    // skipped 在 verify 里是「沿用上次」的数量（number），在其它任务里是明细数组。
    // 同一字段两种语义，渲染必须按类型分支；新任务请下发 skipped_count /
    // skipped_items，这里优先读新键，旧任务按类型兜底。
    const skippedCount = sum.skipped_count != null ? Number(sum.skipped_count) :
      (typeof sum.skipped === "number" ? sum.skipped : 0);
    if (skippedCount > 0) bits.push(tr("沿用上次 {n}", { n: skippedCount }));
    if (sum.count != null) bits.push(tr("共 {n} 条", { n: sum.count }));
    if (sum.workers) bits.push(tr("{n} 线程", { n: sum.workers }));
  }
  if (sum.doubt_count) bits.push(tr("时间轴存疑 {n}", { n: sum.doubt_count }));
  if (sum.aligned) bits.push(tr("整张对齐 {n}", { n: sum.aligned }));
  // 扫描类任务用 warning 下发「未发现音频文件 / 旧记录已保留」这类必须让
  // 用户看到的信息；以前只写进日志，任务条显示「0 首」看不出异常。
  if (sum.warning) bits.push(trServer(String(sum.warning)));
  if (finished && sum.dry_run) bits.push(tr("仅预检：没有写入任何文件（取消勾选「仅预检不写入」才会真正修改）"));
  const rows = [];
  // 结果行详情带 reason_code 时按码本地化（新任务），旧数据继续回退中文原文。
  const appliedDetail = a => a.reason_code
    ? trApiItem({ error_code: a.reason_code, error_params: a.reason_params, error: a.detail || a.details })
    : trFixDetails(a.detail || a.details || (a.source ? tr("{source} · {score} 分", { source: a.source, score: a.score }) : ""));
  (sum.applied || []).slice(0, 80).forEach(a => rows.push(`<tr><td>${esc(a.action_code ? trAction(a.action_code, a.label || a.action || tr("修复")) : trServer(a.label || a.action || tr("修复")))}</td><td>${esc(a.name)}</td><td>${esc(appliedDetail(a))}</td></tr>`));
  (sum.failed || []).forEach(a => rows.push(`<tr><td style="color:var(--red)">${tr("失败")}</td><td>${esc(a.name || a.id)}</td><td>${esc(trJobResult(a))}</td></tr>`));
  const skippedRows = Array.isArray(sum.skipped_items) ? sum.skipped_items :
    (Array.isArray(sum.skipped) ? sum.skipped : []);
  skippedRows.slice(0, 30).forEach(a => rows.push(`<tr><td style="color:var(--amber)">${a.verdict === "doubt" ? tr("存疑") : tr("跳过")}</td><td>${esc(a.name || a.id)}</td><td>${esc(trJobResult(a))}</td></tr>`));
  const hasRows = rows.length > 0;
  const skippedDirs = (j.kind === "scan" || j.kind === "watchscan" || sum.reused != null) &&
    Array.isArray(sum.skipped_dirs) ? sum.skipped_dirs : [];
  const skippedDirsTotal = Number(sum.skipped_dirs_total || skippedDirs.length);
  // 完整目录清单放在折叠块里，不塞进表格逐行渲染；summary 只带前 200 条，
  // 被截断的部分只能从 /api/scan/skipped 下载（和目录体检的下载入口一致）。
  const skippedDirsLink = skippedDirsTotal > skippedDirs.length ?
    ` <a href="${API_BASE}/api/scan/skipped?job_id=${encodeURIComponent(j.id)}" download>${tr("下载完整清单")}</a>` : "";
  const skippedDirsSuffix = skippedDirsTotal > skippedDirs.length
    ? tr("，仅显示前 {n} 个", { n: skippedDirs.length })
    : tr("，点击展开完整清单");
  const skippedDirsBlock = skippedDirs.length ?
    `<details style="margin-top:8px"><summary>${tr("读取失败目录（共 {n} 个{suffix}）", { n: skippedDirsTotal, suffix: skippedDirsSuffix })}</summary><pre style="white-space:pre-wrap;word-break:break-all">${esc(skippedDirs.join("\n"))}</pre>${skippedDirsLink}</details>` : "";
  // 可疑空根：上次有曲目、本次整根 0 首。旧记录被保留，必须让用户知道
  // 「页面显示 0 首」不等于「曲库已被清空」。
  const emptyRoots = Array.isArray(sum.empty_roots) ? sum.empty_roots : [];
  const emptyRootsBlock = emptyRoots.length ?
    `<details style="margin-top:8px"><summary style="color:var(--amber)">${tr("可疑空根（共 {n} 个，旧记录已保留）", { n: emptyRoots.length })}</summary><pre style="white-space:pre-wrap;word-break:break-all">${esc(emptyRoots.join("\n"))}</pre></details>` : "";
  if (!finished || !(hasRows || bits.length || skippedDirsBlock || emptyRootsBlock)) return "";
  return (bits.length ? `<div class="muted" style="font-size:12px;margin-bottom:6px">${bits.join(" · ")}</div>` : "") +
    (hasRows ? `<table><thead><tr><th>${tr("动作")}</th><th>${tr("曲目")}</th><th>${tr("结果")}</th></tr></thead><tbody>${rows.join("")}</tbody></table>` : "") +
    skippedDirsBlock + emptyRootsBlock;
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.jobs = MLD.jobs || {};
Object.assign(MLD.jobs, { jobResultHtml });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr, trJobMessage, trJobTitle } = MLD.i18n;
const { $ } = MLD.dom;
const { api, esc, jobPct, toast } = MLD.core;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

/* ---------------- 任务详情 ---------------- */

function jobStatusText(j) {
  return {
    queued: tr("排队中"), running: tr("进行中"), cancelling: tr("取消中"),
    done: tr("已完成"), error: tr("失败"), cancelled: tr("已取消")
  }[j.status] || (j.status || "-");
}

function jobDetailCell(k, v) {
  return `<div class="job-detail-cell"><div class="k">${esc(k)}</div><div class="v">${esc(v == null || v === "" ? "-" : String(v))}</div></div>`;
}

function renderJobDetail(j) {
  if (!j) return;
  const pct = jobPct(j);
  const countText = j.total ? `${j.progress || 0}/${j.total}（${pct}%）` : `${j.progress || 0}`;
  const queuePos = j.status === "queued" && j.queue_pos ? tr("第 {n} 位", { n: j.queue_pos }) : "-";
  const meta = [
    [tr("任务"), trJobTitle(j) || "-"],
    [tr("状态"), jobStatusText(j)],
    [tr("阶段"), tr(j.stage || "-")],
    [tr("进度"), countText],
    [tr("已用时间"), tr("{n} 秒", { n: j.elapsed || 0 })],
    [tr("任务类型"), j.kind || "-"],
    [tr("排队位置"), queuePos],
    [tr("任务 ID"), j.id || "-"],
  ].map(([k, v]) => jobDetailCell(k, v)).join("");
  const result = $("#jobResult").innerHTML.trim();
  const queue = $("#jobList").innerHTML.trim();
  const logs = $("#jobLog").innerHTML.trim();
  const logCount = (j.logs || []).length;
  const summaryText = JSON.stringify(j.summary || {}, null, 2);
  const failedRows = Array.isArray(j.summary?.failed) ? j.summary.failed : [];
  const failedMap = j.summary?.failed_detail && typeof j.summary.failed_detail === "object" ? Object.keys(j.summary.failed_detail) : [];
  const retryCount = failedRows.length || failedMap.length;
  $("#jobModalTitle").textContent = tr("任务详情");
  $("#jobModalSub").textContent = `${j.id || ""} · ${j.kind || ""}`;
  $("#jobModalBody").innerHTML = `
    <div class="job-detail-grid">${meta}</div>
    ${j.message ? `<div class="job-detail-sec">${tr("当前消息")}</div><div class="hint">${esc(trJobMessage(j))}</div>` : ""}
    <div class="job-detail-sec" style="display:flex;align-items:center;justify-content:space-between;gap:10px">
      <span>${tr("结果汇总")}${retryCount ? tr(" · {n} 项失败", { n: retryCount }) : ""}</span>
      ${retryCount ? `<button class="mini danger" id="jobRetryFailed">${tr("只重试失败项")}</button>` : ""}
    </div>
    <div class="job-result">${result || `<div class="job-detail-empty">${tr("暂无结果汇总")}</div>`}</div>
    <div class="job-detail-sec">${tr("任务队列")}</div>
    <div class="job-list">${queue || `<div class="job-detail-empty">${tr("当前没有其他排队任务")}</div>`}</div>
    <div class="job-detail-sec">${tr("运行日志（{n} 条）", { n: logCount })}</div>
    <div class="job-log">${logs || `<div class="job-detail-empty">${tr("暂无日志")}</div>`}</div>
    <details class="job-json">
      <summary>${tr("原始汇总数据")}</summary>
      <pre>${esc(summaryText)}</pre>
    </details>`;
  const retry = $("#jobRetryFailed");
  if (retry) retry.addEventListener("click", async () => {
    retry.disabled = true;
    retry.textContent = tr("提交中…");
    try {
      const d = await api("/api/job/retry", { method: "POST", body: JSON.stringify({ id: j.id }) });
      // 后端可能只回 {ok, id, message}，不能直接当任务快照渲染（会立刻显示空标题/
      // 未知状态）。与 startJob 一样走「拿到 id 再 watchJob」：先给一个排队占位，
      // 真正的状态由轮询补齐。
      if (!d || !d.id) throw new Error(tr("后端没有返回任务 ID"));
      toast(tr("已提交失败项重试"), "ok");
      MLD.cmd.run("jobs.watch", Object.assign({
        status: "queued", kind: j.kind,
        title: tr("{title}（重试失败项）", { title: trJobTitle(j) || tr("任务") }),
      }, d), false);
    } catch (e) {
      toast(tr("重试失败：{msg}", { msg: e.message }), "err");
      retry.disabled = false;
      retry.textContent = tr("只重试失败项");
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

/* 任务详情弹窗：元信息、结果/队列/日志与失败项重试。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.jobs = MLD.jobs || {};
Object.assign(MLD.jobs, { closeJobDetail, jobStatusText, openJobDetail, renderJobDetail });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr, trJobLog, trJobMessage, trJobTitle } = MLD.i18n;
const { $ } = MLD.dom;
const { esc, jobPct } = MLD.core;
const { syncJobbarSpace } = MLD.actions;
const { JOB_FINAL } = MLD.jobs;
const { renderJobDetail } = MLD.jobs;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

// 结果汇总（统计行 + 明细表 + 折叠块）在 08a-job-result，加载晚于本段。
const jobResultHtml = (...a) => MLD.jobs.jobResultHtml(...a);

function renderJob(j) {
  S.job = j;
  const busy = j.status === "running" || j.status === "cancelling";
  const queued = j.status === "queued";
  const pct = jobPct(j);
  const indeterminate = busy && !j.total;
  $("#jobTitle").innerHTML = `${busy || queued ? '<span class="spin"></span>' : ""}${esc(trJobTitle(j) || "")}`;
  const stageMap = { done: tr("已完成"), error: tr("失败"), cancelled: tr("已取消"), cancelling: tr("正在取消…"), queued: tr("排队中") };
  $("#jobStage").textContent = stageMap[j.status] || tr(j.stage || "");
  const elapsed = Number(j.elapsed) || 0;
  let count = j.total ? `${j.progress}/${j.total} · ${pct}% · ${elapsed}s` : `${elapsed}s`;
  if (queued && j.queue_pos) count += tr(" · 前面还有 {n} 个任务", { n: j.queue_pos - 1 });
  $("#jobCount").textContent = count;
  $("#jobBar").classList.toggle("indeterminate", indeterminate);
  $("#jobBar").style.width = indeterminate ? "" : (queued ? 0 : pct) + "%";
  $("#jobMsg").textContent = trJobMessage(j);
  const cancelBtn = $("#jobCancel");
  cancelBtn.style.display = (busy || queued) ? "" : "none";
  cancelBtn.disabled = j.status === "cancelling";
  $("#jobLog").innerHTML = (j.logs || []).map(l =>
    `<div class="l-${esc(l.l)}">${esc(l.t)} ${esc(trJobLog(l))}</div>`).join("");
  const finished = JOB_FINAL.includes(j.status);
  const resultHtml = jobResultHtml(j, finished);
  if (resultHtml) {
    $("#jobResult").classList.remove("hidden");
    $("#jobResult").innerHTML = resultHtml;
  } else {
    $("#jobResult").classList.add("hidden");
    $("#jobResult").innerHTML = "";
  }
  if (S.jobDetailOpen) renderJobDetail(j);
  MLD.cmd.run("jobs.syncJobClose");
  syncJobbarSpace();
}

/* 任务条：标题/阶段/进度/日志；结果汇总见 08a-job-result。 */

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("jobs.renderJob", renderJob);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.jobs = MLD.jobs || {};
Object.assign(MLD.jobs, { renderJob });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr, trApiItem, trJobMessage, trJobTitle, trServer } = MLD.i18n;
const { $ } = MLD.dom;
const { api, esc, jobPct, toast } = MLD.core;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

/* 任务面板列表与一次性轮询。 */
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
    const tag = queuedThis ? tr("排队 {n}", { n: j.queue_pos || "" }) :
      (j.status === "cancelling" ? tr("取消中") : (noTotalRunning ? tr("处理中") : `${pct}%`));
    return `<div class="job-row" data-id="${esc(j.id)}">
      <span class="jr-title">${queuedThis ? "" : '<span class="spin"></span>'}${esc(trJobTitle(j) || "")}</span>
      <span class="jr-stage muted">${esc(queuedThis ? trJobMessage(j) || tr("排队中") : tr(j.stage || ""))}</span>
      <span class="jr-count">${esc(tag)}</span>
      <button class="mini danger jr-cancel" data-id="${esc(j.id)}">${tr("取消")}</button>
    </div>`;
  }).join("");
  box.querySelectorAll(".jr-cancel").forEach(btn => {
    btn.addEventListener("click", async () => {
      btn.disabled = true;
      try {
        const r = await api("/api/job/cancel", { method: "POST", body: JSON.stringify({ id: btn.dataset.id }) });
        const message = r.message_code
          ? trApiItem({ error_code: r.message_code, error_params: r.message_params, error: r.message })
          : (r.message ? trServer(r.message) : tr("已请求取消"));
        toast(message, "ok");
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

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("jobs.renderJobList", renderJobList);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.jobs = MLD.jobs || {};
Object.assign(MLD.jobs, { pollJobs, renderJobList });
})(window.MLD = window.MLD || {});
(function (MLD) {
/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

/* 任务收尾后的曲库刷新闸门：多个任务接连结束时只真正刷新一次。 */
// 收尾时的曲库刷新闸门：多个任务接连结束（扫描完紧接全自动、批量修复分批落库）
// 时，每个任务都拉一遍 /api/library + /api/tracks，会触发多次整库视图重建。
// 这里保证 1.5 秒内只真正刷一次；窗口内的请求合并成一次尾部刷新，最后那笔改动
// 不会被丢掉，只是晚一点可见。
let _libRefreshAt = 0;
let _libRefreshPending = null;
const LIB_REFRESH_GAP_MS = 1500;

function scheduleLibRefresh() {
  const wait = LIB_REFRESH_GAP_MS - (Date.now() - _libRefreshAt);
  if (wait <= 0) {
    _libRefreshAt = Date.now();
    return MLD.cmd.run("settings.refreshData");
  }
  if (_libRefreshPending) return _libRefreshPending.promise;
  let resolveFn = null;
  const promise = new Promise(res => { resolveFn = res; });
  const timer = setTimeout(() => {
    _libRefreshPending = null;
    _libRefreshAt = Date.now();
    MLD.cmd.run("settings.refreshData").then(resolveFn, resolveFn);
  }, wait);
  _libRefreshPending = { promise, timer };
  return promise;
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.jobs = MLD.jobs || {};
Object.assign(MLD.jobs, { scheduleLibRefresh });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { toast } = MLD.core;
const { tr } = MLD.i18n;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
const S = MLD.state;

// 连续 5 次拿不到进度：构造一个错误终态收尾，让查询 Promise 结束、扫描按钮恢复。
function finishWatcherWithError(w) {
  if (w.done) return;
  const message = tr("任务进度获取失败，任务可能仍在后台运行");
  const j = Object.assign({}, w.last || {}, {
    kind: w.kind,
    status: "error",
    stage: message,
    message,
    logs: ((w.last && w.last.logs) || []).concat([{ level: "error", t: new Date().toLocaleTimeString(), m: message }]),
  });
  w.done = true;
  w.last = j;
  S.jobWatchers = (S.jobWatchers || []).filter(x => x !== w);
  if (w.id === S.jobId) {
    const next = MLD.cmd.run("jobs.liveWatchers").find(x => x.last);
    if (next) {
      S.jobId = next.id;
      S.jobKind = next.kind;
      MLD.cmd.run("jobs.renderJob", next.last);
    } else {
      S.jobId = null;
      S.jobKind = "";
    }
    MLD.cmd.run("jobs.renderJob", j);
  }
  MLD.cmd.run("jobs.syncScanBusy");
  MLD.cmd.run("jobs.syncJobClose");
  toast(message, "warn");
  if (w.onDone) {
    try { w.onDone(j); } catch (err) { console.error(tr("任务失败回调失败"), err); }
  }
}

// 任务族内部互相调用，登记成命令后各自只依赖 MLD.cmd。
MLD.cmd.on("jobs.finishWatcherWithError", finishWatcherWithError);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.jobs = MLD.jobs || {};
Object.assign(MLD.jobs, { finishWatcherWithError });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $ } = MLD.dom;
const { esc, api, toast } = MLD.core;
const { tr, trApiItem } = MLD.i18n;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* 接口状态 / 体检 */
const SRC_STATE = {
  ok: { text: tr("正常"), cls: "ok" },
  empty: { text: tr("无结果"), cls: "warn" },
  degraded: { text: tr("被风控降级"), cls: "bad" },
  down: { text: tr("不可用"), cls: "bad" },
  warn: { text: tr("受限"), cls: "warn" },
  unknown: { text: tr("未检测"), cls: "" },
};

function renderSourceHealth(d) {
  const box = $("#srcHealth");
  if (!box) return;
  const list = (d && d.sources) || {};
  const names = Object.keys(list);
  if (!names.length) { box.innerHTML = `<span class="muted">${tr("尚未检测")}</span>`; return; }
  box.innerHTML = names.map(n => {
    const s = list[n] || {};
    const st = SRC_STATE[s.state] || SRC_STATE.unknown;
    const when = s.ts ? new Date(s.ts * 1000).toLocaleTimeString() : "";
    return `<div class="src-row">
      <span class="src-name">${esc(n)}</span>
      <span class="src-tag ${st.cls}">${st.text}</span>
      <span class="src-msg">${esc(trApiItem({ code: s.message_code, params: s.message_params, message: s.message }))}</span>
      <span class="src-time">${esc(when)}</span>
    </div>`;
  }).join("");
}

async function loadSourceHealth(probe) {
  const box = $("#srcHealth");
  if (probe && box) box.innerHTML = `<span class="muted"><span class="spin"></span>${tr("正在请求三个源…")}</span>`;
  try {
    const d = await api("/api/sources" + (probe ? "?probe=1" : ""));
    renderSourceHealth(d);
    if (probe) {
      const sample = d.sample || {};
      toast(tr("体检完成：网易云 {netease} 条，QQ {qq} 条，QQ 歌词{status}", {
        netease: sample.netease || 0,
        qq: sample.qq || 0,
        status: sample.qq_lyric ? tr("正常") : tr("失败"),
      }));
    }
  } catch (e) {
    if (box) box.innerHTML = `<span class="muted">${tr("检测失败：{error}", { error: esc(e.message) })}</span>`;
  }
}

/* 接口源健康与 Cookie：共享同一个 MLD.services 命名空间。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.services = MLD.services || {};
Object.assign(MLD.services, { loadSourceHealth, renderSourceHealth });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $ } = MLD.dom;
const { esc, api } = MLD.core;
const { tr, trApiItem } = MLD.i18n;

/* Cookie 登录态检测：把 /api/cookie/check 的结果渲染成「有效/失效/受限/未填写」标签，
 * 带序号防抖，避免旧响应覆盖新结果。加载晚于 09a2c，清除 Cookie 时由后者调用 invalidate。
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
const COOKIE_STATE = {
  ok: { text: tr("有效"), cls: "ok" },
  bad: { text: tr("失效"), cls: "bad" },
  warn: { text: tr("受限"), cls: "warn" },
  unset: { text: tr("未填写"), cls: "warn" },
  unknown: { text: tr("未检测"), cls: "" },
};

function renderCookieState(suffix, d) {
  const box = $("#cookieState" + suffix);
  if (!box) return;
  if (!d) {
    box.innerHTML = `<span class="muted">${tr("未检测")}</span>`;
    return;
  }
  const st = COOKIE_STATE[d.state] || COOKIE_STATE.unknown;
  const when = d.ts ? new Date(d.ts * 1000).toLocaleTimeString() : "";
  box.innerHTML = `<span class="src-tag ${st.cls}">${st.text}</span>` +
    `<span class="src-msg">${esc(trApiItem({ code: d.message_code, params: d.message_params, message: d.message }))}</span>` +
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
    if (box) box.innerHTML = `<span class="muted"><span class="spin"></span>${tr("正在检测登录态…")}</span>`;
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
      if (box) box.innerHTML = `<span class="src-tag bad">${tr("失败")}</span><span class="src-msg">${esc(e.message)}</span>`;
    });
  }
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.services = MLD.services || {};
Object.assign(MLD.services, { checkCookies, invalidateCookieState, renderCookieState, scheduleCookieCheck });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { api, toast } = MLD.core;
const { invalidateCookieState } = MLD.services;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

/* Cookie 保存状态：只回传是否已保存与字符数，不回显明文。 */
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
      badge.textContent = on ? tr("✓ 已保存（{n} 字符，明文不回显）", { n }) : tr("未保存");
    }
    if (input) input.placeholder = on ? tr("留空 = 沿用已保存的 Cookie；粘贴新值可覆盖") : sample;
    if (btn) {
      btn.style.display = on ? "" : "none";
      btn.dataset.armed = "";
      btn.classList.remove("armed");
      btn.textContent = tr("清除已保存");
    }
  });
}

/* 失效的 Cookie 需要显式清除：留空保存是「保留」语义，清空输入框并不会删除 */
async function clearCookie(platform, suffix, btn) {
  if (btn && btn.dataset.armed !== "1") {
    btn.dataset.armed = "1";
    btn.classList.add("armed");
    btn.textContent = tr("再点一次确认清除");
    setTimeout(() => {
      if (!btn.isConnected) return;
      btn.dataset.armed = "";
      btn.classList.remove("armed");
      btn.textContent = tr("清除已保存");
    }, 4000);
    return;
  }
  const label = platform === "netease" ? tr("网易云") : tr("QQ 音乐");
  try {
    await api("/api/config", { method: "POST", body: JSON.stringify({ cookies: { clear: [platform] } }) });
  } catch (e) {
    toast(tr("清除失败：{error}", { error: e.message || "" }), "err");
    return;
  }
  // 提交已成功，回读失败不能再报「清除失败」——否则用户会以为没清掉而重复操作。
  let readbackErr = null;
  try { S.config = await api("/api/config"); } catch (e) { readbackErr = e; }
  const input = $("#cfgCookie" + suffix);
  if (input) input.value = "";
  renderCookieSaved();
  invalidateCookieState(suffix);
  toast(readbackErr
    ? tr("{label} Cookie 已清除，但回读配置失败，请刷新页面确认", { label })
    : tr("{label} Cookie 已清除，该平台将退回匿名访问", { label }), readbackErr ? "warn" : "ok");
}

/* Cookie 登录态检测在 09a2d（加载晚于本段），清除后走 invalidateCookieState。 */

/* 接口状态与 Cookie：Cookie 保存状态、清除；登录态检测见 09a2d。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.services = MLD.services || {};
Object.assign(MLD.services, { clearCookie, renderCookieSaved });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { apiErrTexts, tr, trApiItem } = MLD.i18n;
const { $ } = MLD.dom;
const { api, esc } = MLD.core;
const { runQueryJob } = MLD.actions;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

/* 网络诊断：DNS / TCP / TLS / HTTP 分层结果 */
function renderNet(d) {
  const box = $("#netResult");
  if (!box) return;
  const rows = d.rows || [];
  const cell = (o, okText) => {
    if (!o) return '<span class="muted">—</span>';
    return o.ok ? `<span class="ok">${okText} ${o.ms}ms</span>` : `<span class="bad">${esc((o.err || tr("失败")).slice(0, 46))}</span>`;
  };
  box.innerHTML = `<div class="hint" style="margin-bottom:10px">${esc(trApiItem({ code: d.verdict_code, params: d.verdict_params, message: d.verdict }))}</div>
    <table class="net-table"><thead><tr>
      <th>${tr("域名")}</th><th>IPv4</th><th>TCP4</th><th>TLS4</th><th>TCP6</th><th>HTTPS</th>
    </tr></thead><tbody>${rows.map(r => `<tr>
      <td>${esc(r.host)}</td>
      <td class="muted">${esc((r.ipv4 || []).join(", ").slice(0, 40))}</td>
      <td>${cell(r.tcp4, tr("通"))}</td>
      <td>${cell(r.tls4, tr("握手"))}</td>
      <td>${cell(r.tcp6, tr("通"))}</td>
      <td>${cell(r.http, "HTTP")}</td>
    </tr>`).join("")}</tbody></table>`;
}

async function runNetprobe() {
  const box = $("#netResult");
  if (box) box.innerHTML = `<span class="muted"><span class="spin"></span>${tr("正在分层探测各域名（最多约 20 秒）…")}</span>`;
  try {
    const d = await api("/api/netprobe");
    renderNet(d);
  } catch (e) {
    if (box) box.innerHTML = `<span class="muted">${tr("诊断失败：{error}", { error: esc(e.message) })}</span>`;
  }
}

async function lookupArtistAliases() {
  const btn = $("#btnArtistLookup");
  const info = $("#artistLookupInfo");
  if (!btn || !info) return;
  btn.disabled = true;
  btn.textContent = tr("查询中…");
  info.innerHTML = `<span class="muted">${tr("正在逐个查询网易云歌手搜索，歌手多时需要一会儿…")}</span>`;
  try {
    // 联网查询最多 120 秒，改为后台任务避免网关 504；结果从 job.summary 取回。
    const d = await runQueryJob(api("/api/artist-aliases/suggest", { method: "POST", body: "{}" }), tr("联网查询歌手别名"));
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
    const extra = d.truncated ? tr("；另有 {n} 位歌手未查询，可分批处理", { n: d.truncated }) : "";
    const firstErr = apiErrTexts(d, 1)[0] || "";
    const errText = firstErr ? tr("；首个错误：{error}", { error: firstErr }) : "";
    const note = trApiItem({ error_code: d.note_code, error_params: d.note_params, error: d.note });
    info.innerHTML = `<span class="${add.length ? "ok" : "muted"}">${esc(note)}${extra}${esc(errText)}。${add.length ? tr("已填入 {n} 条别名草稿，确认无误后点「保存设置」，再重新扫描音乐库。", { n: add.length }) : tr("没有新的可确定别名。")}</span>`;
  } catch (e) {
    info.innerHTML = `<span class="bad">${tr("查询失败：{error}", { error: esc(e.message) })}</span><br><button class="btn small ghost" id="aliasRetry">${tr("重试查询")}</button>`;
    const retry = $("#aliasRetry");
    if (retry) retry.addEventListener("click", lookupArtistAliases);
  } finally {
    btn.disabled = false;
    btn.textContent = tr("开始查询");
  }
}

/* 网络诊断与歌手别名联网查询。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.services = MLD.services || {};
Object.assign(MLD.services, { lookupArtistAliases, renderNet, runNetprobe });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { esc } = MLD.core;
const { tr } = MLD.i18n;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* 整理预览的判定徽标：缺标签先于冲突判定，避免「同名已存在」盖掉真实原因。 */
function orgBadge(it) {
  // 缺标签的路径会落到「未知艺人 / 未知专辑」目录，先于冲突判定：
  // 否则「同名已存在」会盖掉真正的原因，看起来像只是撞了重名文件。
  if (it.blocked) {
    return `<span class="org-badge bad" title="${tr("先点「改标签」补齐缺失项")}">${tr("需先修正 · 不入库")}</span>`;
  }
  if (it.conflict === "exists") {
    if (it.verdict === "replace") return `<span class="org-badge ok">${tr("建议覆盖 · 未开放")}</span>`;
    if (it.verdict === "skip_unknown") return `<span class="org-badge warn">${tr("跳过 · 目标音质未知")}</span>`;
    if (it.verdict === "skip_lower") return `<span class="org-badge warn">${tr("跳过 · 已有更好版本")}</span>`;
    if (it.verdict === "skip") return `<span class="org-badge warn">${tr("跳过 · 不覆盖")}</span>`;
    return `<span class="org-badge warn">${tr("同名已存在")}</span>`;
  }
  if (it.conflict === "dup") return `<span class="org-badge bad">${tr("批内重复")}</span>`;
  if (it.conflict === "unknown") return `<span class="org-badge bad">${tr("需先修正 · 不入库")}</span>`;
  if (it.warn) {
    const why = (it.notes || []).join("；");
    return `<span class="org-badge warn" title="${esc(why)}">${tr("可入库 · 有小瑕疵")}</span>`;
  }
  return `<span class="org-badge ok">${tr("可入库")}</span>`;
}

// 顶部统计文案：单独成函数，手动入库后只换这一行，不用重绘整张表（别的行可能已改过路径）。
function orgPreviewMeta(d, shown) {
  const s = (d && d.summary) || {};
  const n = s.inbox_total == null ? shown : s.inbox_total;
  return `<div class="hint" id="orgPreviewMeta" style="font-size:12.5px">${tr("待整理目录共 {n} 首音频：可直接入库 {ready}，能入库但有小瑕疵 {warned}，需先修正不入库 {uncertain}，同名冲突 {conflicts}（本次一律跳过）。这是预览，没有改动任何文件。", {
    n,
    ready: s.ready || 0,
    warned: s.warned || 0,
    uncertain: s.uncertain || 0,
    conflicts: s.conflicts || 0,
  })}</div>`;
}

// 待整理按「目标专辑目录」分组：同一张专辑的文件一次入库，不用逐首点。
function orgAlbumKey(it) {
  const dir = (it.dir || "").replace(/\\/g, "/");
  if (dir) return dir;
  const dst = (it.dst || "").replace(/\\/g, "/");
  const cut = dst.lastIndexOf("/");
  return cut > 0 ? dst.slice(0, cut) : tr("（未识别目录）");
}

function orgAlbumLabel(it) {
  if (it.album) return it.album;
  const dir = orgAlbumKey(it).replace(/\\/g, "/");
  const name = dir.split("/").filter(Boolean).pop();
  return name || tr("（未识别目录）");
}

// 只自动/批量处理「目标路径可算、不会覆盖同名」的行；缺标签和冲突留给人工。
function orgCanPlace(it) {
  if (it.blocked || it.conflict === "unknown" || it.conflict === "dup" || it.conflict === "exists") return false;
  return true;
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.organize = MLD.organize || {};
Object.assign(MLD.organize, { orgAlbumKey, orgAlbumLabel, orgBadge, orgCanPlace, orgPreviewMeta });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $ } = MLD.dom;
const { tr } = MLD.i18n;

/* 最近入库队列的纯数据 helper：条目查找、草稿脏判定、标题、专辑分组与侧边标签。
 * 只读 S.intakeQueue 与右侧表单，不发请求；加载早于 09c，供加载/渲染各段共用。
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
const S = MLD.state;

function intakeItemById(id) {
  return (S.intakeQueue || []).find(x => x.id === id);
}

// 最近入库右侧的路径输入框是否已被用户改过；后台刷新时用它决定是否跳过重绘。
function intakeDraftDirty() {
  if (S.toolPage !== "intake") return false;
  const input = $("#intakeDst");
  const it = intakeItemById(S.intakeSel);
  if (!input || !it) return false;
  return input.value.trim() !== ((it.dst || "").trim());
}

function intakeTitleOf(it) {
  // 优先标签标题：刚落库还没扫到索引时 title 只是磁盘文件名，
  // 同专辑里两首同名文件就分不出谁是谁；有 tag_title 就用它。
  const raw = (it && (it.tag_title || it.title || it.dst)) || "";
  const tail = raw.replace(/\\/g, "/").split("/").pop() || raw;
  return tail.replace(/\.(flac|mp3|m4a|wav|ape|dsf|ogg|wma|aac)$/i, "");
}

// 同一次入库的专辑：目标路径的目录相同就视为同一张，批量确认/撤销按这个分组。
function intakeAlbumKey(it) {
  if (it && it.album_key) return it.album_key;
  const p = ((it && it.dst) || "").replace(/\\/g, "/");
  const cut = p.lastIndexOf("/");
  return cut > 0 ? p.slice(0, cut) : p;
}

function intakeAlbumName(it) {
  if (it && it.album) return it.album;
  const parts = intakeAlbumKey(it).split("/").filter(Boolean);
  return parts.pop() || tr("（单曲）");
}

function intakeAlbumItems(it) {
  const key = intakeAlbumKey(it);
  return (S.intakeQueue || []).filter(x => intakeAlbumKey(x) === key);
}

function intakeSideTag(it) {
  let tag;
  if (!it.in_library) tag = tr("待扫描");
  else if (it.track_status === "bad") tag = tr("有问题");
  else tag = it.lrc ? tr("有歌词") : tr("缺歌词");
  // 确认只表示“人看过了”，不能盖掉缺歌词/有问题这些还要处理的信息。
  return it.review === "ok" ? tr("已确认 · {tag}", { tag }) : tag;
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.intake = MLD.intake || {};
Object.assign(MLD.intake, { intakeAlbumItems, intakeAlbumKey, intakeAlbumName, intakeDraftDirty, intakeItemById, intakeSideTag, intakeTitleOf });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $$, $ } = MLD.dom;
const { esc } = MLD.core;
const { tr } = MLD.i18n;
const { intakeAlbumKey, intakeAlbumName, intakeTitleOf, intakeSideTag } = MLD.intake;

/* 最近入库列表：作用域页签计数与左栏条目渲染（含专辑分组、分页「加载更早」）。
 * 详情面板在 09c1-intake-detail（加载早于本段）。
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
const S = MLD.state;

function renderIntakeScopeTabs() {
  const scope = S.intakeScope === "confirmed" ? "confirmed" : "pending";
  const pendingN = $("#intakePendingN");
  const confirmedN = $("#intakeConfirmedN");
  if (pendingN) pendingN.textContent = String(Number(S.intakeCount || 0));
  if (confirmedN) confirmedN.textContent = String(Number(S.intakeConfirmedCount || 0));
  $$("#intakeScopeTabs [data-intake-scope]").forEach(btn => {
    const active = btn.getAttribute("data-intake-scope") === scope;
    btn.classList.toggle("primary", active);
    btn.classList.toggle("ghost", !active);
  });
}

function renderIntakeList() {
  const box = $("#toolTree");
  if (!box) return;
  if (S.intakeQueue === null) { box.innerHTML = `<div class="empty">${tr("读取失败，重新进入本页重试。")}</div>`; return; }
  if (S.intakeQueue === undefined) { box.innerHTML = `<div class="empty">${tr("正在读取最近入库…")}</div>`; return; }
  const items = S.intakeQueue || [];
  if (!items.length) {
    box.innerHTML = S.intakeScope === "confirmed"
      ? `<div class="empty">${tr("还没有已确认的记录。点过「标记无误」的曲目会出现在这里，30 天内仍可取消确认或撤销。")}</div>`
      : `<div class="empty">${tr("没有待确认的自动入库曲目。")}</div>`;
    return;
  }
  let html = "";
  const seenKeys = new Set();
  for (const it of items) {
    const key = intakeAlbumKey(it);
    if (!seenKeys.has(key)) {
      const n = Number(it.album_count || items.filter(x => intakeAlbumKey(x) === key).length);
      html += `<div class="hint" style="padding:8px 10px 2px;font-size:12px;font-weight:600;opacity:.85">`
        + `${esc(intakeAlbumName(it))} <span style="font-weight:400;opacity:.7">· ${tr("{n} 首", { n })}</span></div>`;
      seenKeys.add(key);    }
    html += `<button class="tool-folder${it.id === S.intakeSel ? " active" : ""}" data-intake-id="${esc(it.id)}" title="${esc(it.dst || "")}">` +
      `${esc(intakeTitleOf(it))}<span class="n">${esc(intakeSideTag(it))}</span></button>`;
  }
  if (S.intakeHasMore) {
    html += `<div class="hint" style="padding:10px 10px 4px;text-align:center">`
      + `${tr("已加载 {loaded} / {total} 条", { loaded: items.length, total: Number(S.intakeTotal || 0) })}</div>`
      + `<div style="padding:0 10px 10px"><button class="btn ghost" id="intakeMore" style="width:100%">${tr("加载更早")}</button></div>`;
  }
  box.innerHTML = html;
  const more = $("#intakeMore");
  if (more) more.addEventListener("click", () => {
    more.disabled = true;
    more.textContent = tr("加载中…");
    MLD.cmd.run("intake.loadQueue", true);
  });
}

/* 最近入库列表与页签渲染。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.intake = MLD.intake || {};
Object.assign(MLD.intake, { renderIntakeList, renderIntakeScopeTabs });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { api, esc, toast } = MLD.core;
const { renderMenu } = MLD.main;
const { renderIntakeList, renderIntakeScopeTabs } = MLD.intake;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;
/* ---------------- 最近入库 ---------------- */
// 条目查找、标题、专辑分组等纯数据 helper 在 09c0（加载早于本段），直接用 MLD.intake.*。
const intakeItemById = (...a) => MLD.intake.intakeItemById(...a);

async function ignoreIntake(id) {
  if (!window.confirm(tr("把这条记录标记为「已忽略」？文件不会移动，只是不再出现在待处理/整理独占里。"))) return;
  try {
    await api("/api/intake/forget", { method: "POST", body: JSON.stringify({ id }) });
    loadIntakeQueue();
  } catch (e) {
    if (!intakeError(e, tr("忽略失败"))) alert(e.message || tr("忽略失败"));
  }
}

async function revertIntake(id) {
  if (!window.confirm(tr("把这首歌从音乐库搬回原来的位置？新建的空目录会一起清掉。"))) return;
  try {
    await api("/api/intake/revert", { method: "POST", body: JSON.stringify({ id }) });
    await MLD.cmd.run("settings.refreshData");
    loadIntakeQueue();
  } catch (e) {
    if (!intakeError(e, tr("撤销失败"))) alert(e.message || tr("撤销失败"));
  }
}

// 工作台打开时把错误写进右侧结果行；设置抽屉里没有这一行，才回退到 alert。
function intakeError(e, fallback) {
  const res = $("#intakeRes");
  if (!res) return false;
  res.style.color = "#c0392b";
  res.textContent = (e && e.message) || fallback;
  return true;
}

/* ---------------- 最近入库工作台 ----------------
 * 设置抽屉里的「最近入库」是入库流水（全量、含手动与已撤销）；这里是待办队列：
 * 只列「自动整理刚放进库、还没被确认」的曲目。左边一条一条列，右边是这条的
 * 目标路径、标签与处理按钮。确认过的不再出现，没确认的会一直留着。
 */
let intakeQueueSeq = 0;
const INTAKE_PAGE_SIZE = 200;

async function loadIntakeQueue(more = false) {
  const seq = ++intakeQueueSeq;
  const onPage = S.toolPage === "intake";
  const scope = S.intakeScope === "confirmed" ? "confirmed" : "queue";
  const offset = onPage && more ? Number(S.intakeOffset || 0) : 0;
  try {
    // 页面上按 200 条分页；整张操作会在点击时单独取完整专辑，避免页边界
    // 只处理半张专辑。不在页面时只取 1 条，主要为了拿计数。
    const limit = onPage ? String(INTAKE_PAGE_SIZE) : "1";
    const d = await api(`/api/intake/recent?scope=${scope}&limit=${limit}&offset=${offset}`);
    if (seq !== intakeQueueSeq) return;
    S.intakeCount = Number(d.queue || 0);
    S.intakeConfirmedCount = Number(d.confirmed || 0);
    if (onPage) {
      const items = d.items || [];
      S.intakeQueue = more ? (S.intakeQueue || []).concat(items) : items;
      S.intakeOffset = offset + items.length;
      S.intakeHasMore = !!d.has_more;
      S.intakeTotal = Number(d.total || 0);
      // 选中的那条被标记/撤销后从队列消失，自动落到第一条，别让右侧停在空气上。
      if (!intakeItemById(S.intakeSel)) S.intakeSel = (S.intakeQueue[0] || {}).id || null;
      renderIntakeList();
      MLD.cmd.run("intake.renderIntakeDetail");
      renderIntakeScopeTabs();
    }
    renderMenu();
  } catch (e) {
    if (seq !== intakeQueueSeq) return;
    // 分页失败不能把已经加载的几百条清空：保留原列表，只提示这次没取到更早的。
    if (more) {
      toast(tr("加载更早失败：{why}", { why: (e.message || tr("未知错误")) }), "err");
      if (S.toolPage === "intake") renderIntakeList();
      return;
    }
    S.intakeQueue = null;
    S.intakeCount = 0;
    S.intakeConfirmedCount = 0;
    S.intakeOffset = 0;
    S.intakeHasMore = false;
    S.intakeTotal = 0;
    const box = $("#toolTree");
    if (S.toolPage === "intake" && box) {
      box.innerHTML = `<div class="empty">${tr("读取失败：{why}", { why: esc(e.message || tr("未知错误")) })}</div>`;
    }
    if (onPage) renderIntakeScopeTabs();
    renderMenu();
  }
}

/* 最近入库队列：加载、分页与条目查找；字段 helper 见 09c0。 */

MLD.cmd.on("intake.ignoreIntake", ignoreIntake);
MLD.cmd.on("intake.revertIntake", revertIntake);
// 被 8 个段调用（设置页刷新、整理完成、CUE、复核标记、事件按钮），
// 直接引用会把它们全绑进 09c 的环；登记成命令，调用方只依赖 MLD.cmd。
MLD.cmd.on("intake.loadQueue", loadIntakeQueue);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.intake = MLD.intake || {};
Object.assign(MLD.intake, { ignoreIntake, loadIntakeQueue, revertIntake });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { api, toast } = MLD.core;
const { tr } = MLD.i18n;
const { intakeAlbumKey, intakeAlbumName, intakeAlbumItems } = MLD.intake;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
const S = MLD.state;

async function markIntake(it, unconfirm) {
  const ask = unconfirm
    ? tr("取消这条确认？它会回到「待确认」列表，记录和文件都不动。")
    : tr("确认这条落位没问题？确认后会从待确认列表移到「已确认」，记录仍保留，随时可撤销或取消确认。");
  if (!window.confirm(ask)) return;
  try {
    await api("/api/intake/mark", {
      method: "POST",
      body: JSON.stringify({ id: it.id, review: unconfirm ? "" : "ok" }),
    });
    toast(unconfirm ? tr("已取消确认，记录回到待确认列表") : tr("已标记，记录在「已确认」里，可随时撤销"));
    MLD.cmd.run("intake.loadQueue");
  } catch (e) {
    alert(e.message || (unconfirm ? tr("取消确认失败") : tr("标记失败")));
  }
}

// 整张操作不能只处理当前分页里的半张专辑：页边界所在的专辑要再拉一次完整集合。
// 补拉失败或拿到的条数少于 album_count 时直接报错，不能拿已加载的子集假装整张。
async function intakeAlbumAll(it) {
  const loaded = intakeAlbumItems(it);
  const want = Number(it.album_count || 0);
  if (want <= loaded.length) return loaded;
  try {
    const scope = S.intakeScope === "confirmed" ? "confirmed" : "queue";
    const d = await api(`/api/intake/recent?scope=${scope}&limit=0`);
    const key = intakeAlbumKey(it);
    const full = (d.items || []).filter(x => intakeAlbumKey(x) === key);
    if (full.length < want) {
      throw new Error(tr("只读到 {got} 首，应有 {want} 首，请刷新后重试", { got: full.length, want }));
    }
    return full;
  } catch (e) {
    throw new Error(tr("无法读取完整专辑：{why}", { why: (e.message || tr("未知错误")) }), { cause: e });
  }
}

// 整张确认/取消确认：同一目录的曲目一次处理完，省得一张专辑点十几遍。
async function markIntakeAlbum(it, unconfirm) {
  let items;
  try {
    items = await intakeAlbumAll(it);
  } catch (e) {
    toast(e.message || tr("无法读取完整专辑"), "err");
    return;
  }
  if (!items.length) return;
  const total = items.length;
  const ask = unconfirm
    ? tr("取消「{album}」这 {n} 首的确认？它们会整张回到待确认列表，文件和记录都不动。", { album: intakeAlbumName(it), n: total })
    : tr("确认「{album}」这 {n} 首落位都没问题？确认后会从待确认列表移到「已确认」，记录仍保留，随时可撤销或取消确认。", { album: intakeAlbumName(it), n: total });
  if (!window.confirm(ask)) return;
  let done = 0, fail = 0, first = "";
  for (const x of items) {
    try {
      await api("/api/intake/mark", {
        method: "POST",
        body: JSON.stringify({ id: x.id, review: unconfirm ? "" : "ok" }),
      });
      done++;
    } catch (e) {
      fail++;
      if (!first) first = (e && e.message) || (unconfirm ? tr("取消确认失败") : tr("标记失败"));
    }
  }
  const failPart = fail ? tr("，失败 {n} 首（{error}）", { n: fail, error: first }) : "";
  toast(tr("整张{action}完成：成功 {done} 首{failPart}", {
    action: unconfirm ? tr("取消确认") : tr("标记"), done, failPart,
  }), fail ? "warn" : "ok");
  await MLD.cmd.run("intake.loadQueue");
}

// 整张撤销：逐条搬回原位置；已刮削/文件已不在的记录会失败并说明，不影响其他首。
async function revertIntakeAlbum(it) {
  let items;
  try {
    items = await intakeAlbumAll(it);
  } catch (e) {
    toast(e.message || tr("无法读取完整专辑"), "err");
    return;
  }
  if (!items.length) return;
  const total = items.length;
  if (!window.confirm(tr("把「{album}」这 {n} 首一起从音乐库搬回原来的位置？新建的空目录会一起清掉。", { album: intakeAlbumName(it), n: total }))) return;
  let done = 0, fail = 0, first = "";
  for (const x of items) {
    try {
      await api("/api/intake/revert", { method: "POST", body: JSON.stringify({ id: x.id }) });
      done++;
    } catch (e) {
      fail++;
      if (!first) first = (e && e.message) || tr("撤销失败");
    }
  }
  const failPart = fail ? tr("，失败 {n} 首（{error}）", { n: fail, error: first }) : "";
  toast(tr("整张撤销完成：成功 {done} 首{failPart}", { done, failPart }), fail ? "warn" : "ok");
  await MLD.cmd.run("settings.refreshData");
  MLD.cmd.run("intake.loadQueue");
}

/* 最近入库确认：单条确认、整张确认与整张撤销。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.intake = MLD.intake || {};
Object.assign(MLD.intake, { intakeAlbumAll, markIntake, markIntakeAlbum, revertIntakeAlbum });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $ } = MLD.dom;
const { esc, api } = MLD.core;
const { tr } = MLD.i18n;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* ---------------- 命名风格：预设 + 反推 ---------------- */

let orgStyleCache = null;

async function loadOrgStyle(force) {
  const sel = $("#cfgOrgStyle");
  const body = $("#orgStyleBody");
  if (!sel) return;
  if (orgStyleCache && !force) { fillOrgStyles(sel, orgStyleCache); return; }
  try {
    const d = await api("/api/organize/style");
    orgStyleCache = d;
    fillOrgStyles(sel, d);
  } catch (e) {
    if (body) body.innerHTML = `<span style="color:#b03030">${esc(e.message || tr("读取失败"))}</span>`;
  }
}

function fillOrgStyles(sel, d) {
  const cur = ($("#cfgOrgTemplate") || {}).value || "";
  const presets = d.presets || [];
  sel.innerHTML = `<option value="">${tr("自定义（见下方模板）")}</option>` +
    presets.map((p, i) => `<option value="${i}">${esc(tr(p.name))}</option>`).join("");
  let idx = "";
  for (let i = 0; i < presets.length; i++) {
    if (presets[i].template === cur) { idx = String(i); break; }
  }
  sel.value = idx;
  const body = $("#orgStyleBody");
  if (body && !body.innerHTML.trim()) {
    const tpl = cur || (presets[0] ? presets[0].template : "");
    if (tpl) body.innerHTML = tr("当前模板：{template}", { template: `<code>${esc(tpl)}</code>` });
  }
}

function applyOrgPreset() {
  const sel = $("#cfgOrgStyle");
  const input = $("#cfgOrgTemplate");
  const body = $("#orgStyleBody");
  if (!sel || !input) return;
  const presets = (orgStyleCache || {}).presets || [];
  const i = Number(sel.value);
  if (sel.value === "" || !presets[i]) {
    if (body) body.innerHTML = tr("自定义模板：改下方输入框，用 / 分层，支持 {分类} {专辑艺人} {艺人} {年} {专辑} {碟盘} {曲号:02} {歌名}。");
    return;
  }
  const p = presets[i];
  input.value = p.template;
  if (body) body.innerHTML = `<code>${esc(p.template)}</code><br>${esc(tr(p.note || ""))}`;
}

async function detectOrgStyle() {
  const btn = $("#btnOrgDetect");
  const body = $("#orgStyleBody");
  if (btn) { btn.disabled = true; btn.textContent = tr("正在统计…"); }
  try {
    await loadOrgStyle(true);
    const d = orgStyleCache || {};
    const g = d.detected;
    if (!g || !g.template) {
      if (body) body.innerHTML = `<span style="color:#a8720a">${tr("曲库里还没有足够路径可参考（至少要有「目录 + 文件」两层）。先扫描一次曲库，或手动选一个预设。")}</span>`;
      return;
    }
    const pct = Math.round((g.ratio || 0) * 100);
    const samples = (g.samples || []).map((x) => `<code>${esc(x)}</code>`).join("<br>");
    if (body) {
      body.innerHTML = tr("已按曲库 {matched}/{total} 条路径（{pct}%）推断：{template}", {
        matched: g.matched, total: g.total, pct, template: `<code>${esc(g.template)}</code>`,
      }) +
        (g.note ? `<div style="color:#a8720a;margin-top:4px">${esc(g.note)}</div>` : "") +
        (samples ? `<div class="muted" style="margin-top:4px;font-size:11.5px">${tr("参考路径：")}<br>${samples}</div>` : "") +
        `<div style="margin-top:6px">${tr("已写入下方模板输入框，核对后再保存设置。要套用它，点「预览整理」看结果。")}</div>`;
    }
    const input = $("#cfgOrgTemplate");
    if (input) input.value = g.template;
    const sel = $("#cfgOrgStyle");
    if (sel) sel.value = "";
  } catch (e) {
    if (body) body.innerHTML = `<span style="color:#b03030">${esc(e.message || tr("推断失败"))}</span>`;
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("按现有库推断"); }
  }
}

/* 命名风格预设与反推。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.regions = MLD.regions || {};
Object.assign(MLD.regions, { applyOrgPreset, detectOrgStyle, fillOrgStyles, loadOrgStyle });
})(window.MLD = window.MLD || {});
(function (MLD) {
/* 分类规则的文本格式：每行「目录 | 关键词,关键词 | 字形」，后两段可省。
 * 字形只认 han / kana / hangul / latin；这里只做纯字符串解析与序列化，不读 DOM。
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
const orgScripts = ["han", "kana", "hangul", "latin"];

function parseCategoryLines(text) {
  const out = [];
  String(text || "").split("\n").forEach((line) => {
    const t = line.trim();
    if (!t || t.startsWith("#")) return;
    const parts = t.split("|").map((x) => x.trim());
    const dir = parts[0] || "";
    if (!dir) return;
    const rule = { dir: dir };
    const kws = (parts[1] || "").split(/[,，、]/).map((x) => x.trim()).filter(Boolean);
    if (kws.length) rule.keywords = kws;
    const script = (parts[2] || "").toLowerCase();
    if (orgScripts.includes(script)) rule.script = script;
    out.push(rule);
  });
  return out;
}

function categoryLines(cats) {
  return (cats || []).map((c) => {
    const dir = c.dir || "";
    const kw = (c.keywords || []).join(",");
    const sc = c.script || "";
    if (!kw && !sc) return dir;
    return dir + " | " + kw + " | " + sc;
  }).join("\n");
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.regions = MLD.regions || {};
Object.assign(MLD.regions, { categoryLines, orgScripts, parseCategoryLines });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $, $$ } = MLD.dom;
const { categoryLines } = MLD.regions;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

/* 内置四类与它们默认认的国家码：欧美 / 其它 不填也能用，用户要改就覆盖。

   这里的类别名是**数据**，不是界面文案：它们是 config.json 里 categories 的键，
   整理时还会被直接当成磁盘目录名（曲库里就会出现「华语」「日韩」这些文件夹）。
   所以它们不能走 tr()——英文界面下新建的库会变成英文目录，和已有库对不上。
   `// i18n-data` 区块就是给文禁用的白名单，区块必须成对收尾（门禁会校验）。 */
// i18n-data:start 内置类别名：config 键 + 磁盘目录名，不翻译
const BUILTIN_CAT_CODES = {
  "华语": ["CN", "HK", "TW", "MO"],
  // SG / MY / ID / TH / PH / VN 等不是按国家定类，而是看歌手是不是中文名，
  // 所以不写进内置码表：写在表里会把当地英文歌手也硬塞成华语。

  "日韩": ["JP", "KR", "KP"],
  "欧美": ["US", "GB", "CA", "AU", "NZ", "IE", "FR", "DE", "IT", "ES", "PT", "NL",
    "BE", "CH", "AT", "SE", "NO", "DK", "FI", "PL", "RU", "GR", "CZ",
    "TR", "IL", "SA", "AE", "QA", "KW", "BH", "OM", "JO", "LB", "IQ", "IR", "EG", "MA", "DZ", "TN",
    "BR", "MX", "AR", "CL", "CO", "PE", "VE", "UY", "EC", "BO", "PY", "CR", "CU", "DO", "PA", "GT", "SV", "HN", "NI", "TT"],
  "其它": [],
};
const BUILTIN_CATS = ["华语", "日韩", "欧美", "其它"];
// i18n-data:end
// 这些地区本地也出中文歌手：不按国家定类，按歌手名是不是中文来判，
// 所以从「华语」那一列里剔掉，免得把当地的英文歌手也塞成华语。
const MULTI_LANG_CODES = ["SG", "MY", "ID", "TH", "PH", "VN", "MM", "KH", "LA", "BN"];

/* 整理表单回填：把配置里的目录/模板/分类/地区写回设置页。
   类别表的读写与 payload 在 09a0 里，加载晚于本段，统一走 MLD.tools 运行时取。 */
function fillOrgForm(c) {
  const og = (c && c.organize) || {};
  if ($("#cfgOrgInbox")) $("#cfgOrgInbox").value = og.inbox || "";
  if ($("#cfgOrgRoot")) $("#cfgOrgRoot").value = og.root || "";
  if ($("#cfgOrgTemplate")) $("#cfgOrgTemplate").value = og.template || "";
  if ($("#cfgOrgOverwrite")) $("#cfgOrgOverwrite").value = og.overwrite || "quality";
  if ($("#cfgOrgDeleteSource")) $("#cfgOrgDeleteSource").checked = og.delete_source !== false;
  if ($("#cfgOrgReuseAlbum")) $("#cfgOrgReuseAlbum").checked = og.reuse_album_dir !== false;
  if ($("#cfgOrgAutoIngest")) $("#cfgOrgAutoIngest").checked = !!og.auto_ingest;
  if ($("#cfgOrgVerifyIntegrity")) $("#cfgOrgVerifyIntegrity").checked = og.verify_integrity !== false;
  if ($("#cfgOrgFfmpegPath")) $("#cfgOrgFfmpegPath").value = og.ffmpeg_path || "";
  if ($("#cfgOrgAutoDelay")) {
    const n = Number(og.auto_ingest_delay);
    $("#cfgOrgAutoDelay").value = String(Number.isFinite(n) && n >= 30 ? n : 120);
  }
  // 分类与地区：回填成可读的文本行。用户在库里已经分好的目录不在这里，
  // 这里只展示规则与缓存——两者都只是「新艺人」的落位依据。
  if ($("#cfgOrgCategories")) $("#cfgOrgCategories").value = categoryLines(og.categories || []);
  const rg = og.regions || {};
  // 两个开关：地区分类层总开关；性别/组合细分开关（关掉等于老的 mode=off）。
  if ($("#cfgOrgRegionOn")) $("#cfgOrgRegionOn").checked = rg.enabled !== false;
  $$("#cfgOrgCategories, #cfgOrgRegionDefault").forEach(el => { el.disabled = rg.enabled === false; });
  if ($("#cfgOrgRegionDefault")) $("#cfgOrgRegionDefault").value = rg.default || "";
  // 地区类别表：类别 / 库里文件夹名 / 国家码，三处配置合成一张表。
  MLD.shared.catDirRows = MLD.cmd.run("tools.catDirRowsFromConfig", og);
  MLD.cmd.run("tools.renderCatDirRows");
  MLD.cmd.run("settings.loadCatDirCandidates");
  const spl = rg.split || {};
  // 老配置只有 enabled：false 视作 off，其余一律按 auto（不强制细分）。
  const splitMode = spl.mode || (spl.enabled === false ? "off" : "auto");
  if ($("#cfgOrgSplitOn")) $("#cfgOrgSplitOn").checked = splitMode !== "off";
  // 下拉只留 auto / on；off 由上面的开关表达，老配置的 off 也要能显示。
  if ($("#cfgOrgSplitMode")) $("#cfgOrgSplitMode").value = splitMode === "on" ? "on" : "auto";
  const splOff = splitMode === "off";
  $$("#cfgOrgSplitMode, #cfgOrgSplitMale, #cfgOrgSplitFemale, #cfgOrgSplitGroup")
    .forEach(el => { el.disabled = splOff; });
  // 性别/组合分类的默认落位名同样是**数据**：留空时按这三个名字建目录，
  // 一旦走 tr() 就会在英文界面下建出英文文件夹，和库里已有的对不上。
  // i18n-data:start 默认目录名（写进 config 与磁盘），不翻译
  if ($("#cfgOrgSplitMale")) $("#cfgOrgSplitMale").value = spl.male || "男歌手";
  if ($("#cfgOrgSplitFemale")) $("#cfgOrgSplitFemale").value = spl.female || "女歌手";
  if ($("#cfgOrgSplitGroup")) $("#cfgOrgSplitGroup").value = spl.group || "组合";
  // i18n-data:end
}

/* 整理表单回填入口；类别表配置的读写见 09a0-tools-categories。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.tools = MLD.tools || {};
Object.assign(MLD.tools, { BUILTIN_CATS, BUILTIN_CAT_CODES, MULTI_LANG_CODES, fillOrgForm });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $ } = MLD.dom;
const { BUILTIN_CAT_CODES, BUILTIN_CATS, MULTI_LANG_CODES } = MLD.tools;
const { parseCategoryLines } = MLD.regions;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

/* ---------------- 地区类别表 ----------------
 * 用户的理解方式：库里那层文件夹叫「中文」，那「中文」这一类就是华语；
 * 而 CN / TW 的歌手算华语。所以把 categories（类别）/ dirs（类别→文件夹名）/
 * map（国家码→类别）三份配置合成一张表，一行就是「类别 | 库里文件夹叫 | 国家码」。
 */

// 没有任何配置时的四行底稿，让打开设置就能照着填。
function catDirSeedRows() {
  return BUILTIN_CATS.map(cat => ({
    cat: cat,
    dir: "",
    codes: (BUILTIN_CAT_CODES[cat] || []).join(","),
  }));
}

function catDirRowsFromConfig(og) {
  const rg = (og && og.regions) || {};
  const dirs = rg.dirs || {};
  const map = rg.map || {};
  // 只有用户还没明确保存过这张表时才展示内置码。保存过一次后，表格就是唯一依据：
  // 清空某行的国家码不能被内置码重新填回来，否则用户永远删不掉。
  const mapExplicit = rg.map_explicit === true;
  const order = [];
  const seen = {};
  const push = (c) => {
    c = String(c || "").trim();
    if (!c || seen[c]) return;
    seen[c] = true;
    order.push(c);
  };
  (og.categories || []).forEach(x => push(x && x.dir));
  Object.keys(dirs).sort().forEach(push);
  Object.keys(map).forEach(k => push(map[k]));
  // 内置四类始终在表里：用户不用自己加「欧美」「其它」。
  BUILTIN_CATS.forEach(push);
  const codesOf = {};
  Object.keys(map).forEach(k => {
    const c = String(map[k] || "").trim();
    if (!c) return;
    (codesOf[c] = codesOf[c] || []).push(k.toUpperCase());
  });
  return order.map(cat => {
    const own = (codesOf[cat] || []).sort();
    const builtin = mapExplicit ? [] : (BUILTIN_CAT_CODES[cat] || []);
    // 没保存过这张表时，内置码和已存的码合并展示；保存过以后只认已存的码，
    // 这样清空「欧美」的国家码、或删掉自建类别后，刷新不会又长回来。
    let codes = own.length ? Array.from(new Set(own.concat(builtin))).sort() : builtin;
    // 「华语」是内置第一类，按索引取，避免在新文件里出现裸中文数据字面量。
    if (cat === BUILTIN_CATS[0]) codes = codes.filter(c => !MULTI_LANG_CODES.includes(c));
    return {
      cat: cat,
      dir: String(dirs[cat] || ""),
      codes: codes.join(","),
    };
  });
}

/* 表 → 配置：类别名同时补进分类规则（没有关键词也留着，好让扫描去认库里已有的目录）。 */
function orgCategoryTablePayload() {
  const dirs = {};
  const map = {};
  const cats = [];
  MLD.shared.catDirRows.forEach((r) => {
    const cat = String(r.cat || "").trim();
    if (!cat) return;
    if (!cats.includes(cat)) cats.push(cat);
    const dir = String(r.dir || "").trim();
    if (dir) dirs[cat] = dir;
    String(r.codes || "").split(/[,，、\s]+/).forEach((c) => {
      c = c.trim().toUpperCase();
      if (c) map[c] = cat;
    });
  });
  const rules = parseCategoryLines($("#cfgOrgCategories") ? $("#cfgOrgCategories").value : "");
  // 表格是类别清单的唯一依据：删掉一行后，分类规则里同名的旧行也要一起丢弃，
  // 否则下次 catDirRowsFromConfig 会从 categories 把这一行重新画回来。
  const tableRules = rules.filter(x => cats.includes(x.dir));
  cats.forEach((cat) => {
    if (!tableRules.some(x => x.dir === cat)) tableRules.push({ dir: cat });
  });
  return { categories: tableRules, dirs: dirs, map: map };
}

/* 整理表单里「分类层」这一段：预览、执行、保存共用，避免预览用一套、入库用另一套。 */
function orgRegionsPayload() {
  const t = orgCategoryTablePayload();
  return {
    enabled: $("#cfgOrgRegionOn") ? $("#cfgOrgRegionOn").checked : true,
    map: t.map,
    // 这次提交的 map/dirs 是整张表的真实状态：保存后前端不再补内置码。
    map_explicit: true,
    default: $("#cfgOrgRegionDefault") ? $("#cfgOrgRegionDefault").value.trim() : "",
    dirs: t.dirs,
    split: {
      mode: ($("#cfgOrgSplitOn") && !$("#cfgOrgSplitOn").checked)
        ? "off"
        : ($("#cfgOrgSplitMode") ? $("#cfgOrgSplitMode").value : "auto"),
      male: $("#cfgOrgSplitMale") ? $("#cfgOrgSplitMale").value.trim() : "",
      female: $("#cfgOrgSplitFemale") ? $("#cfgOrgSplitFemale").value.trim() : "",
      group: $("#cfgOrgSplitGroup") ? $("#cfgOrgSplitGroup").value.trim() : "",
    },
  };
}

function escapeAttr(s) {
  return String(s == null ? "" : s).replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;");
}

MLD.cmd.on("tools.catDirRowsFromConfig", catDirRowsFromConfig);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.tools = MLD.tools || {};
Object.assign(MLD.tools, { catDirRowsFromConfig, catDirSeedRows, escapeAttr, orgCategoryTablePayload, orgRegionsPayload });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $ } = MLD.dom;
const { tr } = MLD.i18n;
const { escapeAttr, catDirSeedRows } = MLD.tools;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* 地区类别表渲染：可编辑的三列表格与行内改值。 */
function renderCatDirRows() {
  const box = $("#orgCatDirRows");
  if (!box) return;
  if (!MLD.shared.catDirRows.length) MLD.shared.catDirRows = catDirSeedRows();
  const head = `<div class="catdir-row catdir-head"><span>${tr("地区类别")}</span><span>${tr("库里该类的文件夹叫什么")}</span><span>${tr("哪些国家码算这一类")}</span><span></span></div>`;
  const body = MLD.shared.catDirRows.map((r, i) => `<div class="catdir-row">
      <input type="text" data-i="${i}" data-k="cat" value="${escapeAttr(r.cat)}" placeholder="${tr("新类别")}">
      <input type="text" data-i="${i}" data-k="dir" value="${escapeAttr(r.dir)}" list="orgCatDirList" placeholder="${tr("选库里文件夹")}">
      <input type="text" data-i="${i}" data-k="codes" value="${escapeAttr(r.codes)}" placeholder="${tr("如 CN,HK")}">
      <button class="mini catdir-del" data-i="${i}" title="${tr("删掉这一类")}">${tr("删除")}</button>
    </div>`).join("");
  const hint = `<div class="catdir-hint">${tr("保存后这张表就是唯一依据：之后版本新增的内置国家码不会自动补回，需要时请手工加一行。")}</div>`;
  box.innerHTML = head + body + hint;
}

// 行内编辑直接写回 MLD.shared.catDirRows，保存时统一收集，不用逐行读 DOM。
function bindCatDirRows() {
  const box = $("#orgCatDirRows");
  if (!box || box.dataset.bound) return;
  box.dataset.bound = "1";
  box.addEventListener("input", (e) => {
    const t = e.target;
    const i = Number(t.getAttribute("data-i"));
    const k = t.getAttribute("data-k");
    if (!k || !MLD.shared.catDirRows[i]) return;
    MLD.shared.catDirRows[i][k] = t.value;
  });
  box.addEventListener("click", (e) => {
    if (!e.target.classList.contains("catdir-del")) return;
    const i = Number(e.target.getAttribute("data-i"));
    MLD.shared.catDirRows.splice(i, 1);
    MLD.tools.renderCatDirRows();
  });
}

MLD.cmd.on("tools.renderCatDirRows", renderCatDirRows);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.tools = MLD.tools || {};
Object.assign(MLD.tools, { bindCatDirRows, renderCatDirRows });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $ } = MLD.dom;
const { esc, api } = MLD.core;
const { tr } = MLD.i18n;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
// ---- 分类层：地区缓存 ----
// 分类规则的文本解析在 09d0（加载早于本段）：parseCategoryLines / categoryLines 直接用 MLD.regions.*。

// 地区缓存单独存一份，避免每次打开设置都请求。
let orgRegionsCache = null;

async function loadRegions(force) {
  const body = $("#orgRegionBody");
  if (!body) return;
  if (orgRegionsCache && !force) { renderRegions(orgRegionsCache); return; }
  try {
    const d = await api("/api/artist-regions");
    orgRegionsCache = d;
    renderRegions(d);
  } catch (e) {
    body.innerHTML = `<span style="color:#b03030">${esc(e.message || tr("读取失败"))}</span>`;
  }
}

function renderRegions(d) {
  const body = $("#orgRegionBody");
  if (!body || !d) return;
  const total = d.total || 0;
  if (!total) {
    body.innerHTML = tr("还没有识别结果。点「识别歌手地区」，会挑一批库里没有分类的艺人去查（每个约一秒），结果存在 {path}。", { path: "<code>data/artist_region.json</code>" });
    return;
  }
  const items = d.items || [];
  const unmapped = d.unmapped || 0;
  const builtin = d.builtin || 0;
  const cats = d.cats || [];
  if (!items.length) {
    body.innerHTML = tr("库里没有需要人工确认的艺人。内置清单 {builtin} 条只在后台参与匹配，不在这里展示。", { builtin }) +
      `<div class="muted" style="font-size:11.5px;margin-top:4px">${tr("点「识别歌手地区」会补查库里还没分类的艺人；查到的结果会出现在这里。")}</div>`;
    return;
  }
  const rows = items.slice(0, 500).map((it) => {
    // 下拉本身已经显示「类别（目录）」，这里只在细分层或未映射时补一行说明。
    const cat = it.category
      ? (it.category.indexOf(" / ") >= 0 ? `<span style="color:#1a7f37">${esc(it.category)}</span>` : "")
      : `<span style="color:#a8720a">${tr("未映射")}</span>`;
    const kind = [it.type, it.gender].filter(Boolean).join(" · ");
    // 下拉里只放用户类别表里的类别名；空值 = 恢复按识别结果自动判。
    const opts = [`<option value="">${tr("自动判定")}</option>`].concat(
      cats.map((c) => {
        const label = c.name && c.name !== c.dir ? `${c.name}（${c.dir}）` : (c.dir || c.name);
        return `<option value="${esc(c.name || c.dir)}"${(c.name === it.base || c.dir === it.base) ? " selected" : ""}>${esc(label)}</option>`;
      })
    ).join("");
    return `<tr><td>${esc(it.name || it.key)}${it.manual ? ` <span class="muted" style="font-size:11px">${tr("手工")}</span>` : ""}</td>` +
      `<td>${esc(it.code || "?")} ${esc(it.area || "")}` +
      (kind ? `<div class="muted" style="font-size:11px">${esc(kind)}</div>` : "") +
      `</td><td>${cat}<div style="margin-top:3px;display:flex;gap:4px;align-items:center">` +
      `<select class="mini-cat" data-regioncat="${esc(it.key)}">${opts}</select>` +
      `<button class="mini" style="white-space:nowrap" data-regionset="${esc(it.key)}">${tr("归类")}</button></div></td>` +
      `<td><button class="mini" style="white-space:nowrap" data-regionforget="${esc(it.key)}">${tr("忘记")}</button></td></tr>`;
  }).join("");
  body.innerHTML = tr("需要你确认的艺人 {total} 位", { total: `<b>${total}</b>` }) +
    (unmapped ? tr("，其中 {n} 位没映射到分类", { n: `<b>${unmapped}</b>` }) : "") +
    (builtin ? tr("；内置清单 {n} 条已在后台匹配，不在此列", { n: `<b>${builtin}</b>` }) : "") +
    (items.length < total ? tr("（下列前 {n} 位）", { n: items.length }) : "") +
    `<table class="org-table" style="margin-top:6px"><thead><tr><th>${tr("艺人")}</th><th>${tr("国家 / 地区")}</th><th>${tr("会落到 / 手工改")}</th><th></th></tr></thead><tbody>${rows}</tbody></table>` +
    `<div class="muted" style="font-size:11.5px;margin-top:4px">${tr("这里只列库里识别到、需要人工确认的艺人。改完点「归类」固定到配置里的 regions.manual，下次识别不会覆盖；选「自动判定」再点归类 = 恢复自动。库里已分好目录的艺人不走这张表。")}</div>`;
}

/* 手工归类：把某位艺人固定到某个类别（清空 = 恢复自动）。 */
async function setRegionCategory(key, cat) {
  const body = $("#orgRegionBody");
  try {
    await api("/api/artist-regions/manual", {
      method: "POST",
      body: JSON.stringify({ artist: key, category: (cat || "").trim() }),
    });
    await loadRegions(true);
  } catch (e) {
    if (body) body.innerHTML = `<span style="color:#b03030">${esc(e.message || tr("归类失败"))}</span>`;
  }
}

async function forgetRegion(key) {
  if (!key) return;
  try {
    await api("/api/artist-regions/forget", { method: "POST", body: JSON.stringify({ artist: key }) });
    await loadRegions(true);
  } catch (e) {
    const body = $("#orgRegionBody");
    if (body) body.innerHTML = `<span style="color:#b03030">${esc(e.message || tr("删除失败"))}</span>`;
  }
}

async function runRegionCheck() {
  const btn = $("#btnRegionCheck");
  const body = $("#orgRegionBody");
  if (btn) { btn.disabled = true; btn.textContent = tr("正在识别…"); }
  try {
    const r = await api("/api/artist-regions/check", { method: "POST", body: "{}" });
    if (body) body.innerHTML = tr("已开始识别。每个艺人约一秒，进度在右下角任务栏看。");
    if (r && r.job) {
      MLD.cmd.run("jobs.watch", r.job, false, () => { orgRegionsCache = null; loadRegions(true); });
    }
  } catch (e) {
    if (body) body.innerHTML = `<span style="color:#b03030">${esc(e.message || tr("启动失败"))}</span>`;
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("识别歌手地区"); }
  }
}

/* 地区识别结果的加载与渲染、手工归类、忘记与批量识别（规则文本解析见 09d0）。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.regions = MLD.regions || {};
Object.assign(MLD.regions, { forgetRegion, loadRegions, renderRegions, runRegionCheck, setRegionCategory });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { api, esc } = MLD.core;
const { fillOrgForm } = MLD.tools;
const { renderIntakeList } = MLD.intake;
const { loadOrgStyle } = MLD.regions;
const { loadRegions } = MLD.regions;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

/* 各工具页初始化与「按源目录分组」的文件夹列表。
   页面开合在 09a1 里，本段加载在其后。 */
async function initOrganizeTool() {
  if (!S.config || S.configLoadFailed) {
    try {
      S.config = await api("/api/config");
      S.configLoadFailed = false;
    } catch (e) { /* 读不到配置时保持上一次回填的值，避免把表单清空 */ }
  }
  fillOrgForm(S.config || {});
  loadOrgStyle(false);
  loadRegions(false);
  renderToolFolders();
  // 整理完成或自动入库后缓存会标过期；不能再无条件复用旧预览，
  // 否则默认删源时旧行还在，点「入库」只会报「源文件不存在」。
  if (S.orgPreviewData && !S.orgPreviewStale) MLD.cmd.run("organize.renderOrganizePreview", S.orgPreviewData);
  else MLD.cmd.run("organize.previewOrganize");
}

function initCueTool() {
  renderToolFolders();
  if (S.cueData) MLD.cmd.run("services.renderCueList", S.cueData);
  else MLD.cmd.run("services.scanCue");
}

// 结果按「源文件所在目录」分组：组织整理看 src，CUE 看 cue 文件本身。
function toolPathOf(it, name) {
  const p = name === "organize" ? (it.src || "") : (it.cue || "");
  const t = p.replace(/\\/g, "/");
  const i = t.lastIndexOf("/");
  return i > 0 ? t.slice(0, i) : t;
}

function toolFolderLabel(p) {
  const t = (p || "").replace(/\\/g, "/");
  return t.slice(t.lastIndexOf("/") + 1) || t || tr("待整理根目录");
}

function toolFilteredItems(data, name) {
  const items = (data && data.items) ? data.items : [];
  const folder = currentToolFolder(name);
  if (!folder) return items;
  return items.filter(it => toolPathOf(it, name) === folder);
}

// 每个工具各自记住选中的文件夹：切到另一个工具再切回来，筛选不会串。
function currentToolFolder(name) {
  const key = name || S.toolPage;
  return (S.toolFolders && S.toolFolders[key]) || "";
}

function setToolFolder(name, folder) {
  if (!S.toolFolders) S.toolFolders = { organize: "", cue: "" };
  S.toolFolders[name] = folder || "";
}

function renderToolFolders() {
  const box = $("#toolTree");
  if (!box) return;
  const name = S.toolPage;
  if (!name) { box.innerHTML = ""; return; }
  if (name === "intake") { renderIntakeList(); return; }
  const data = name === "organize" ? S.orgPreviewData : S.cueData;
  if (!data) {
    box.innerHTML = `<div class="empty">${name === "organize" ? tr("正在读取待整理目录…") : tr("正在扫描 .cue…")}</div>`;
    return;
  }
  if (data.failed) {
    box.innerHTML = `<div class="empty">${name === "organize"
      ? tr("读取失败：检查「整理设置」里的待整理目录与目标库路径。")
      : tr("扫描失败：检查待整理目录是否可读。")}</div>`;
    return;
  }
  const items = (data.items || []).filter(it => name === "organize" || !it.error);
  if (!items.length) {
    box.innerHTML = `<div class="empty">${tr("待整理目录里还没有可处理的内容。")}</div>`;
    return;
  }
  const counts = new Map();
  for (const it of items) {
    const k = toolPathOf(it, name);
    counts.set(k, (counts.get(k) || 0) + 1);
  }
  const folder = currentToolFolder(name);
  let html = `<button class="tool-folder${folder ? "" : " active"}" data-folder="">${tr("全部")}<span class="n">${items.length}</span></button>`;
  Array.from(counts.keys()).sort((a, b) => a.localeCompare(b, "zh")).forEach(k => {
    html += `<button class="tool-folder${folder === k ? " active" : ""}" data-folder="${esc(k)}" title="${esc(k)}">` +
      `${esc(toolFolderLabel(k))}<span class="n">${counts.get(k)}</span></button>`;
  });
  box.innerHTML = html;
}

/* 待整理工作台：各页面初始化与按源目录分组。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.tools = MLD.tools || {};
Object.assign(MLD.tools, { currentToolFolder, initCueTool, initOrganizeTool, renderToolFolders, setToolFolder, toolFilteredItems, toolFolderLabel, toolPathOf });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr, trApiItem } = MLD.i18n;
const { $ } = MLD.dom;
const { api, esc } = MLD.core;
const { renderToolFolders, toolFilteredItems } = MLD.tools;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

/* ---------------- CUE 处理：整轨 → 分轨；一轨一文件 → 补标签 + 改名 ----------------
 * 单 FILE 的 cue 是整轨，按时间点摊开；
 * 多 FILE 的 cue（一轨一个文件）本来就分好了，只按 cue 补标签、改名，文件留在原地，
 * 之后统一走「预览整理」按标签入库。
 */
async function scanCue() {
  const body = $("#cueBody");
  const btn = $("#btnCueScan");
  S.cueData = null;
  renderToolFolders();
  if (body) body.innerHTML = `<div class="hint">${tr("正在扫描待整理目录里的 cue…")}</div>`;
  if (btn) { btn.disabled = true; btn.textContent = tr("扫描中…"); }
  try {
    const d = await api("/api/cue/list");
    renderCueList(d);
  } catch (e) {
    if (body) body.innerHTML = `<div class="hint" style="color:#b03030">${esc(e.message || tr("扫描失败"))}</div>`;
    S.cueData = { items: [], failed: true };
    renderToolFolders();
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("扫描待整理目录"); }
  }
}

function renderCueList(d) {
  const body = $("#cueBody");
  if (!body) return;
  S.cueData = d;
  const all = d.items || [];
  renderToolFolders();
  const items = toolFilteredItems(d, "cue");
  if (!all.length) {
    body.innerHTML = tr("待整理目录里没有 .cue。把「整轨音频 + 同名 cue」放进待整理目录后再扫描。");
    return;
  }
  if (!items.length) {
    body.innerHTML = tr("这个文件夹里没有可处理的 .cue。");
    return;
  }
  let html = '';
  for (const it of items) {
    if (it.error) {
      html += `<div class="hint" style="color:#a8720a">⚠ ${esc(it.name)}：${esc(trApiItem(it))}</div>`;
      continue;
    }
    if (it.mode === "tag") {
      // 一轨一个文件：不分割，补标签 + 改名，原地不动。
      html += `<div class="hint" style="margin-top:8px">${esc(it.name)} · ${esc(it.album || "")}` +
        `${it.artist ? " / " + esc(it.artist) : ""} · <b>${it.tracks}</b> ${tr("轨")} · ` +
        `<span style="color:#2f6b2f">${tr("一轨一个文件，不需要分割")}</span></div>` +
        `<div style="display:flex;gap:8px;align-items:center;margin:4px 0 0">` +
        `<button class="mini" data-cuetag="${esc(it.cue)}">${tr("补标签 + 改名")}</button>` +
        `<span class="hint org-res"></span></div>`;
      continue;
    }
    const audio = (it.audio || "").replace(/\\/g, "/").split("/").pop();
    html += `<div class="hint" style="margin-top:8px">${esc(it.name)} · ${esc(it.album || "")}` +
      `${it.artist ? " / " + esc(it.artist) : ""} · <b>${it.tracks}</b> ${tr("轨")} · ${tr("整轨 {audio}", { audio: esc(audio) })}</div>` +
      `<div style="display:flex;gap:8px;align-items:center;margin:4px 0 0">` +
      `<input class="org-dst cue-out" spellcheck="false" style="flex:1" value="${esc(it.out_dir || "")}" title="${tr("输出目录")}">` +
      `<button class="mini" data-cuesplit="${esc(it.cue)}" data-cueaudio="${esc(it.audio)}">${tr("分割")}</button>` +
      `<span class="hint org-res"></span></div>`;
  }
  body.innerHTML = html;
}

/* CUE 执行（补标签改名、分割与续切）在 09a4a 里，加载晚于本段，运行时取。 */

/* CUE 处理：扫描与列表渲染。 */

MLD.cmd.on("services.renderCueList", renderCueList);
MLD.cmd.on("services.scanCue", scanCue);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.services = MLD.services || {};
Object.assign(MLD.services, { renderCueList, scanCue });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { api, esc } = MLD.core;
const { orgCategoryTablePayload, orgRegionsPayload } = MLD.tools;
const { renderToolFolders, toolFilteredItems } = MLD.tools;
const { orgPreviewMeta } = MLD.organize;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

/* ---------------- 自动整理：只读预览 ----------------
 * 这一步只把「待整理」目录里的文件算成目标路径，不落任何改动。
 * 结果直接铺在设置抽屉里，不弹窗——需要逐行核对规则时，表格比弹窗好用。
 */
/* 整理表单快照：预览、执行、保存共用同一份取值。
   以前预览/执行都只读已保存配置，用户改完目录/模板没点保存就直接预览，看到的是旧配置算的路径，
   只有「删除源文件」来自当前表单，很容易按旧目录搬文件。 */
function orgFormSnapshot() {
  const v = (id, def = "") => { const el = $("#" + id); return el && typeof el.value === "string" ? el.value : def; };
  const c = (id, def) => { const el = $("#" + id); return el ? !!el.checked : def; };
  const cat = orgCategoryTablePayload();
  return {
    inbox: v("cfgOrgInbox").trim(),
    root: v("cfgOrgRoot").trim(),
    template: v("cfgOrgTemplate").trim(),
    overwrite: v("cfgOrgOverwrite", "quality") || "quality",
    delete_source: c("cfgOrgDeleteSource", true),
    reuse_album_dir: c("cfgOrgReuseAlbum", true),
    auto_ingest: c("cfgOrgAutoIngest", false),
    auto_ingest_delay: Math.min(3600, Math.max(30, Number(v("cfgOrgAutoDelay", "120")) || 120)),
    verify_integrity: c("cfgOrgVerifyIntegrity", true),
    ffmpeg_path: v("cfgOrgFfmpegPath").trim(),
    categories: cat.categories,
    // 与保存时同一套取值：预览/执行看到的就是表格当前的样子。
    regions: orgRegionsPayload(),
  };
}

/* 任务失败/取消时的统一文案：别把失败收尾成「结束了，去下一步」。 */
function jobFailText(j, what) {
  const st = (j && j.status) || "error";
  if (st === "cancelled") return tr("{what}已取消，未完成的文件保持原样", { what });
  const err = ((j && j.logs) || []).filter(l => (l.level || l.l) === "error").pop();
  const detail = err ? (err.m || err.message || err.msg || "") : "";
  const base = tr("{what}失败", { what });
  return base + (detail ? tr("：{detail}", { detail }) : tr("（详见任务日志）"));
}

// 预览过期只提示，不立刻重算：用户可能正在改路径/标签，直接重绘会吞掉输入。
let orgPreviewSeq = 0;      // 只让最后一次预览请求生效
let orgStaleMarkSeq = 0;    // 预览在途时被标过期的次数
function orgMarkPreviewStale() {
  // 即使当前还没有预览结果，也要记一次：预览请求可能正好在途，
  // 返回后要靠这个序号判断“计算期间目录变过”，不能再把结果当最新。
  orgStaleMarkSeq++;
  if (!S.orgPreviewData) return;
  S.orgPreviewStale = true;
  const bar = $("#orgPreviewStale");
  if (bar) bar.classList.remove("hidden");
}
function orgClearPreviewStale() {
  S.orgPreviewStale = false;
  const bar = $("#orgPreviewStale");
  if (bar) bar.classList.add("hidden");
}

async function previewOrganize() {
  const body = $("#orgPreviewBody");
  const btn = $("#btnOrgPreview");
  const seq = ++orgPreviewSeq;
  const staleSeq = orgStaleMarkSeq;
  orgClearPreviewStale();
  if (body) body.innerHTML = `<div class="hint">${tr("正在计算目标路径…")}</div>`;
  if (btn) { btn.disabled = true; btn.textContent = tr("计算中…"); }
  try {
    const d = await api("/api/organize/preview", {
      method: "POST",
      body: JSON.stringify({ organize: orgFormSnapshot() }),
    });
    // 用户连点两次或切换参数时，旧请求回来不要覆盖新结果。
    if (seq !== orgPreviewSeq) return;
    S.orgPreviewData = d;
    // 计算期间自动入库可能已经搬走文件；那时不能把“过期”横幅关掉，
    // 否则这份刚算出来的列表会被当成最新结果。
    if (staleSeq === orgStaleMarkSeq) orgClearPreviewStale();
    else orgMarkPreviewStale();
    renderToolFolders();
    MLD.cmd.run("organize.renderOrganizePreview", d);
  } catch (e) {
    if (seq !== orgPreviewSeq) return;
    if (body) body.innerHTML = `<div class="hint" style="color:#b03030">${esc(e.message || tr("预览失败"))}</div>`;
    S.orgPreviewData = { items: [], failed: true };
    renderToolFolders();
  } finally {
    if (seq === orgPreviewSeq && btn) { btn.disabled = false; btn.textContent = tr("预览整理"); }
  }
}

// 手动入库成功后同步本页状态：从预览数据里去掉这一条，并按后端同一套口径
// 重算数字。否则切左侧文件夹时会用旧数据把已入库的行画回来（看着像没入库）。
function orgDropItem(src, deletedSource) {
  const d = S.orgPreviewData;
  if (!d || !Array.isArray(d.items)) return;
  d.items = d.items.filter(x => x.src !== src);
  const s = d.summary || (d.summary = {});
  let ready = 0, warned = 0, uncertain = 0, conflicts = 0;
  for (const it of d.items) {
    if (it.conflict === "unknown") uncertain++;
    else if (it.conflict === "exists" || it.conflict === "dup") conflicts++;
    else if ((it.notes || []).length || it.dir_hint) warned++;
    else ready++;
  }
  s.total = d.items.length;
  s.ready = ready; s.warned = warned; s.uncertain = uncertain; s.conflicts = conflicts;
  // 只有真的删了源文件，待整理目录里的总数才少一首；保留源文件时它下次还会出现。
  if (deletedSource && s.inbox_total != null) s.inbox_total = Math.max(0, s.inbox_total - 1);
  const meta = $("#orgPreviewMeta");
  if (meta) meta.outerHTML = orgPreviewMeta(d, toolFilteredItems(d, "organize").length);
}

// 待整理按「目标专辑目录」分组：同一张专辑的文件一次入库，不用逐首点。
/* 整理预览：表单快照、过期标记、预览请求、行内状态更新。
   判定徽标与专辑分组 key 在 09b4 里，加载晚于本段，统一走 MLD.organize 运行时取。 */

MLD.cmd.on("organize.previewOrganize", previewOrganize);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.organize = MLD.organize || {};
Object.assign(MLD.organize, { jobFailText, orgClearPreviewStale, orgDropItem, orgFormSnapshot, orgMarkPreviewStale, previewOrganize });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr, trApiItem, trJobLog, trServer } = MLD.i18n;
const { $ } = MLD.dom;
const { api, toast } = MLD.core;
const { renderTrackResults } = MLD.library;
const { pollJobs } = MLD.jobs;
const { orgMarkPreviewStale } = MLD.organize;
const { scheduleLibRefresh } = MLD.jobs;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

async function finishWatcher(w, j) {
  if (w.done) return;
  w.done = true;
  S.jobWatchers = (S.jobWatchers || []).filter(x => x !== w);
  if (w.id === S.jobId) {
    const next = MLD.cmd.run("jobs.liveWatchers").find(x => x.last);
    if (next) {
      S.jobId = next.id;
      S.jobKind = next.kind;
      MLD.cmd.run("jobs.renderJob", next.last);
    } else {
      // 没有后继任务时必须清空，否则任何重绘都会把任务条重新顶出来。
      S.jobId = null;
      S.jobKind = "";
    }
  }
  MLD.cmd.run("jobs.syncScanBusy");
  MLD.cmd.run("jobs.syncJobClose");
  const kind = j.kind || w.kind || "";
  // 查询类任务不改曲库，没必要为了渲染弹窗再全量拉一遍曲库。
  if (!["candidates", "album_versions", "album_preview", "artist_aliases", "region"].includes(kind)) {
    await scheduleLibRefresh();
    // 扫描 / 自动入库 / 整理 / CUE 分割或补标签都会改变待整理目录里的文件。
    // 任务收尾后把整理预览标成过期，避免用户回到待整理页还看到切分前的旧行。
    if (["scan", "auto", "watchscan", "resolve", "organize", "cue"].includes(kind)) orgMarkPreviewStale();
    // 修复任务：补抬头这类改动只落在单曲记录上，整库刷新偶尔会慢一拍；
    // 直接按 summary.applied 里的 id 拉最新记录就地刷新，点完立刻能看到问题消失。
    const done = ((j.summary || {}).applied || []).filter(a => a && a.id);
    if (done.length) {
      const ids = Array.from(new Set(done.map(a => a.id)));
      const views = await Promise.all(ids.map(id =>
        api("/api/track?id=" + encodeURIComponent(id)).then(r => r.track).catch(() => null)));
      views.forEach(v => MLD.cmd.run("main.patchLocalTrack", v));
      MLD.cmd.run("main.render");
      if (S.view === "detail") MLD.cmd.run("detail.renderDetail");
      if (S.statKind && S.view === "tracks") renderTrackResults();
    }
  }
  await pollJobs();
  // 自动匹配专辑按静默模式收尾：列表已经随 live_items 逐条刷新，
  // 不再弹「已匹配 X 张」打断操作；只有失败才保留错误提示。
  const quietResolve = kind === "resolve" && (j.status === "done" || j.status === "cancelled");
  if (!w.silent && !quietResolve) {
    let msg = { done: tr("任务完成"), cancelled: tr("任务已取消") }[j.status] || tr("任务失败");
    // 自动匹配：显示成功/未命中数量，未命中保持未匹配（见后端注释）。
    if (kind === "resolve" && (j.status === "done" || j.status === "cancelled")) {
      const sum = j.summary || {};
      const ok = sum.matched || 0, bad = sum.failed || 0;
      msg = tr("已匹配 {ok} 张，{bad} 张未命中；未命中的保持未匹配，可手动选版本或按单曲补缺", { ok, bad });
      if (j.status === "cancelled") msg = tr("已取消匹配（已匹配 {ok} 张已保存）：{msg}", { ok, msg });
    }
    if (j.status === "error") {
      const lastErr = (j.logs || []).filter(l => l.level === "error" || l.l === "error").pop();
      if (lastErr) {
        const detail = trJobLog(lastErr);
        if (detail) msg += tr("：{detail}", { detail });
      } else if (j.stage) msg += tr("：{detail}", { detail: tr(j.stage) });
    }
    toast(msg, j.status === "error" ? "err" : "ok");
  }
  // 查询类任务的完成回调：把 summary 交回调用方渲染弹窗（候选/版本/预览）。
  if (w.onDone) {
    try { w.onDone(j); } catch (e) { console.error(tr("任务完成回调失败"), e); }
  }
}

// 连续 5 次拿不到进度的错误收尾在 08b1a（加载晚于本段），此处只做跟随与收尾。

// 每个任务有独立跟随者，避免后提交的任务清掉前一个任务的进度，
// 也避免查询弹窗等不到自己的 summary 而一直转圈；轮询本身由全局定时器统一发起。
function watchJob(job, silent, onDone) {
  if (!job || !job.id) return;
  const existing = (S.jobWatchers || []).find(w => !w.done && w.id === job.id);
  if (existing) {
    // 页面刷新恢复出来的跟随者没有回调；后续调用方补上，不必重复轮询。
    if (typeof onDone === "function") existing.onDone = onDone;
    // 收尾提示按「最近一次跟随」的意图走：先静默跟随、后又非静默调用同一个任务
    // 时应该能弹提示（反之不该弹），否则行为取决于第一次调用，容易与调用方预期不符。
    if (typeof silent === "boolean") existing.silent = !!silent;
    return;
  }
  const w = { id: job.id, kind: job.kind || "", silent: !!silent,
              onDone: typeof onDone === "function" ? onDone : null,
              done: false, fails: 0, last: job, liveSeen: new Set() };
  S.jobWatchers.push(w);
  S.jobId = job.id;
  S.jobKind = w.kind;
  MLD.cmd.run("jobs.syncScanBusy");
  $("#jobbar").classList.remove("hidden");
  $("#jobbarSlot").classList.remove("hidden");
  MLD.cmd.run("jobs.renderJob", job);
  MLD.cmd.run("jobs.ensureJobPoller");
}

async function cancelJob() {
  if (!S.jobId) return;
  const btn = $("#jobCancel");
  btn.disabled = true;
  btn.textContent = tr("取消中…");
  try {
    const r = await api("/api/job/cancel", { method: "POST", body: JSON.stringify({ id: S.jobId }) });
    const message = r.message_code
      ? trApiItem({ error_code: r.message_code, error_params: r.message_params, error: r.message })
      : (r.message ? trServer(r.message) : tr("已请求取消"));
    toast(message, "ok");
  } catch (e) {
    toast(e.message, "err");
  } finally {
    btn.disabled = false;
    btn.textContent = tr("取消任务");
  }
}

/* 任务跟随者：收尾、启动跟随与取消（错误兜底见 08b1a）。 */
// 任务进度/完成回调的入口，10 个段都在用；登记成命令解除双向依赖。
MLD.cmd.on("jobs.watch", watchJob);

// 任务族内部互相调用，登记成命令后各自只依赖 MLD.cmd。
MLD.cmd.on("jobs.finishWatcher", finishWatcher);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.jobs = MLD.jobs || {};
Object.assign(MLD.jobs, { cancelJob, finishWatcher, watchJob });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { api, toast } = MLD.core;
const { loadLibrary, loadStatus } = MLD.library;
const { orgMarkPreviewStale } = MLD.organize;
const { intakeDraftDirty } = MLD.intake;

/*


 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;
function refreshData() {
  // 并发调用合并成一次；全部拉完再统一重绘，避免扫描完成后统计、专辑、曲目三份数据不同步
  if (MLD.shared.refreshPromise) return MLD.shared.refreshPromise;
  MLD.shared.refreshPromise = Promise.all([loadLibrary(), loadStatus()])
    .then(() => {
      MLD.shared.libStatsSig = JSON.stringify(S.stats || {});
// 被多个动作段当「刷新入口」调用，登记成命令，调用方只依赖 MLD.cmd。
MLD.cmd.on("settings.refreshData", refreshData);

      MLD.cmd.run("main.render");
      if (S.view === "detail") MLD.cmd.run("detail.renderDetail");
      // 顶部「最近入库」的待确认计数要跟着曲库一起更新；但用户正在改路径时
      // 不要整体重绘右侧详情，否则输入框会被重置回原值。
      if (!intakeDraftDirty()) MLD.cmd.run("intake.loadQueue");
    })
    .finally(() => { MLD.shared.refreshPromise = null; });
  return MLD.shared.refreshPromise;
}

// 曲库自动刷新：实时监控与自动刮削是后端自发任务，前端不会跟随它们的进度条，
// 页面开着不动就看不到新入库/补好歌词的歌。定时比对 /api/status 的统计快照，
// 曲目数、缺歌词数等真发生变化时才拉全量曲库重绘，纯查询任务不触发。
async function checkLibraryAutoRefresh() {
  try {
    const d = await api("/api/status");
    const sig = JSON.stringify(d.stats || {});
    if (MLD.shared.libStatsSig === null) { MLD.shared.libStatsSig = sig; return; } // 首次只建基线
    if (sig === MLD.shared.libStatsSig) return;
    // 有写库任务正在跑时跳过：任务结束时 finish() 自己会 refreshData，
    // 避免读到中途态触发多余刷新和误报。自动匹配专辑走 live_items 静默刷新，
    // 也不能在这里弹「曲库已更新」的提示。
    if ((d.running || []).some(j => ["scan", "auto", "watchscan", "resolve"].includes(j.kind))) return;
    // 曲库统计变了，说明后台扫描/自动入库搬过文件：待整理预览可能已经和磁盘
    // 不一致。先标过期，用户下次进入时重算；不要直接覆盖用户正在改的路径。
    orgMarkPreviewStale();
    await refreshData();
    toast(tr("曲库已更新，列表已自动刷新"), "ok");
  } catch (_) { /* 轮询失败静默，下一轮重试 */ }
}
function startLibraryAutoRefresh() {
  // 30 秒一次；页面不可见时浏览器会节流定时器，回来时靠 visibilitychange 补一次。
  setInterval(() => {
    if (document.visibilityState === "visible") checkLibraryAutoRefresh().catch(() => {});
  }, 30000);
}

/* 设置抽屉核心入口：曲库刷新与自动刷新。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.settings = MLD.settings || {};
Object.assign(MLD.settings, { checkLibraryAutoRefresh, refreshData, startLibraryAutoRefresh });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { api } = MLD.core;
const { jobFailText } = MLD.organize;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

/* ---------------- CUE 执行：补标签改名、整轨分割与续切 ----------------
 * 两个动作都把任务交给顶部任务条跟随；失败/取消一律用 jobFailText，
 * 不再说「去入库」，避免引导用户整理一批没写好标签的文件。
 */
async function tagCue(btn) {
  const cue = btn.getAttribute("data-cuetag");
  const row = btn.parentElement;
  const res = row ? row.querySelector(".org-res") : null;
  btn.disabled = true;
  btn.textContent = tr("处理中…");
  if (res) res.textContent = tr("正在按 cue 写标签并改名，进度看顶部任务条");
  try {
    const r = await api("/api/cue/tag", {
      method: "POST",
      body: JSON.stringify({ cue }),
    });
    if (res) res.textContent = tr("已开始，文件留在原目录，补完去点「预览整理」入库");
    MLD.cmd.run("jobs.watch", r.job, false, (j) => {
      // 失败/取消不再说「结束，去入库」：那会引导用户去整理一批没写好标签的文件。
      if (res) res.textContent = j.status === "done"
        ? tr("补标签 + 改名结束：去点「预览整理」按标签入库")
        : jobFailText(j, tr("补标签 + 改名"));
      MLD.cmd.run("services.scanCue");
    });
  } catch (e) {
    btn.disabled = false;
    btn.textContent = tr("补标签 + 改名");
    if (res) res.textContent = e.message || tr("处理失败");
  }
}

async function splitCue(btn, resume) {
  const cue = btn.getAttribute("data-cuesplit");
  const audio = btn.getAttribute("data-cueaudio");
  const row = btn.parentElement;
  const input = row ? row.querySelector(".cue-out") : null;
  const res = row ? row.querySelector(".org-res") : null;
  const out = input ? input.value.trim() : "";
  btn.disabled = true;
  btn.textContent = resume ? tr("续切中…") : tr("分割中…");
  if (res) res.textContent = resume ? tr("正在续切，已存在的同名分轨会跳过") : tr("正在切分，进度看顶部任务条");
  try {
    const r = await api("/api/cue/split", {
      method: "POST",
      body: JSON.stringify({ cue, audio, out_dir: out, resume: !!resume }),
    });
    if (res) res.textContent = tr("已开始，切完会在待整理目录里出现分轨文件");
    MLD.cmd.run("jobs.watch", r.job, false, (j) => {
      // 上次切到一半中断时，输出目录里会留下同名分轨；切分任务会带
      // cue_target_exists 错误码结束，这里给一次「续切」机会。
      if (!resume && j.status === "error" && String(j.message_code || "") === "cue_target_exists") {
        if (res) res.textContent = tr("目录里已有上次切出的分轨");
        btn.disabled = false;
        btn.textContent = tr("分割");
        if (window.confirm(tr("目录里已有上次切出的分轨，是否续切？已存在的同名文件会跳过，只补没切完的。"))) {
          return splitCue(btn, true);
        }
        if (res) res.textContent = tr("已取消：目录里已有同名分轨（可用续切跳过它们）");
        MLD.cmd.run("services.scanCue");
        return;
      }
      if (res) res.textContent = j.status === "done"
        ? tr("切分结束：去点「预览整理」按标签入库")
        : jobFailText(j, resume ? tr("续切") : tr("切分")) + tr("（残缺分轨可先清掉再重切）");
      MLD.cmd.run("services.scanCue");
    });
  } catch (e) {
    const msg = e && e.message ? e.message : "";
    // 同步预检失败时同样按错误码判断，不依赖中文文案。
    if (!resume && e && e.code === "cue_target_exists") {
      btn.disabled = false;
      btn.textContent = tr("分割");
      if (window.confirm(tr("目录里已有上次切出的分轨，是否续切？已存在的同名文件会跳过，只补没切完的。"))) {
        return splitCue(btn, true);
      }
      if (res) res.textContent = tr("已取消：目录里已有同名分轨（可用续切跳过它们）");
      return;
    }
    btn.disabled = false;
    btn.textContent = tr("分割");
    if (res) res.textContent = msg || tr("分割失败");
  }
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.services = MLD.services || {};
Object.assign(MLD.services, { splitCue, tagCue });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr, trOrganizeNote, trResponseWarning } = MLD.i18n;
const { $ } = MLD.dom;
const { api, toast } = MLD.core;
const { orgDropItem, previewOrganize } = MLD.organize;
const { orgAlbumKey, orgCanPlace } = MLD.organize;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;
// 分组 key / 可入库判定在 09b4 里，加载晚于本段，运行时再取。

/* 自动整理的单条 / 整张执行：提交前确认，结果逐行回写。 */
/* 手动入库：单条确认。目标路径以输入框里的为准，服务端会再校验
 * 「在库内 / 扩展名一致 / 源存在」；覆盖需要显式确认，只影响这一条。
 */
async function organizeOne(src, dst, overwrite, row) {
  const res = row ? row.querySelector(".org-res") : null;
  const btn = row ? row.querySelector("[data-orgsrc]") : null;
  const del = $("#cfgOrgDeleteSource") ? $("#cfgOrgDeleteSource").checked : true;
  if (btn) btn.disabled = true;
  if (res) { res.style.color = ""; res.textContent = tr("入库中…"); }
  try {
    const d = await api("/api/organize/one", {
      method: "POST",
      body: JSON.stringify({ src, dst, overwrite: !!overwrite, delete_source: del }),
    });
    if (d && d.status === "placed") {
      const extra = d.sidecars ? tr("，随行 {n} 个", { n: d.sidecars }) : "";
      if (res) res.textContent = tr("已入库") + extra;
      // 成功就移除这一行，避免同一首被点两次
      if (row) row.remove();
      // 预览数据也要同步：否则切左侧文件夹时旧数据会把这一行画回来。
      orgDropItem(src, del);
      if (d.integrity_warning) {
        toast(trResponseWarning(d, "integrity"), "warn");
      }
      // 文件已落位但账本没保存 = 这次入库没有撤销记录，不能说「完全成功」。
      // d.ledger_warning 只含原因（后端不再带「文件已入库，但」），这里统一补语气。
      if (d.ledger_warning) {
        toast(tr("已入库，但{warning}", { warning: trResponseWarning(d, "ledger") }), "warn");
      }
      // 手动入库会进待确认队列，侧栏数字要立刻更新。
      MLD.cmd.run("intake.loadQueue");
      return;
    }
    const why = (d && (trOrganizeNote(d) || d.status)) || tr("未入库");
    if (res) { res.style.color = "#a8720a"; res.textContent = tr("未入库：{why}", { why }); }
    if (btn) btn.disabled = false;
  } catch (err) {
    if (res) { res.style.color = "#c0392b"; res.textContent = tr("入库失败：{error}", { error: (err && err.message) || err }); }
    if (btn) btn.disabled = false;
  }
}

// 整张专辑入库：只处理目标路径可算、不会覆盖同名文件的行；缺标签/冲突跳过。
async function organizeAlbum(key, label, btn) {
  const all = ((S.orgPreviewData && S.orgPreviewData.items) || []).filter(it => orgAlbumKey(it) === key);
  const ok = all.filter(it => orgCanPlace(it));
  const skip = all.length - ok.length;
  if (!ok.length) {
    toast(tr("这张专辑没有可直接入库的曲目：先补标签或处理同名冲突"), "warn");
    return;
  }
  const del = $("#cfgOrgDeleteSource") ? $("#cfgOrgDeleteSource").checked : true;
  const ask = tr("整张入库「{label}」\n\n可入库 {n} 首{skipPart}。", {
    label,
    n: ok.length,
    skipPart: skip ? tr("，跳过 {skip} 首（缺标签或同名冲突）", { skip }) : "",
  })
    + (del ? tr("校验通过后会删除源文件（可在「最近入库」撤销）。") : tr("源文件保留。"))
    + tr("\n\n继续？");
  if (!window.confirm(ask)) return;
  if (btn) { btn.disabled = true; btn.textContent = tr("入库中 {done}/{total}", { done: 0, total: ok.length }); }
  let done = 0, fail = 0, warn = 0;
  let firstErr = "", firstWarn = "";
  for (const it of ok) {
    const rowBtn = Array.from(document.querySelectorAll("[data-orgsrc]"))
      .find(b => b.getAttribute("data-orgsrc") === it.src);
    const row = rowBtn ? rowBtn.closest("tr") : null;
    // 批量入库也按用户当场改过的目标路径走，不能用预览时的旧值把改动吞了。
    const dstInput = row ? row.querySelector(".org-dst") : null;
    const dst = dstInput ? dstInput.value.trim() : it.dst;
    if (!dst) { fail++; if (!firstErr) firstErr = tr("目标路径为空"); continue; }
    try {
      const d = await api("/api/organize/one", {
        method: "POST",
        body: JSON.stringify({ src: it.src, dst, overwrite: false, delete_source: del }),
      });
      if (d && d.status === "placed") {
        done++;
        if (d.integrity_warning || d.ledger_warning) {
          warn++;
          if (!firstWarn) firstWarn = trResponseWarning(d, "integrity") || trResponseWarning(d, "ledger");
        }
        if (row) row.remove();
        orgDropItem(it.src, del);
      } else {
        fail++;
        if (!firstErr) firstErr = (d && (trOrganizeNote(d) || d.status)) || tr("未入库");
      }
    } catch (e) {
      fail++;
      if (!firstErr) firstErr = (e && e.message) || tr("请求失败");
    }
    if (btn) btn.textContent = tr("入库中 {done}/{total}", { done: done + fail, total: ok.length });
  }
  if (btn) btn.textContent = tr("整张入库");
  MLD.cmd.run("intake.loadQueue");
  const failPart = fail ? tr("，失败 {n} 首（{error}）", { n: fail, error: firstErr }) : "";
  const warnPart = warn ? tr("，{n} 首已入库但有警告：{warning}", { n: warn, warning: firstWarn }) : "";
  const skipPart = skip ? tr("，跳过 {n} 首", { n: skip }) : "";
  toast(tr("「{label}」入库完成：成功 {done} 首{failPart}{warnPart}{skipPart}", {
    label, done, failPart, warnPart, skipPart,
  }), fail || warn ? "warn" : "ok");
  // 重新算一遍预览，避免分组头统计和行数对不上。
  previewOrganize();
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.organize = MLD.organize || {};
Object.assign(MLD.organize, { organizeAlbum, organizeOne });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $ } = MLD.dom;
const { esc, api } = MLD.core;
const { tr } = MLD.i18n;
const { orgFormSnapshot, jobFailText, previewOrganize, orgClearPreviewStale } = MLD.organize;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
const S = MLD.state;
/* ---------------- 自动整理：执行 ----------------
 * 「开始整理」是这次唯一会真正动文件的入口。提交前必须确认，因为一旦勾了
 * 删源，文件就不在原处了（虽然可从「最近入库」撤销）。
 */

async function runOrganize() {
  const body = $("#orgRunBody");
  const btn = $("#btnOrgRun");
  const snap = orgFormSnapshot();
  const del = snap.delete_source;
  // 确认框里直接写本次真正生效的目录和模板，避免「以为按新配置搬，其实按旧的」。
  const scope = tr("本次生效：待整理 {inbox} → 音乐库 {root}；模板 {template}。\n\n", {
    inbox: snap.inbox || tr("（未填）"),
    root: snap.root || tr("（未填）"),
    template: snap.template || tr("（默认）"),
  });
  const ask = scope + (del
    ? tr("将把「待整理」目录里的文件复制到音乐库，逐个校验可读后才删除源文件。\n\n每一条落位都会记进「最近入库」，可随时撤销。是否继续？")
    : tr("将把「待整理」目录里的文件复制到音乐库，源文件保留。是否继续？"));
  if (!window.confirm(ask)) return;
  if (body) body.innerHTML = "";
  if (btn) { btn.disabled = true; btn.textContent = tr("提交中…"); }
  try {
    const d = await api("/api/organize/run", {
      method: "POST",
      body: JSON.stringify({ delete_source: del, organize: snap }),
    });
    if (d && d.job) {
      if (body) body.innerHTML = `<div class="hint">${tr("已开始整理，进度见底部任务条；完成后这里会给出统计。")}</div>`;
      MLD.cmd.run("jobs.watch", d.job, false, (j) => {
        if (body) {
          body.innerHTML = j.status === "done"
            ? orgRunSummary(j)
            : `<div class="hint" style="color:#a8720a">${esc(jobFailText(j, tr("整理")))}</div>`;
        }
        // 文件已经被搬走（删源时源文件也不在了）。旧预览里的行不能再点，
        // 清掉缓存并重算一次，目录分组/数量才和磁盘一致。
        S.orgPreviewData = null;
        orgClearPreviewStale();
        MLD.cmd.run("intake.loadQueue");
        if (S.toolPage === "organize") previewOrganize();
      });
    }
  } catch (e) {
    if (body) body.innerHTML = `<div class="hint" style="color:#b03030">${esc(e.message || tr("提交失败"))}</div>`;
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("开始整理"); }
  }
}

function orgRunSummary(j) {
  const s = (j && j.summary) || {};
  const fail = (s.failed || 0) + (s.unknown || 0);
  const color = fail > 0 ? "color:#a8720a" : "";
  return `<div class="hint" style="${color}">${tr("落位 {placed} 首，跳过 {skipped} 首，失败 {failed} 首，待确认 {unknown} 首。明细见「最近入库」。", {
    placed: s.placed || 0,
    skipped: s.skipped || 0,
    failed: s.failed || 0,
    unknown: s.unknown || 0,
  })}</div>`;
}

/* 执行侧出口：只把真正动文件的入口挂到 MLD.organize。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.organize = MLD.organize || {};
Object.assign(MLD.organize, { orgRunSummary, runOrganize });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { esc } = MLD.core;
const { currentToolFolder, toolFilteredItems, toolFolderLabel } = MLD.tools;
const { orgAlbumKey, orgAlbumLabel, orgBadge, orgCanPlace, orgPreviewMeta } = MLD.organize;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;
// 判定徽标/分组 key 在 09b4 里，加载晚于本段，统一走 MLD.organize 运行时取。

function renderOrganizePreview(d) {
  const body = $("#orgPreviewBody");
  if (!body) return;
  S.orgPreviewData = d;
  const all = d.items || [];
  const items = toolFilteredItems(d, "organize");
  const s = d.summary || {};
  const name = (p) => {
    const t = (p || "").replace(/\\/g, "/");
    return t.slice(t.lastIndexOf("/") + 1);
  };
  let html = orgPreviewMeta(d, items.length);
  for (const w of (d.warnings || [])) {
    html += `<div class="hint" style="color:#a8720a">⚠ ${esc(w)}</div>`;
  }
  const folder = currentToolFolder("organize");
  if (folder) {
    html += `<div class="hint" style="font-size:12.5px">${tr("当前文件夹：{folder} · {n} 首", { folder: esc(toolFolderLabel(folder)), n: items.length })}</div>`;
  }
  if (!all.length) {
    body.innerHTML = html + `<div class="hint">${tr("待整理目录里没有可整理的音频文件。")}</div>`;
    return;
  }
  if (!items.length) {
    body.innerHTML = html + `<div class="hint">${tr("这个文件夹里没有可整理的音频。")}</div>`;
    return;
  }
  html += `<table class="org-table"><thead><tr><th style="width:20%">${tr("源文件")}</th><th>${tr("目标路径（可改）")}</th><th style="width:13%">${tr("判定")}</th><th style="width:15%">${tr("操作")}</th></tr></thead><tbody>`;
  // 按专辑分组：组头一行显示整张统计与「整张入库」，下面仍是可逐条改的明细。
  const shown = items.slice(0, 200);
  const groups = [];
  const groupIndex = new Map();
  for (const it of shown) {
    const key = orgAlbumKey(it);
    let g = groupIndex.get(key);
    if (!g) {
      g = { key, label: orgAlbumLabel(it), items: [], ok: 0, skip: 0 };
      groupIndex.set(key, g);
      groups.push(g);
    }
    g.items.push(it);
    if (orgCanPlace(it)) g.ok++; else g.skip++;
  }
  for (const g of groups) {
    html += `<tr class="org-album-row"><td colspan="4" style="background:rgba(127,127,127,.07);padding:8px 10px">`
      + `<b>${esc(g.label)}</b> <span class="hint" style="font-size:12px">${tr("共 {n} 首 · 可入库 {ok}", { n: g.items.length, ok: g.ok })}${g.skip ? tr(" · 跳过 {n}", { n: g.skip }) : ""}</span>`
      + `<button class="mini" style="margin-left:10px" data-orgalbum="${esc(g.key)}" data-orgalbumname="${esc(g.label)}"${g.ok ? "" : " disabled"}>${tr("整张入库")}</button>`
      + (g.items.length > 1
        ? `<button class="mini" style="margin-left:6px" data-orgalbumtag="${esc(g.key)}" data-orgalbumtaglabel="${esc(g.label)}">${tr("批量改标签")}</button>`
        : "")
      + `</td></tr>`;
    for (const it of g.items) {
      // 冲突原因和标签缺项是两件事，都要显示：以前 reason 把 notes 顶掉，
      // 撞了同名文件的行就看不到「标签缺专辑/艺人/标题」。
      const notes = (it.notes || []).length ? (it.notes || []).join("；") : "";
      const noteText = [it.reason, notes].filter(Boolean).join("；");
      const note = noteText
        ? `<div class="hint" style="font-size:11.5px;margin-top:2px">${esc(noteText)}</div>`
        : "";
      // 目录重名比文件重名更隐蔽：库里同一张专辑已经有目录，模板只是年份写法不同，
      // 整理完就变成两个目录。这里必须显式提示，不能靠用户自己发现。
      const hint = it.dir_hint ? `<div class="hint" style="font-size:11.5px;margin-top:2px;color:#a8720a">⚠ ${esc(it.dir_hint)}</div>` : "";
      // 复用了库里已有目录：这是「好事」，但用户得知道文件没进按模板算出的新目录。
      const reuse = it.reused
        ? `<div class="hint" style="font-size:11.5px;margin-top:2px;color:#2f7a3e">${tr("已复用库里已有目录「{dir}」", { dir: esc(it.reused) })}</div>`
        : "";
      // 随行文件：歌词与封面会跟着一起进库。提前写出来，免得入完发现「怎么没有封面」。
      const side = (it.lyric || it.cover)
        ? `<div class="hint" style="font-size:11.5px;margin-top:2px;color:#3a6ba5">${tr("随行：{list}", {
          list: [it.lyric ? tr("歌词 {name}", { name: it.lyric }) : "", it.cover ? tr("封面 {name}", { name: it.cover }) : ""].filter(Boolean).map(esc).join(" · "),
        })}</div>`
        : "";
      // 手动入库：路径是输入框，人可以直接改（比如标签算出来的专辑名不对，
      // 但你知道该放哪）。改完点「入库」按你给的路径走，服务端还会再校验一次。
      // blocked 优先于冲突：缺标题/专辑/艺人会落到「未知…」目录，哪怕目标正好
      // 撞了同名文件也不给入库入口，只留「改标签」。
      const blocked = !!it.blocked || it.conflict === "unknown" || it.conflict === "dup";
      const exists = it.conflict === "exists";
      const btn = blocked
        ? `<button class="mini" disabled title="${tr("先点左侧「改标签」补齐缺失项")}">${tr("需先修正")}</button>`
        : `<button class="mini" data-orgsrc="${esc(it.src)}" data-orgov="${exists ? 1 : 0}">${exists ? tr("覆盖入库") : tr("入库")}</button>`;
      html += `<tr><td>${esc(name(it.src))}</td>`
        + `<td><input class="org-dst" spellcheck="false" value="${esc(it.dst)}"${blocked ? " readonly" : ""}>${side}${note}${hint}${reuse}<div class="hint org-res"></div></td>`
        + `<td>${orgBadge(it)}</td><td class="org-ops">`
        + `<button class="mini" data-orgtag="${esc(it.src)}">${tr("改标签")}</button>${btn}</td></tr>`;
    }
  }
  html += '</tbody></table>';
  if (items.length > 200) html += `<div class="hint">${tr("表格只显示前 200 首，本次共 {n} 首。", { n: items.length })}</div>`;
  if (s.truncated) html += `<div class="hint">${tr("待整理目录里的文件超过预览上限，只算了一部分。")}</div>`;
  body.innerHTML = html;
}

/* 整理预览表格：分组、判定徽标、逐行路径与操作入口。 */

MLD.cmd.on("organize.renderOrganizePreview", renderOrganizePreview);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.organize = MLD.organize || {};
Object.assign(MLD.organize, { renderOrganizePreview });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { apiErrTexts, tr } = MLD.i18n;
const { $ } = MLD.dom;
const { api, esc, toast } = MLD.core;
const { hideModal, showModal } = MLD.ui;
const { previewOrganize } = MLD.organize;
const { orgAlbumKey } = MLD.organize;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;
// 分组 key 在 09b4 里，加载晚于本段，运行时再取。
// 单行改标签在 09b3a 里，加载晚于本段，运行时再取。

/* 同一张专辑批量改公共标签：专辑名、专辑艺人、年份、碟号等一次写进整组。
 * 标题和音轨号是每首独立的，不在这里批量覆盖；需要时仍用行内「改标签」。
 * 留空的字段表示不改，避免把合辑里不同的演唱者强行统一。 */
function openOrgAlbumTagEditor(key, label) {
  const all = ((S.orgPreviewData && S.orgPreviewData.items) || []).filter(it => orgAlbumKey(it) === key);
  if (!all.length) {
    toast(tr("这组预览已经过期，请重新预览后再改"), "warn");
    return;
  }
  const first = all[0] || {};
  const val = (x) => esc(x == null ? "" : String(x));
  let coverData = "";
  showModal(tr("批量修改标签"), tr("{label} · {n} 首", { label, n: all.length }), `
    <div class="hint">${tr("下面填了值的字段会写入这组全部 {n} 首；留空表示保持每首原样。同一张专辑的艺术家、专辑艺术家、专辑名和图片通常一致，可以在这里一次改好；标题和音轨号仍按每首保留。", { n: all.length })}</div>
    <div class="tag-form">
      <label class="vfield"><span class="vlabel">${tr("艺术家")}</span><input id="orgBatchArtist" type="text" placeholder="${val(first.artist)}"></label>
      <label class="vfield"><span class="vlabel">${tr("专辑艺术家")}</span><input id="orgBatchAlbumArtist" type="text" placeholder="${val(first.album_artist || first.artist)}"></label>
      <label class="vfield wide"><span class="vlabel">${tr("专辑名")}</span><input id="orgBatchAlbum" type="text" placeholder="${val(first.album)}"></label>
      <label class="vfield"><span class="vlabel">${tr("年份")}</span><input id="orgBatchYear" type="text" placeholder="${tr("如 {year}，留空不改", { year: val(first.year || 2024) })}"></label>
      <label class="vfield"><span class="vlabel">${tr("碟号")}</span><input id="orgBatchDisc" type="text" placeholder="${tr("如 {disc}，留空不改", { disc: val(first.disc || 1) })}"></label>
      <label class="vfield"><span class="vlabel">${tr("流派")}</span><input id="orgBatchGenre" type="text" placeholder="${tr("留空不改")}"></label>
      <label class="vfield wide"><span class="vlabel">${tr("专辑图片")}</span><input id="orgBatchCover" type="file" accept="image/*"><span id="orgBatchCoverName" class="hint" style="font-size:12px"></span></label>
    </div>
    <img id="orgBatchCoverPreview" alt="${tr("新封面预览")}" style="display:none;max-width:140px;max-height:140px;margin-top:8px;border-radius:6px">
    <div class="hint" style="margin-top:8px">${tr("保存后会直接改写这些源文件的标签和封面，然后自动重新预览；目标路径按新标签重算。不选封面就保持每首原封面。")}</div>`,
  `<button class="btn ghost" id="orgBatchTagCancel">${tr("取消")}</button><button class="btn primary" id="orgBatchTagSave">${tr("保存到整组")}</button>`);
  $("#orgBatchTagCancel").addEventListener("click", () => hideModal());
  $("#orgBatchCover").addEventListener("change", () => {
    const f = $("#orgBatchCover").files[0];
    const p = $("#orgBatchCoverPreview");
    const name = $("#orgBatchCoverName");
    coverData = "";
    if (p) { p.style.display = "none"; p.removeAttribute("src"); }
    if (name) name.textContent = "";
    if (!f) return;
    if (!f.type || !f.type.startsWith("image/")) {
      toast(tr("请选择图片文件"), "warn");
      $("#orgBatchCover").value = "";
      return;
    }
    if (f.size > 12 * 1024 * 1024) {
      toast(tr("封面原图不能超过 12 MB"), "warn");
      $("#orgBatchCover").value = "";
      return;
    }
    const fr = new FileReader();
    fr.onload = () => {
      coverData = String(fr.result || "");
      if (p) { p.src = coverData; p.style.display = "block"; }
      if (name) name.textContent = f.name;
    };
    fr.onerror = () => toast(tr("读取封面图片失败"), "err");
    fr.readAsDataURL(f);
  });
  $("#orgBatchTagSave").addEventListener("click", async () => {
    const btn = $("#orgBatchTagSave");
    const fields = {
      artist: $("#orgBatchArtist").value.trim(),
      album_artist: $("#orgBatchAlbumArtist").value.trim(),
      album: $("#orgBatchAlbum").value.trim(),
      year: $("#orgBatchYear").value.trim(),
      disc: $("#orgBatchDisc").value.trim(),
      genre: $("#orgBatchGenre").value.trim(),
    };
    const body = { srcs: all.map(it => it.src) };
    let n = 0;
    for (const [k, v] of Object.entries(fields)) {
      if (v) { body[k] = v; n++; }
    }
    if (!n) {
      if (!coverData) {
        toast(tr("所有字段都是空的：至少填一项标签或选一张封面"), "warn");
        return;
      }
    }
    if (coverData) body.cover_data = coverData;
    btn.disabled = true;
    try {
      const d = await api("/api/organize/tags/batch", { method: "POST", body: JSON.stringify(body) });
      const updated = (d && d.updated) || 0;
      const failed = (d && d.failed) || 0;
      if (!updated) {
        const why = apiErrTexts(d, 3).join("；") || tr("没有文件写入成功");
        toast(tr("批量改标签失败：{why}", { why }), "err");
        btn.disabled = false;
        return;
      }
      hideModal();
      if (failed) toast(tr("已更新 {updated} 首，{failed} 首失败：{why}", {
        updated, failed, why: apiErrTexts(d, 2).join("；"),
      }), "warn");
      else toast(tr("已更新 {n} 首的标签/封面，正在按新标签重新预览", { n: updated }));
      previewOrganize();
    } catch (e) {
      btn.disabled = false;
      toast(e.message || tr("批量保存标签失败"), "err");
    }
  });
}

/* 待整理源文件改标签：整组批量写入（单行编辑见 09b3a）。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.organize = MLD.organize || {};
Object.assign(MLD.organize, { openOrgAlbumTagEditor });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { api, esc, toast } = MLD.core;
const { hideModal, showModal } = MLD.ui;
const { previewOrganize } = MLD.organize;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

/* 待整理目录里的文件还不在库里，走不了库内批量改标签；
 * 这里直接写源文件的标签，保存后自动重新预览，目标路径按新标签重算。 */
function openOrgTagEditor(src) {
  const it = ((S.orgPreviewData && S.orgPreviewData.items) || []).find(x => x.src === src);
  if (!it) {
    toast(tr("这条预览已经过期，请重新预览后再改"), "warn");
    return;
  }
  const val = (x) => esc(x == null ? "" : String(x));
  const base = it.src.replace(/\\/g, "/").split("/").pop() || it.src;
  showModal(tr("修改标签"), base, `
    <div class="hint">${tr("只改这个文件的标签，不动它当前的位置；保存后会自动重新预览，目标路径按新标签重算。框里的值可能是自动推断出来的（文件名、目录名、专辑艺人），确认无误可直接采用。")}</div>
    <div class="tag-form">
      <label class="vfield wide"><span class="vlabel">${tr("标题")}</span><input id="orgTagTitle" type="text" value="${val(it.title)}"></label>
      <label class="vfield"><span class="vlabel">${tr("演唱者")}</span><input id="orgTagArtist" type="text" value="${val(it.artist)}"></label>
      <label class="vfield"><span class="vlabel">${tr("专辑艺人")}</span><input id="orgTagAlbumArtist" type="text" value="${val(it.album_artist || it.artist)}"></label>
      <label class="vfield wide"><span class="vlabel">${tr("专辑")}</span><input id="orgTagAlbum" type="text" value="${val(it.album)}"></label>
      <label class="vfield"><span class="vlabel">${tr("年份")}</span><input id="orgTagYear" type="text" placeholder="${tr("如 2004，留空清除")}" value="${val(it.year)}"></label>
      <label class="vfield"><span class="vlabel">${tr("音轨号")}</span><input id="orgTagTrack" type="text" placeholder="${tr("如 03，留空清除")}" value="${val(it.track)}"></label>
      <label class="vfield"><span class="vlabel">${tr("碟号")}</span><input id="orgTagDisc" type="text" placeholder="${tr("如 1，留空清除")}" value="${val(it.disc)}"></label>
    </div>`,
  `<button class="btn ghost" id="orgTagCancel">${tr("取消")}</button><button class="btn primary" id="orgTagSave">${tr("保存标签")}</button>`);
  $("#orgTagCancel").addEventListener("click", () => hideModal());
  $("#orgTagSave").addEventListener("click", async () => {
    const btn = $("#orgTagSave");
    btn.disabled = true;
    const body = {
      src: it.src,
      title: $("#orgTagTitle").value.trim(),
      artist: $("#orgTagArtist").value.trim(),
      album_artist: $("#orgTagAlbumArtist").value.trim(),
      album: $("#orgTagAlbum").value.trim(),
      year: $("#orgTagYear").value.trim(),
      track: $("#orgTagTrack").value.trim(),
      disc: $("#orgTagDisc").value.trim(),
    };
    try {
      await api("/api/organize/tags", { method: "POST", body: JSON.stringify(body) });
      hideModal();
      toast(tr("标签已保存，正在按新标签重新预览"));
      previewOrganize();
    } catch (e) {
      btn.disabled = false;
      toast(e.message || tr("保存标签失败"), "err");
    }
  });
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.organize = MLD.organize || {};
Object.assign(MLD.organize, { openOrgTagEditor });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr, trOrganizeNote } = MLD.i18n;
const { $ } = MLD.dom;
const { api, toast } = MLD.core;
const { startJob } = MLD.actions;
const { renderToolFolders } = MLD.tools;
const { renderIntakeList, renderIntakeScopeTabs } = MLD.intake;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

function initIntakeTool() {
  renderToolFolders();
  renderIntakeScopeTabs();
  // 进入页面先丢掉上一次的局部缓存：不在页面时只拉 1 条用于计数，
  // 直接拿它渲染会把完整队列画成一首。
  S.intakeQueue = undefined;
  S.intakeOffset = 0;
  S.intakeHasMore = false;
  S.intakeTotal = 0;
  renderIntakeList();
  MLD.cmd.run("intake.renderIntakeDetail");
  MLD.cmd.run("intake.loadQueue");
}

function setIntakeScope(scope) {
  const next = scope === "confirmed" ? "confirmed" : "pending";
  if (S.intakeScope === next) return;
  S.intakeScope = next;
  S.intakeSel = null;
  S.intakeQueue = undefined;
  S.intakeOffset = 0;
  S.intakeHasMore = false;
  S.intakeTotal = 0;
  renderIntakeScopeTabs();
  renderIntakeList();
  MLD.cmd.run("intake.renderIntakeDetail");
  MLD.cmd.run("intake.loadQueue");
}

function intakeResBox() { return $("#intakeRes"); }

async function saveIntakePath(it) {
  const input = $("#intakeDst");
  const res = intakeResBox();
  const dst = input ? input.value.trim() : "";
  if (!dst) { if (res) { res.style.color = "#c0392b"; res.textContent = tr("路径不能为空"); } return; }
  if (dst === it.dst) { if (res) { res.style.color = ""; res.textContent = tr("路径没有变化"); } return; }
  const ask = tr("把这首歌从\n{src}\n移动到\n{dst}\n\n歌词会一起移动，库里已有同名文件时不会覆盖。确定？", { src: it.dst, dst });
  if (!window.confirm(ask)) return;
  if (res) { res.style.color = ""; res.textContent = tr("移动中…"); }
  try {
    const d = await api("/api/intake/move", { method: "POST", body: JSON.stringify({ id: it.id, dst }) });
    if (!d || d.status !== "placed") {
      if (res) { res.style.color = "#a8720a"; res.textContent = tr("未移动：{why}", { why: (d && (trOrganizeNote(d) || d.status)) || tr("未知原因") }); }
      return;
    }
    toast(tr("已移动，正在重新扫描曲库更新索引"));
    await MLD.cmd.run("intake.loadQueue");
    triggerIntakeScan();
  } catch (e) {
    // 错误提示必须用 toast：#intakeRes 会被随后的 renderIntakeDetail 整体重建，
    // 写在节点上的文字会瞬间消失。
    const msg = (e && e.message) || String(e);
    if (Number(e && e.status) === 409) {
      toast(msg, "warn");
    } else {
      toast(tr("移动失败：{error}", { error: msg }), "err");
    }
    await MLD.cmd.run("intake.loadQueue");
  }
}

function triggerIntakeScan() {
  // 移动/改标签后曲库索引还指着旧路径或旧标签，必须重扫一次才对得上。
  if (typeof startJob !== "function") return;
  startJob(api("/api/scan", { method: "POST", body: JSON.stringify({ bi: S.bi || "std" }) }), tr("扫描曲库"));
}

/* 最近入库动作：初始化、范围切换、保存新路径与重扫。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.intake = MLD.intake || {};
Object.assign(MLD.intake, { initIntakeTool, saveIntakePath, setIntakeScope, triggerIntakeScan });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $, $$ } = MLD.dom;
const { initCueTool, initOrganizeTool } = MLD.tools;
const { initIntakeTool } = MLD.intake;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

/* ---------------- 待整理工作台 ----------------
 * 自动整理 / CUE 分割从设置抽屉搬到左侧「待整理」下，各自一个页面：
 * 左侧列出结果按源目录分组的文件夹，右侧顶部是操作按钮，下面是所选文件夹的列表。
 * 各页面的初始化在 09a1a 里，加载晚于本段，统一走 MLD.tools 运行时取。
 */
const TOOL_PAGES = {
  organize: {
    title: tr("待整理"),
    sub: tr("待整理目录里的歌曲按标签算出目标路径，预览确认后再入库；参数在设置里。"),
  },
  cue: {
    title: tr("CUE 分割"),
    sub: tr("扫描待整理目录里的整轨 + .cue，切成逐轨 FLAC 后再去自动整理入库。"),
  },
  intake: {
    title: tr("最近入库"),
    sub: tr("自动整理刚放进库里、还没确认的曲目：左边选一条，右边改路径或标签，确认无误点标记。"),
  },
};

function openToolPage(name) {
  const meta = TOOL_PAGES[name];
  if (!meta) return;
  S.toolPage = name;
  document.body.classList.add("tool-mode");
  $("#mainView").classList.add("hidden");
  $("#toolView").classList.remove("hidden");
  const toolbar = document.querySelector(".toolbar.menu");
  if (toolbar) toolbar.classList.add("hidden");
  $("#mainSearch").classList.add("hidden");
  const pf = $("#pageFoot");
  if (pf) pf.classList.add("hidden");
  $("#tree").classList.add("hidden");
  $("#toolTree").classList.remove("hidden");
  $$("#sideTabs .side-tab, #toolTabs .side-tab").forEach(b => b.classList.remove("active"));
  $$(".side-tab[data-tool]").forEach(b => b.classList.toggle("active", b.getAttribute("data-tool") === name));
  $("#toolTitle").textContent = meta.title;
  $("#toolSub").textContent = meta.sub;
  const org = name === "organize";
  const cue = name === "cue";
  const intake = name === "intake";
  $("#toolOrganize").classList.toggle("hidden", !org);
  $("#toolCue").classList.toggle("hidden", !cue);
  $("#toolIntake").classList.toggle("hidden", !intake);
  $("#btnToolCfg").classList.toggle("hidden", !org);
  $("#btnOrgPreview").classList.toggle("hidden", !org);
  $("#btnOrgRun").classList.toggle("hidden", !org);
  $("#btnCueScan").classList.toggle("hidden", !cue);
  const btnIntakeReload = $("#btnIntakeReload");
  if (btnIntakeReload) btnIntakeReload.classList.toggle("hidden", !intake);
  if (intake) initIntakeTool();
  else if (org) initOrganizeTool();
  else initCueTool();
}

function closeToolPage() {
  if (!S.toolPage) return;
  S.toolPage = null;
  document.body.classList.remove("tool-mode");
  $("#toolView").classList.add("hidden");
  $("#mainView").classList.remove("hidden");
  const toolbar = document.querySelector(".toolbar.menu");
  if (toolbar) toolbar.classList.remove("hidden");
  $("#toolTree").classList.add("hidden");
  $("#tree").classList.remove("hidden");
  $$(".side-tab[data-tool]").forEach(b => b.classList.remove("active"));
  MLD.cmd.run("main.render");
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.tools = MLD.tools || {};
Object.assign(MLD.tools, { TOOL_PAGES, closeToolPage, openToolPage });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { api, esc, toast } = MLD.core;
const { hideModal, showModal } = MLD.ui;
const { intakeTitleOf } = MLD.intake;
const { triggerIntakeScan } = MLD.intake;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

// 保存成功后要重扫曲库；触发函数在动作分段里先加载。

function openIntakeTagEditor(it) {
  const val = (x) => esc(x == null ? "" : String(x));
  showModal(tr("修改标签"), intakeTitleOf(it), `
    <div class="hint">${tr("直接写进这个音频文件的标签；保存后会自动重新扫描曲库。想换位置请用「保存新路径」，改标签不会移动文件。")}<b>${tr("留空或没改的字段不会写入")}</b>${tr("，所以不会误清掉文件里原有的年份、音轨号。框里的值来自曲库索引，可能与文件里的旧标签有出入，确认后再保存。")}</div>
    <div class="tag-form">
      <label class="vfield wide"><span class="vlabel">${tr("标题")}</span><input id="intakeTagTitle" type="text" value="${val(it.tag_title || it.title)}"></label>
      <label class="vfield"><span class="vlabel">${tr("演唱者")}</span><input id="intakeTagArtist" type="text" value="${val(it.tag_artist || it.artist)}"></label>
      <label class="vfield"><span class="vlabel">${tr("专辑艺人")}</span><input id="intakeTagAlbumArtist" type="text" value="${val(it.album_artist_tag || it.artist)}"></label>
      <label class="vfield wide"><span class="vlabel">${tr("专辑")}</span><input id="intakeTagAlbum" type="text" value="${val(it.tag_album || it.album)}"></label>
      <label class="vfield"><span class="vlabel">${tr("音轨号")}</span><input id="intakeTagTrack" type="text" value="${val(it.track_no)}"></label>
      <label class="vfield"><span class="vlabel">${tr("碟号")}</span><input id="intakeTagDisc" type="text" value="${val(it.disc)}"></label>
    </div>`,
  `<button class="btn ghost" id="intakeTagCancel">${tr("取消")}</button><button class="btn primary" id="intakeTagSave">${tr("保存标签")}</button>`);
  $("#intakeTagCancel").addEventListener("click", () => hideModal());
  $("#intakeTagSave").addEventListener("click", async () => {
    const btn = $("#intakeTagSave");
    // 只发改过的非空字段：留空/没动的一律不传，避免把文件里原有标签（如年份、音轨号）清掉。
    const cur = {
      title: it.tag_title || it.title || "",
      artist: it.tag_artist || it.artist || "",
      album_artist: it.album_artist_tag || it.artist || "",
      album: it.tag_album || it.album || "",
      track: it.track_no || "",
      disc: it.disc || "",
    };
    const form = {
      title: $("#intakeTagTitle").value.trim(),
      artist: $("#intakeTagArtist").value.trim(),
      album_artist: $("#intakeTagAlbumArtist").value.trim(),
      album: $("#intakeTagAlbum").value.trim(),
      track: $("#intakeTagTrack").value.trim(),
      disc: $("#intakeTagDisc").value.trim(),
    };
    const body = { src: it.dst };
    for (const k of Object.keys(form)) {
      if (form[k] && form[k] !== cur[k]) body[k] = form[k];
    }
    if (Object.keys(body).length === 1) {
      toast(tr("没有改动，标签未写入"), "warn");
      return;
    }
    btn.disabled = true;
    try {
      await api("/api/organize/tags", { method: "POST", body: JSON.stringify(body) });
      hideModal();
      toast(tr("标签已保存，正在重新扫描曲库"));
      MLD.cmd.run("intake.loadQueue");
      triggerIntakeScan();
    } catch (e) {
      btn.disabled = false;
      toast(e.message || tr("保存标签失败"), "err");
    }
  });
}

/* 最近入库改标签：只写有变化的非空字段。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.intake = MLD.intake || {};
Object.assign(MLD.intake, { openIntakeTagEditor });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr, trOrganizeNote } = MLD.i18n;
const { $ } = MLD.dom;
const { esc } = MLD.core;
const { intakeAlbumItems, intakeItemById, intakeSideTag, intakeTitleOf } = MLD.intake;
const { saveIntakePath } = MLD.intake;
const { openIntakeTagEditor } = MLD.intake;
const { markIntake, markIntakeAlbum, revertIntakeAlbum } = MLD.intake;

/* 最近入库详情面板：右侧的目标路径、随行文件、专辑批量按钮与逐条操作按钮。
 * 列表渲染在 09c1-intake-render（加载晚于本段）；队列加载在 09c-intake。
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

function renderIntakeDetail() {
  const body = $("#intakeDetail");
  if (!body) return;
  const it = intakeItemById(S.intakeSel);
  if (!it) {
    body.innerHTML = `<div class="hint">${S.intakeQueue && S.intakeQueue.length
      ? tr("从左边选一条记录。")
      : (S.intakeScope === "confirmed"
        ? tr("还没有已确认的记录。点过「标记无误」的曲目会出现在这里，仍可取消确认或撤销。")
        : tr("目前没有待确认的自动入库曲目。自动整理或手动入库把文件放进库后，没确认过的会出现在这里。"))}</div>`;
    return;
  }
  const confirmed = it.review === "ok" || S.intakeScope === "confirmed";
  const when = (at) => {
    if (!at) return "";
    const d = new Date(at * 1000);
    const mm = String(d.getMonth() + 1).padStart(2, "0");
    const dd = String(d.getDate()).padStart(2, "0");
    const hh = String(d.getHours()).padStart(2, "0");
    const mi = String(d.getMinutes()).padStart(2, "0");
    return `${mm}-${dd} ${hh}:${mi}`;
  };
  const side = (it.sidecars || []).length
    ? `<div class="hint" style="font-size:12px;margin-top:2px">${tr("随行文件：{files}（改路径时会一起走）", { files: (it.sidecars || []).map(esc).join(" · ") })}</div>`
    : "";
  const noteText = trOrganizeNote(it);
  const note = noteText ? `<div class="hint" style="font-size:12px;margin-top:2px">${esc(noteText)}</div>` : "";
  const siblings = intakeAlbumItems(it);
  const albumTotal = Number(it.album_count || siblings.length);
  const albumTools = albumTotal > 1
    ? `<div class="tool-actions" style="margin-top:8px;padding-top:8px;border-top:1px dashed rgba(127,127,127,.25)">
        <span class="hint" style="font-size:12px">${tr("这张专辑共 {n} 首{state}：", { n: albumTotal, state: confirmed ? tr("已确认") : tr("在队列里") })}</span>
        <button class="btn ghost" id="intakeMarkAlbum">${confirmed ? tr("整张取消确认") : tr("整张标记无误")}（${tr("{n} 首", { n: albumTotal })}）</button>
        <button class="btn ghost" id="intakeRevertAlbum">${tr("整张撤销")}（${tr("{n} 首", { n: albumTotal })}）</button>
      </div>`
    : "";
  body.innerHTML = `
    <div class="intake-head">
      <h3>${esc(intakeTitleOf(it))}</h3>
      <span class="org-badge ${it.track_status === "bad" ? "bad" : "ok"}">${esc(intakeSideTag(it))}</span>
    </div>
    <div class="hint" style="font-size:12px;margin-top:4px">${tr("入库时间 {time} · 专辑 {album}", {
      time: esc(when(it.at)),
      album: esc(it.album || tr("（未知）")),
    })}${it.lrc ? tr(" · 已有歌词") : ""}${confirmed ? tr(" · 已确认") : ""}</div>
    <label class="field" style="margin-top:10px">
      <span>${tr("当前路径（整条改，含文件名；必须在音乐库内，不会覆盖已有文件）")}</span>
      <input id="intakeDst" type="text" spellcheck="false" value="${esc(it.dst || "")}">
    </label>
    ${side}${note}
    <div class="tool-actions" style="margin-top:10px">
      <button class="btn primary" id="intakeSaveDst">${tr("保存新路径")}</button>
      <button class="btn ghost" id="intakeEditTags">${tr("改标签")}</button>
      <button class="btn ghost" id="intakeMark">${confirmed ? tr("取消确认") : tr("标记无误")}</button>
      <button class="btn ghost" id="intakeRevertOne">${tr("撤销入库")}</button>
      <button class="btn ghost" id="intakeIgnoreOne">${tr("忽略")}</button>
    </div>
    ${albumTools}
    <div class="hint" id="intakeRes" style="margin-top:8px"></div>`;
  const btnDst = $("#intakeSaveDst");
  if (btnDst) btnDst.addEventListener("click", () => saveIntakePath(it));
  const btnTag = $("#intakeEditTags");
  if (btnTag) btnTag.addEventListener("click", () => openIntakeTagEditor(it));
  const btnMark = $("#intakeMark");
  if (btnMark) btnMark.addEventListener("click", () => markIntake(it, confirmed));
  const btnRev = $("#intakeRevertOne");
  if (btnRev) btnRev.addEventListener("click", () => MLD.cmd.run("intake.revertIntake", it.id));
  const btnIgn = $("#intakeIgnoreOne");
  if (btnIgn) btnIgn.addEventListener("click", () => MLD.cmd.run("intake.ignoreIntake", it.id));
  const btnMarkAl = $("#intakeMarkAlbum");
  if (btnMarkAl) btnMarkAl.addEventListener("click", () => markIntakeAlbum(it, confirmed));
  const btnRevAl = $("#intakeRevertAlbum");
  if (btnRevAl) btnRevAl.addEventListener("click", () => revertIntakeAlbum(it));
}

/* 最近入库详情面板渲染。 */

MLD.cmd.on("intake.renderIntakeDetail", renderIntakeDetail);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.intake = MLD.intake || {};
Object.assign(MLD.intake, { renderIntakeDetail });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { apiUrl } = MLD.core;

/* 关于面板、版本检查与运行时长：从 10-init.js 拆出的独立模块。
 * 只暴露 MLD.about，内部格式化函数不再泄漏到全局。
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

async function loadVersion() {
  try {
    const r = await fetch(apiUrl("/api/health"), { cache: "no-store" });
    const j = await r.json();
    if (j && j.version) {
      $("#verBadge").textContent = "v" + j.version + (j.platform === "go" ? " · Go" : "");
      $("#aboutVer").textContent = "v" + j.version;
      $("#aboutCurrent").textContent = "v" + j.version;
      $("#aboutPlatform").textContent = j.platform === "go" ? tr("Go 静态二进制") : (j.platform || "—");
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
  if (sec < 60) return tr("{n} 秒", { n: sec });
  if (sec < 3600) return tr("{m} 分钟 {s} 秒", { m: Math.floor(sec/60), s: sec%60 });
  if (sec < 86400) {
    const h = Math.floor(sec/3600), m = Math.floor((sec%3600)/60);
    return tr("{h} 小时 {m} 分钟", { h: h, m: m });
  }
  const d = Math.floor(sec/86400), h = Math.floor((sec%86400)/3600);
  return tr("{d} 天 {h} 小时", { d: d, h: h });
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
      const hint = j ? tr("暂时无法访问 GitHub，稍后再试") : tr("版本号信息未就绪");
      status.textContent = hint;
      status.classList.add("muted");
    }
    if (card) card.classList.add("hidden");
    return;
  }
  if (j.has_update) {
    // 有新版本：显示新版本号 + Release Notes + 顶部胶囊
    if (status) {
      status.textContent = tr("发现新版本 v{latest}（当前 v{current}）", { latest: j.latest, current: j.current });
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
      hint.textContent = tr("有更新 v{version}", { version: j.latest });
      hint.title = j.note || tr("点击查看 Release Notes");
      ver.parentElement.appendChild(hint);
    }
  } else {
    // 已是最新：卡片隐藏，tag 回归当前版本
    if (status) {
      status.textContent = tr("已是最新版本（v{version}）", { version: j.current });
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
  if (btn) { btn.disabled = true; btn.textContent = tr("检查中…"); }
  if (status) { status.textContent = tr("正在从 GitHub 拉取…"); status.style.color = ""; status.classList.remove("muted"); }
  try {
    const r = await fetch(apiUrl("/api/update?force=1"), { method: "POST" });
    const j = await r.json();
    updateAboutPanel(j);
  } catch (e) {
    if (status) { status.textContent = tr("检查失败：网络问题或 GitHub 不可达"); status.classList.add("muted"); }
    if (card) card.classList.add("hidden");
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("立即检查更新"); }
  }
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.about = MLD.about || {};
Object.assign(MLD.about, { checkUpdateNow, loadVersion });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $ } = MLD.dom;
const { esc, api, fmtBytes } = MLD.core;
const { tr } = MLD.i18n;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
// 抽屉是否真的打开：cacheSectionVisible 只看 panel 是否 active，
// 请求在关闭抽屉之后才返回时仍会判定「可见」，必须再看这个状态。
function cacheSectionVisible() {
  // 注意：openDrawer 里是先 setDrawerTab（触发本函数）再 setDrawerOpen(true)，
  // 所以这里不能判断 #drawer 是否 hidden，否则首次打开永远判定为不可见。
  // 抽屉关闭时由 setDrawerOpen(false) 主动清掉定时器。
  const panel = document.querySelector('#drawerPanels .drawer-panel[data-dpanel="library"]');
  return !panel || panel.classList.contains("active");
}

// 任务占用时按钮会被禁用；停在这里时每 5 秒重查一次，任务结束后自动恢复，
// 不需要用户反复重开设置页。
async function loadCacheInfo() {
  const box = $("#cacheInfo");
  const btn = $("#btnCacheClear");
  const cbtn = $("#btnCoverGc");
  if (!box) return;
  if (MLD.shared.cacheBusyTimer) { clearTimeout(MLD.shared.cacheBusyTimer); MLD.shared.cacheBusyTimer = null; }
  try {
    const d = await api("/api/cache");
    const files = Number(d.files) || 0;
    const cfiles = Number(d.cover_files) || 0;
    const lfiles = Number(d.cover_legacy_files) || 0;
    const limit = Number(d.cover_limit_bytes) || 0;
    const isSoft = !!d.cover_limit_is_soft;
    const fileErrs = Number(d.cover_file_errors) || 0;
    // 目录不可读，或只是个别缓存文件读失败，都要提示（后端已区分文案）。
    const statsErr = (d.cover_readable === false || fileErrs > 0) ? String(d.cover_stats_error || tr("缓存统计异常")) : "";
    let legacy = "";
    if (lfiles > 0) {
      legacy = `<br><span class="muted">${tr("旧版封面 / 专辑缩略图缓存：{files} 个，共 {size}（<code>data/covers/*.jpg</code>，含当前专辑目录封面的派生缩略图，删除后按需重建）", { files: lfiles, size: fmtBytes(d.cover_legacy_bytes) })}</span>`;
    }
    box.innerHTML = tr("试听缓存：<b>{files}</b> 个文件，共 <b>{size}</b>（<code>data/playcache</code>）<br>", { files, size: fmtBytes(d.bytes) })
      + tr("封面缓存（新）：<b>{files}</b> 个文件（含缩略图），共 <b>{size}</b>", { files: cfiles, size: fmtBytes(d.cover_bytes) })
      + (limit > 0 ? tr("（{kind} {limit}，仅回收无引用旧图）", { kind: isSoft ? tr("软上限") : tr("上限"), limit: fmtBytes(limit) }) : "")
      + legacy
      + (statsErr ? `<br><span class="bad">${tr("封面缓存统计失败：{error}（计数可能为 0，可点「清理封面缓存」查看具体错误）", { error: esc(statsErr) })}</span>` : "");
    if (btn) btn.disabled = files === 0;
    if (cbtn) {
      // 目录读不了时计数为 0 不代表空缓存：保留按钮，让用户能触发并看到失败提示。
      const empty = !statsErr && cfiles === 0 && lfiles === 0;
      // job_busy 与后端 /api/cover/gc 的 ScanJobBusy 是同一个标志，
      // 任务类型增减时前端不需要跟着改。
      const busy = !!d.job_busy;
      cbtn.disabled = empty || busy;
      cbtn.textContent = busy ? tr("任务进行中，结束后可清理") : tr("清理封面缓存");
      cbtn.title = busy ? tr("扫描/修复/整理等任务正在写盘，此时清理可能误删尚未写入曲库的新封面") : (statsErr ? tr("统计失败，仍可尝试清理；目录不可写时会提示删除失败数") : "");
      // 只在设置页当前可见时轮询，关闭抽屉/切走标签后自然停止。
      if (busy && MLD.shared.drawerOpen && cacheSectionVisible()) MLD.shared.cacheBusyTimer = setTimeout(pollCoverBusy, 5000);
    }
  } catch (e) {
    box.innerHTML = `<span class="bad">${tr("读取失败：{error}", { error: esc(e.message) })}</span>`;
    if (btn) btn.disabled = true;
    if (cbtn) cbtn.disabled = true;
  }
}

// 长轮询：只问互斥状态，不重新统计封面目录。任务一结束接口立即返回，
// 再刷新一次缓存信息恢复按钮（恢复延迟 ≈ 200ms，而不是固定 5 秒）。
async function pollCoverBusy() {
  MLD.shared.cacheBusyTimer = null;
  let st;
  try { st = await api("/api/cover/gc/status?wait=1"); }
  catch (e) {
    // 单次请求失败不能让按钮永远卡在「任务进行中」：保留错误提示，稍后重试。
    if (MLD.shared.drawerOpen && cacheSectionVisible()) MLD.shared.cacheBusyTimer = setTimeout(pollCoverBusy, 5000);
    return;
  }
  if (!st || !st.job_busy) { await loadCacheInfo(); return; }
  if (MLD.shared.drawerOpen && cacheSectionVisible()) MLD.shared.cacheBusyTimer = setTimeout(pollCoverBusy, 500);
}

/* 缓存面板：试听/封面统计与任务占用轮询；清理入口见 09g4。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.settings = MLD.settings || {};
Object.assign(MLD.settings, { cacheSectionVisible, loadCacheInfo, pollCoverBusy });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $ } = MLD.dom;
const { esc, api, toast } = MLD.core;
const { tr, trAutoScrapeSummary } = MLD.i18n;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
async function loadAutoScrapeState() {
  const box = $("#autoScrapeState");
  if (!box) return null;
  try {
    const s = await api("/api/auto-scrape");
    const when = s.last_run ? new Date(s.last_run * 1000).toLocaleString() : tr("尚未运行");
    const st = { done: tr("完成"), none: tr("没有要处理的曲目"), error: tr("失败"), scan_error: tr("扫描失败"), scan_busy: tr("扫描占用中"), auto_busy: tr("已有任务占用") }[s.last_status] || s.last_status || tr("等待首次运行");
    const summary = trAutoScrapeSummary(s.last_summary_parts, s.last_summary);
    box.innerHTML = `<b>${esc(st)}</b>${s.busy ? tr(" · 正在检查") : ""}<br><span class="muted">${tr("上次：{when}", { when: esc(when) })}${summary ? " · " + esc(summary) : ""}</span>`;
    return s;
  } catch (e) {
    box.innerHTML = `<span class="muted">${tr("状态读取失败")}</span>`;
    return null;
  }
}

/* 「正在检查」不能只靠一次 1.2 秒后的刷新：长任务结束后状态会一直卡在检查中。 */
async function pollAutoScrapeUntilIdle(maxMs) {
  const deadline = Date.now() + (maxMs || 180000);
  await new Promise(r => setTimeout(r, 1200));
  let s = await loadAutoScrapeState();
  while (s && s.busy && Date.now() < deadline) {
    await new Promise(r => setTimeout(r, 2000));
    s = await loadAutoScrapeState();
  }
}

async function triggerAutoScrape() {
  const btn = $("#btnAutoRun");
  if (btn) { btn.disabled = true; btn.textContent = tr("检查中…"); }
  try {
    await api("/api/auto-scrape", { method: "POST", body: "{}" });
    toast(tr("已开始检查新增/变更曲目"));
    pollAutoScrapeUntilIdle();
  } catch (e) {
    toast(e.message || tr("启动失败"), "err");
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("立即检查新增/变更"); }
  }
}

/* 自动刮削：状态、轮询与手动触发。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.settings = MLD.settings || {};
Object.assign(MLD.settings, { loadAutoScrapeState, pollAutoScrapeUntilIdle, triggerAutoScrape });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $ } = MLD.dom;
const { esc, api } = MLD.core;
const { tr, trApiItem } = MLD.i18n;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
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
    on_ingest: $("#cfgNotifyIngest").checked,
  };
}

// 企业微信 Webhook 是否已保存过。GET 不回显地址（只回 wecom_webhook_set），
// 打开设置时输入框始终为空，校验时用它区分「留空沿用」和「真的没填」。
let wecomHookSaved = false;
function setWecomHookSaved(v) { wecomHookSaved = !!v; }

/* 通知配置的前端预校验：后端只在真正发送时 WARN，保存阶段会把
    “启用了但没填地址”的配置写进去，用户以为已经生效。这里在提交前挡住。 */
function validateNotifyConfig(n) {
  if (!n) return "";
  if (n.wecom_enabled) {
    if (!n.wecom_webhook) {
      // Webhook 只写不读：打开设置时输入框为空，留空提交表示沿用已保存的值。
      if (!wecomHookSaved) return tr("企业微信通知已启用，请填写 Webhook 地址");
    } else {
      let u;
      try { u = new URL(n.wecom_webhook); } catch (e) { return tr("企业微信 Webhook 不是合法 URL"); }
      if (u.protocol !== "https:" || u.hostname !== "qyapi.weixin.qq.com" ||
          u.pathname !== "/cgi-bin/webhook/send" || !u.searchParams.get("key")) {
        return tr("企业微信 Webhook 必须是 https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…");
      }
    }
  }
  if (n.email_enabled) {
    const emailRe = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;
    if (!n.email_host) return tr("邮件通知已启用，请填写 SMTP 服务器地址");
    const from = n.email_from || n.email_user;
    if (!from) return tr("邮件通知已启用，请填写发件人邮箱");
    if (!emailRe.test(from)) return tr("发件人邮箱格式不正确：{email}", { email: from });
    if (!n.email_to) return tr("邮件通知已启用，请填写收件人邮箱");
    const bad = n.email_to.split(/[,;，；\s]+/).filter(Boolean).find(x => !emailRe.test(x));
    if (bad) return tr("收件人邮箱格式不正确：{email}", { email: bad });
  }
  return "";
}

async function testNotifyChannel(channel) {  const isEmail = channel === "email";
  const btn = $(isEmail ? "#btnNotifyTestEmail" : "#btnNotifyTestWecom");
  const box = $(isEmail ? "#notifyTestEmailResult" : "#notifyTestWecomResult");
  const label = btn ? btn.textContent : "";
  if (btn) { btn.disabled = true; btn.textContent = tr("发送中…"); }
  if (box) box.innerHTML = `<span class="muted">${tr("正在用当前表单里的{channel}配置发送…", { channel: isEmail ? tr("邮件") : tr("企业微信") })}</span>`;
  try {
    // 只测当前通道，并且直接用页面上当前输入，不需要先保存。
    const r = await api("/api/notify/test", { method: "POST", body: JSON.stringify({ notify: notifyFormBody(), channel }) });
    const res = isEmail ? r.email : r.wecom;
    const code = String((isEmail ? r.email_code : r.wecom_code) || "");
    const params = (isEmail ? r.email_params : r.wecom_params) || {};
    const ok = code === "notify_sent";
    const text = code ? trApiItem({ error_code: code, error_params: params, error: res }) : (res ? tr(res) : tr("没有返回结果"));
    if (box) box.innerHTML = `<span${ok ? "" : ' style="color:var(--red)"'}>${esc(text)}</span>`;
  } catch (e) {
    if (box) box.innerHTML = `<span style="color:var(--red)">${esc(e.message || tr("发送失败"))}</span>`;
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = label; }
  }
}

/* 通知配置：表单取值、前端预校验、分通道测试。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.settings = MLD.settings || {};
Object.assign(MLD.settings, { notifyFormBody, setWecomHookSaved, testNotifyChannel, validateNotifyConfig });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { orgCategoryTablePayload, orgRegionsPayload } = MLD.tools;
const { notifyFormBody } = MLD.settings;

/* 设置页表单 -> /api/config 请求体：只读取 DOM 与当前 S.config，不发请求。
 * 返回 {error} 表示不该继续保存（账号密码类改动需走专属按钮）。
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

function configSaveBody() {
  // 统一兜底取值：浏览器缓存了旧 HTML、或某个控件被条件隐藏时，
  // $("#x").value 会抛 TypeError 让整次保存失败。
  const val = (id, def = "") => { const el = $("#" + id); return el && typeof el.value === "string" ? el.value : def; };
  const chk = (id, def = false) => { const el = $("#" + id); return el ? !!el.checked : def; };
  const num = (id, def, lo, hi) => {
    const n = Number(val(id).trim());
    if (!Number.isFinite(n)) return def;
    return Math.max(lo, Math.min(hi, n));
  };
  // 账号/密码有专属保存按钮（POST /api/password）。底部「保存设置」不提交
  // username/password，若用户在这里改了却提示成功，会造成“密码已改”的错觉。
  const accUser = $("#cfgUser"), accPwd = $("#cfgPwd"), accCur = $("#cfgPwdCur");
  const savedUser = (((S.config || {}).username) || "admin").trim();
  const accDirty = (accUser && accUser.value.trim() !== savedUser)
    || (accPwd && accPwd.value) || (accCur && accCur.value);
  if (accDirty) {
    return { error: tr("账号或密码有改动：请点上方「保存登录信息」单独保存；底部「保存设置」不会修改登录信息") };
  }
  const newNetCookie = val("cfgCookieNetease").trim();
  const newQqCookie = val("cfgCookieQq").trim();
  const scoreText = val("cfgScore").trim();
  const score = scoreText === "" ? 65 : Number(scoreText);
  const body = {
    music_dirs: val("cfgDirs").split("\n").map(s => s.trim()).filter(Boolean),
    min_match_score: Number.isFinite(score) ? score : 65,
    existing_compare: val("cfgExisting", "auto"),
    exclude_dirs: val("cfgExclude").split(",").map(s => s.trim()).filter(Boolean),
    artist_aliases: val("cfgArtistAliases").split("\n").map(s => s.trim()).filter(Boolean),
    artist_alias_seed: chk("cfgArtistSeed", true),
    providers: { lrclib: chk("cfgLrclib"), netease: chk("cfgNetease"), qq: chk("cfgQq") },
    lrclib: { contact: val("cfgLrclibContact").trim(), app_id: ((S.config || {}).lrclib || {}).app_id || "" },
    cookies: { netease: newNetCookie, qq: newQqCookie },
    net: { proxy: val("cfgProxy").trim(), prefer_ipv4: chk("cfgIpv4") },
    trusted_proxies: val("cfgTrustedProxies").split("\n").map(s => s.trim()).filter(Boolean),
    gateway_admins: val("cfgGatewayAdmins").split("\n").map(s => s.trim()).filter(Boolean),
    rename_audio_with_lrc: chk("cfgRenameAudio"),
    tag_write: chk("cfgTagWrite"),
    verify_skip_instrumental: chk("cfgVerifySkipInstr", true),
    skip_hidden: chk("cfgSkipHidden"),
    scan_workers: num("cfgScanWorkers", 4, 1, 8),
    write_instrumental_lrc: chk("cfgWriteInstLrc"),
    auto_scrape: {
      enabled: chk("cfgAutoEnabled"),
      max_batch: num("cfgAutoBatch", 200, 1, 1000),
      last_run: ((S.config || {}).auto_scrape || {}).last_run || 0,
      last_status: ((S.config || {}).auto_scrape || {}).last_status || "",
      last_summary: ((S.config || {}).auto_scrape || {}).last_summary || "",
    },
    watch: {
      enabled: chk("cfgWatchEnabled"),
      debounce_seconds: num("cfgWatchDebounce", 30, 1, 3600),
    },
    // 自动整理（P1 只读预览）：一起保存，避免用户改完模板忘了保存。
    organize: {
      inbox: $("#cfgOrgInbox") ? $("#cfgOrgInbox").value.trim() : "",
      root: $("#cfgOrgRoot") ? $("#cfgOrgRoot").value.trim() : "",
      template: $("#cfgOrgTemplate") ? $("#cfgOrgTemplate").value.trim() : "",
      overwrite: $("#cfgOrgOverwrite") ? $("#cfgOrgOverwrite").value : "quality",
      delete_source: $("#cfgOrgDeleteSource") ? $("#cfgOrgDeleteSource").checked : true,
      reuse_album_dir: $("#cfgOrgReuseAlbum") ? $("#cfgOrgReuseAlbum").checked : true,
      auto_ingest: $("#cfgOrgAutoIngest") ? $("#cfgOrgAutoIngest").checked : false,
      verify_integrity: $("#cfgOrgVerifyIntegrity") ? $("#cfgOrgVerifyIntegrity").checked : true,
      ffmpeg_path: $("#cfgOrgFfmpegPath") ? $("#cfgOrgFfmpegPath").value.trim() : "",
      auto_ingest_delay: (() => {
        const n = Number($("#cfgOrgAutoDelay") ? $("#cfgOrgAutoDelay").value : 120);
        return Number.isFinite(n) ? Math.min(3600, Math.max(30, n)) : 120;
      })(),
      // 分类规则与地区类别表一起保存：表格里的类别名会补进分类规则，
      // 「库里文件夹叫什么」「哪些国家码算这一类」都从表里取。
      categories: orgCategoryTablePayload().categories,
      regions: orgRegionsPayload(),
    },
    notify: notifyFormBody(),
  };
  return { body, newNetCookie, newQqCookie };
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.pages = MLD.pages || {};
MLD.pages.settings = MLD.pages.settings || {};
Object.assign(MLD.pages.settings, { configSaveBody });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $ } = MLD.dom;
const { esc, api, toast, API_BASE } = MLD.core;
const { tr } = MLD.i18n;
const { cacheSectionVisible } = MLD.settings;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* 目录访问体检：默认不探测。只有用户主动点「全库体检」才遍历整库（会唤醒磁盘），
   后台执行、显示进度、可取消。没体检过时明确显示「未体检」，不默认打绿勾。 */
let dirProbeTimer = null;
// 体检进行中每 3 秒轮询一次；只能有一个定时器，且抽屉关闭 / 切离乐库页时停止，
// 否则网络盘卡住时页面会一直后台请求。
function scheduleDirProbe(ms) {
  if (dirProbeTimer) { clearTimeout(dirProbeTimer); dirProbeTimer = null; }
  if (!MLD.shared.drawerOpen || !cacheSectionVisible()) return;
  dirProbeTimer = setTimeout(loadDirProbe, ms);
}
function stopDirProbeTimer() {
  if (dirProbeTimer) { clearTimeout(dirProbeTimer); dirProbeTimer = null; }
}
// 单个音乐根内联渲染的失败目录上限；其余折叠进 <details>，
// 整库只读几千个目录时避免一次生成几千个 DOM 节点。
const DIR_PROBE_FAIL_PREVIEW = 30;

function dirProbeFailLine(f) {
  const dir = typeof f === "string" ? f : ((f && f.dir) || "");
  const why = (f && f.reason) || "";
  return `<div style="margin-left:14px;font-size:11.5px;color:var(--red)">✕ ${esc(dir)}${why ? " — " + esc(why) : ""}</div>`;
}

function dirProbeFailText(f) {
  const dir = typeof f === "string" ? f : ((f && f.dir) || "");
  const why = (f && f.reason) || "";
  return dir + (why ? " — " + why : "");
}

function dirProbeFailedBlock(p) {
  const list = p.failed || [];
  if (!list.length) return "";
  const total = Number(p.failed_total) || list.length;
  const head = list.slice(0, DIR_PROBE_FAIL_PREVIEW).map(dirProbeFailLine).join("");
  let block = head;
  if (list.length > DIR_PROBE_FAIL_PREVIEW) {
    const rest = list.slice(DIR_PROBE_FAIL_PREVIEW).map(dirProbeFailText).join("\n");
    block += `<details style="margin-left:14px;margin-top:4px">
      <summary style="font-size:11.5px;color:var(--red)">${tr("其余 {n} 个失败目录（点击展开）", { n: list.length - DIR_PROBE_FAIL_PREVIEW })}</summary>
      <pre style="white-space:pre-wrap;word-break:break-all;font-size:11.5px;margin:4px 0 0">${esc(rest)}</pre>
    </details>`;
  }
  // 接口每个根最多回传 200 条；被截断时给完整清单下载入口。
  if (p.failed_truncated || total > list.length) {
    block += `<div style="margin-left:14px;font-size:11.5px" class="muted">${tr("共 {total} 个失败目录，页面仅展示前 {shown} 个；", { total, shown: list.length })}<a href="${API_BASE}/api/dirprobe/failed" download>${tr("下载完整清单")}</a></div>`;
  }
  return block;
}

async function loadDirProbe() {
  const body = $("#dirProbeBody");
  if (!body) return;
  let r;
  try { r = await api("/api/dirprobe?consume_warnings=1"); }
  catch (e) {
    body.innerHTML = `<span style="color:var(--red)">${tr("读取体检结果失败：{error}", { error: esc(e.message || e) })}</span>`;
    // 体检可能还在跑：保留错误提示，但稍后继续拉，避免进度永久冻结。
    if (MLD.shared.drawerOpen && cacheSectionVisible()) scheduleDirProbe(3000);
    return;
  }
  if (dirProbeTimer) { clearTimeout(dirProbeTimer); dirProbeTimer = null; }
  const btn = $("#btnDirProbeRefresh");
  if (btn) btn.textContent = r.running ? tr("取消体检") : tr("全库体检");
  // 保存配置时权限检查超时、之后才返回的失败提示：只在这一次拉取时展示。
  const lateWarns = (r.warnings || [])
    .map(w => `<div style="font-size:11.5px;color:var(--red)">✕ ${esc(w)}</div>`).join("");
  if (r.running) {
    body.innerHTML = lateWarns + `<div class="hint" style="font-size:12px;color:var(--accent,#4a90d9)">${tr("⏳ 正在全库体检：已检查 {n} 个目录…（本页会自动刷新；点「取消体检」可中止）", { n: Number(r.checked || 0) })}</div>`;
    scheduleDirProbe(3000);
    return;
  }
  if (!r.probed) {
    body.innerHTML = lateWarns + `<span class="muted">${tr("未体检。点「全库体检」会遍历所有音乐目录并唤醒磁盘，只在排查权限问题时使用。")}</span>`;
    return;
  }
  const list = r.results || [];
  if (!list.length) {
    body.innerHTML = lateWarns + `<span class="muted">${tr("未配置音乐目录，填好保存后再做体检。")}</span>`;
    return;
  }
  const rows = list.map(p => {
    const rw = !p.readable
      ? `${tr("读")} <span style="color:var(--red)">✕</span> / ${tr("写")} <span style="color:var(--red)">✕</span>`
      : p.writable
        ? `${tr("读")} <span style="color:var(--green)">✓</span> / ${tr("写")} <span style="color:var(--green)">✓</span>`
        : `${tr("读")} <span style="color:var(--green)">✓</span> / ${tr("写")} <span style="color:var(--red)">✕</span>`;
    const fails = dirProbeFailedBlock(p);
    return `<div style="padding:6px 0;border-bottom:1px dashed rgba(127,127,127,.25)">
      <div style="font-size:12.5px"><b style="word-break:break-all">${esc(p.dir)}</b> — ${rw}<br>
      <span class="muted" style="font-size:11.5px">${tr("已检查 {n} 个目录（子目录 {sub} 个）", { n: Number(p.checked || 0), sub: Number(p.sub_total || 0) })}</span></div>${fails}</div>`;
  }).join("");
  body.innerHTML = lateWarns + rows
    + `<div class="hint" style="margin-top:8px;font-size:11.5px">${tr("体检时间 {at}。「可写」= 目录能建/删新文件；已有音频文件本身的写权限另见曲目的「标签可写」状态。", { at: esc(r.at) })}</div>`;
}

async function refreshDirProbe(btn) {
  // 先取状态：正在跑时这个按钮是「取消体检」，不重复触发。
  let state = null;
  try { state = await api("/api/dirprobe"); } catch (e) { /* 状态读不到就直接尝试启动 */ }
  if (state && state.running) {
    if (!confirm(tr("正在体检中，确定取消这一轮吗？取消后保留上一次的体检结果。"))) return;
    btn.disabled = true;
    try { await api("/api/dirprobe/cancel", { method: "POST" }); toast(tr("已请求取消体检")); }
    catch (e) { toast(tr("取消失败：{error}", { error: e.message }), "err"); }
    btn.disabled = false;
    scheduleDirProbe(800);
    return;
  }
  if (!confirm(tr("全库体检会遍历所有音乐目录并唤醒磁盘，目录很多时可能持续较久。确定开始？"))) return;
  btn.disabled = true;
  try {
    const r = await api("/api/dirprobe/refresh", { method: "POST" });
    if (r && r.already_running) toast(tr("已有一轮体检在进行中，无需重复触发"));
  } catch (e) { toast(tr("触发体检失败：{error}", { error: e.message }), "err"); }
  btn.disabled = false;
  scheduleDirProbe(800);
}

/* 目录访问体检：轮询、失败清单与全库体检入口。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.settings = MLD.settings || {};
Object.assign(MLD.settings, { dirProbeFailLine, dirProbeFailText, dirProbeFailedBlock, loadDirProbe, refreshDirProbe, scheduleDirProbe, stopDirProbeTimer });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $ } = MLD.dom;
const { cacheSectionVisible, loadCacheInfo } = MLD.settings;
const { loadDirProbe, stopDirProbeTimer } = MLD.settings;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

let drawerScrollY = 0;
function setDrawerOpen(open) {
  const d = $("#drawer");
  if (!d) return;
  const wasOpen = !d.classList.contains("hidden");
  d.classList.toggle("hidden", !open);
  MLD.shared.drawerOpen = open;
  // 抽屉关闭后停止「任务进行中」的按钮状态轮询和目录体检轮询。
  if (!open) {
    if (MLD.shared.cacheBusyTimer) { clearTimeout(MLD.shared.cacheBusyTimer); MLD.shared.cacheBusyTimer = null; }
    stopDirProbeTimer();
  }
  document.documentElement.classList.toggle("drawer-open", open);
  document.body.classList.toggle("drawer-open", open);
  if (open && !wasOpen) {
    // 只给 body 加 overflow:hidden 时，桌面端右侧仍能拖动 html 的滚动条。
    // 固定 body 并记住原滚动位置，关闭时无跳动地恢复。
    drawerScrollY = window.scrollY || 0;
    document.body.style.top = `-${drawerScrollY}px`;
    // openDrawer 里的首次加载发生在抽屉真正打开之前，当时会被
    // MLD.shared.drawerOpen=false 过滤掉；这里补一次，让进行中的体检继续轮询。
    // 只有当前停在「目录设置」页才需要请求，避免打开别的标签也多一次调用。
    if (cacheSectionVisible()) loadDirProbe();
    // 同理：封面缓存按钮的「任务进行中」轮询也要求 MLD.shared.drawerOpen=true，
    // 首次打开时那次 loadCacheInfo 不会起轮询，这里必须重新拉一次，
    // 否则有扫描/下载在跑时按钮会一直卡在禁用态，直到切标签或重开抽屉。
    if (cacheSectionVisible()) loadCacheInfo();
  } else if (!open && wasOpen) {
    document.body.style.top = "";
    window.scrollTo(0, drawerScrollY);
  }
}

function closeDrawer() {
  setDrawerOpen(false);
}

/* 设置抽屉开关：滚动锁定与关闭时停轮询。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.tools = MLD.tools || {};
Object.assign(MLD.tools, { closeDrawer, setDrawerOpen });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { api, toast } = MLD.core;
const { closeDrawer } = MLD.tools;
const { renderCookieSaved } = MLD.services;
const { configSaveBody } = MLD.pages.settings;
const { validateNotifyConfig } = MLD.settings;

/* 设置保存与全自动整理弹窗：从 10-init.js 拆出的第一个页面模块。
 * 只暴露 MLD.pages.settings，内部仍复用现有全局 API；旧调用点通过别名逐步迁移。

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

async function saveConfig() {
  if (S.configLoadFailed) {
    toast(tr("设置没有加载成功，已阻止保存以免覆盖现有配置，请关闭后重试"), "err");
    return;
  }
  const btn = $("#cfgSave");
  if (btn) { btn.disabled = true; btn.textContent = tr("保存中…"); }
  try {
  // 表单 -> 请求体的收集在 09e0 里（已排在本段之前，可以直接取）。
  const built = configSaveBody();
  if (built.error) {
    toast(built.error, "err");
    return;
  }
  const { body, newNetCookie, newQqCookie } = built;
  // 目录体检结果只受「目录集合」影响，顺序变化不算变化：和后端
  // SameDirProbeInputs 一样先 trim、去空、排序再比较，避免拖动排序就误报作废。
  const sortedDirs = (list) => (Array.isArray(list) ? list : [])
    .map(s => String(s || "").trim()).filter(Boolean).sort();
  // 必须在保存/回读之前快照旧配置：回读会把 S.config 换成本次保存后的值，
  // 那时再比较两边永远相等，提示就不会出现。
  const prevMusicDirs = JSON.stringify(sortedDirs((S.config || {}).music_dirs));
  const prevExcludeDirs = JSON.stringify(sortedDirs((S.config || {}).exclude_dirs));
  // 启用通知但必填项为空/格式不对时不要提交：后端只在发送时告警，
  // 保存“成功”会让用户误以为通知已经可用。
  const notifyErr = validateNotifyConfig(body.notify);
  if (notifyErr) {
    toast(notifyErr, "err");
    return;
  }
  let saveResp = null;
  try {
    saveResp = await api("/api/config", { method: "POST", body: JSON.stringify(body) });
  } catch (e) {
    // 提交阶段失败：配置一定没写进去，可以让用户改完重试。
    toast(tr("保存失败：{error}", { error: e.message || tr("请检查填写内容") }), "err");
    return;
  }
  // 非致命告警：配置已保存，但新增的音乐目录当前不可写（server 端 warnings）。
  const saveWarns = (saveResp && Array.isArray(saveResp.warnings)) ? saveResp.warnings : [];
  // 回读失败是另一回事：配置已经写入，再提示「保存失败」会让用户重复提交。
  let readbackErr = null;
  try { S.config = await api("/api/config"); } catch (e) { readbackErr = e; }
  // Cookie 明文不回显：主动清空输入框并刷新「已保存」标签，避免下次
  // 打开设置看到空框误以为没保存。
  const netBox = $("#cfgCookieNetease"); if (netBox) netBox.value = "";
  const qqBox = $("#cfgCookieQq"); if (qqBox) qqBox.value = "";
  renderCookieSaved();
  const savedCookies = [];
  if (newNetCookie) savedCookies.push(tr("网易云"));
  if (newQqCookie) savedCookies.push(tr("QQ 音乐"));
  closeDrawer();
  // 音乐目录/排除目录变了，后端正在后台重探：抽屉已关，给一句提示，
  // 用户重新打开设置就能看到新目录的自检结果。
  const dirsChanged = JSON.stringify(sortedDirs(body.music_dirs)) !== prevMusicDirs
    || JSON.stringify(sortedDirs(body.exclude_dirs)) !== prevExcludeDirs;
  const baseMsg = savedCookies.length
    ? tr("{names} Cookie 已保存并生效（出于安全不回显明文，输入框保持空白）", { names: savedCookies.join(", ") })
    : tr("设置已保存");
  // 目录体检不再自动触发；配置变更后旧结果已作废，提示用户手动体检。
  const dirMsg = dirsChanged ? tr("；音乐目录/排除目录已变化，旧体检结果已作废，需要时在设置页点「全库体检」") : "";
  const warnMsg = saveWarns.length
    ? tr("；目录权限检查未通过：{first}{more}", {
        first: saveWarns[0],
        more: saveWarns.length > 1 ? tr("（另有 {n} 个目录）", { n: saveWarns.length - 1 }) : "",
      })
    : "";
  toast(baseMsg + dirMsg + warnMsg
    + (readbackErr ? tr("；注意：设置已写入，但回读失败，请刷新页面确认") : ""),
  (readbackErr || saveWarns.length) ? "warn" : "ok");
  } catch (e) {
    toast(tr("保存失败：{error}", { error: e.message || tr("请检查填写内容") }), "err");
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("保存设置"); }
  }
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.pages = MLD.pages || {};
MLD.pages.settings = MLD.pages.settings || {};
Object.assign(MLD.pages.settings, { saveConfig });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr, trApiItem, trServer } = MLD.i18n;
const { $ } = MLD.dom;
const { api, toast } = MLD.core;
const { loadCacheInfo } = MLD.settings;

/* 缓存清理入口：封面缓存与试听缓存的确认弹窗、调用与结果提示。
 * 统计与任务占用轮询在 09g-settings-panels（加载早于本段）。

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

function clearCoverCache() {
  MLD.cmd.run("ui.confirmDo", tr("清理封面缓存"),
    tr("清理 <code>data/covers</code> 下所有「曲库无引用」的封面：包括内容寻址缓存（<code>obj/</code>）、旧版 <code>embedded-*.jpg</code> 和专辑目录缩略图（32/64 位十六进制命名，删除后按需重建）。<br>刚写入 2 分钟内的文件会保留（防止误删正在落盘的新封面），正在扫描时会被拒绝；专辑目录里的 <code>cover.jpg</code> 和音乐文件不会被删除。"),
    tr("确认清理"), async () => {
      const btn = $("#btnCoverGc");
      if (btn) { btn.disabled = true; btn.textContent = tr("清理中…"); }
      try {
        const d = await api("/api/cover/gc", { method: "POST" });
        // 删除失败或文件无法检查（权限/IO）时都用警告色，别让用户以为全部成功。
        const trouble = Number(d.failed || 0) + Number(d.stat_failed || 0);
        const msg = d.message_code
          ? trApiItem({ error_code: d.message_code, error_params: d.message_params, error: d.message })
          : (trServer(d.message) || tr("封面缓存已清理"));
        toast(msg, trouble > 0 ? "warn" : "ok");
      } catch (e) {
        toast(tr("清理失败：{error}", { error: e.message }), "err");
      } finally {
        if (btn) btn.textContent = tr("清理封面缓存");
        await loadCacheInfo();
      }
    });
}

function clearPlayCache() {
  MLD.cmd.run("ui.confirmDo", tr("清理试听缓存"),
    tr("只会删除 <code>data/playcache</code> 里的试听副本，不会碰音乐库和歌词。<br>删除后下次试听会按需重新生成。"),
    tr("确认清理"), async () => {
      const btn = $("#btnCacheClear");
      if (btn) { btn.disabled = true; btn.textContent = tr("清理中…"); }
      try {
        const d = await api("/api/cache/clear", { method: "POST" });
        toast(d.message_code
          ? trApiItem({ error_code: d.message_code, error_params: d.message_params, error: d.message })
          : (trServer(d.message) || tr("试听缓存已清理")), "ok");
      } catch (e) {
        toast(tr("清理失败：{error}", { error: e.message }), "err");
      } finally {
        if (btn) btn.textContent = tr("清理试听缓存");
        await loadCacheInfo();
      }
    });
}

/* 缓存清理入口。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.settings = MLD.settings || {};
Object.assign(MLD.settings, { clearCoverCache, clearPlayCache });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr, trAuditAction } = MLD.i18n;
const { $, $$ } = MLD.dom;
const { api, esc, toast } = MLD.core;
const { hideModal, showModal } = MLD.ui;
const { checkCookies } = MLD.services;
const { loadOrgStyle } = MLD.regions;
const { loadCacheInfo } = MLD.settings;
const { loadDirProbe, stopDirProbeTimer } = MLD.settings;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

/* ---------------- 设置 ---------------- */

/* ---------------- 操作记录 ---------------- */

async function openAuditHistory() {
  try {
    const d = await api("/api/audit?limit=200");
    const items = d.items || [];
    const rows = items.map(it => {
      const status = Number(it.status || 0);
      const code = String(it.action_code || "");
      const cls = status >= 400 ? "bad" : ((code === "config_restore" || code === "config_restore_corrupt") ? "warn" : "");
      return `<tr>
        <td>${esc(it.time || "")}</td>
        <td class="${cls}">${esc(trAuditAction(code, it.action || ""))}</td>
        <td>${esc(it.user || "-")}</td>
        <td>${status ? esc(String(status)) : "-"}</td>
        <td>${esc(it.detail || it.target || "")}</td>
      </tr>`;
    }).join("");
    showModal(tr("操作记录"), tr("最近 200 条写操作与备份回滚"), `
      <div class="hint" style="margin-bottom:12px">${tr("只记录动作、目标、操作者和结果，不保存 Cookie、密码或请求正文。新记录在前。")}</div>
      ${rows ? `<table><thead><tr><th>${tr("时间")}</th><th>${tr("动作")}</th><th>${tr("操作者")}</th><th>${tr("状态")}</th><th>${tr("说明")}</th></tr></thead><tbody>${rows}</tbody></table>` : `<div class="empty">${tr("还没有操作记录。保存设置、扫描、修复、写歌词或还原备份后会出现在这里。")}</div>`}
    `, `<button class="btn small ghost" id="auditModalClose">${tr("关闭")}</button>`);
    const close = $("#auditModalClose");
    if (close) close.addEventListener("click", () => hideModal());
  } catch (e) {
    toast(tr("读取操作记录失败：{error}", { error: e.message }), "err");
  }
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
  // 「最近入库」已经移到左侧「待整理」组，不再是设置页，这里不再按需拉账本。
  const panels = $("#drawerPanels");
  if (panels) panels.scrollTop = 0;
  if (name === "library") {
    loadCacheInfo();
    if (MLD.shared.drawerOpen) loadDirProbe();
    loadOrgStyle();
  } else {
    stopDirProbeTimer();
    if (MLD.shared.cacheBusyTimer) { clearTimeout(MLD.shared.cacheBusyTimer); MLD.shared.cacheBusyTimer = null; }
  }
  if (name === "cookie") checkCookies();
}

/* 设置抽屉辅助：操作记录、页签切换与目录候选。 */
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.settings = MLD.settings || {};
Object.assign(MLD.settings, { openAuditHistory, setDrawerTab });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { api, toast } = MLD.core;
const { fillOrgForm } = MLD.tools;
const { escapeAttr } = MLD.tools;
const { setDrawerOpen } = MLD.tools;
const { loadSourceHealth } = MLD.services;
const { renderCookieSaved } = MLD.services;
const { invalidateCookieState } = MLD.services;
const { loadRegions } = MLD.regions;
const { loadAutoScrapeState } = MLD.settings;
const { setWecomHookSaved } = MLD.settings;
const { setDrawerTab } = MLD.settings;

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;
// 页签切换在辅助分段里先加载。

async function openDrawer(tab) {
  // 安装脚本写入的音乐库路径在后端 config.json 里，打开设置时重新拉一次，保证直接带出而不是空框。
  // 拉取失败时绝不能按"空配置"回填：一旦保存就把 music_dirs 等写成空数组，等于清空用户配置。
  S.configLoadFailed = false;
  try { S.config = await api("/api/config"); } catch (e) {
    S.configLoadFailed = true;
    toast(tr("读取设置失败，本次不提供保存：{error}", { error: e.message }), "err");
  }
  const cfgSaveBtn = $("#cfgSave");
  if (cfgSaveBtn) {
    cfgSaveBtn.disabled = !!S.configLoadFailed;
    cfgSaveBtn.title = S.configLoadFailed ? tr("读取设置失败，请关闭后重试") : "";
  }
  const c = S.config;
  $("#cfgDirs").value = (c.music_dirs || []).join("\n");
  $("#cfgScore").value = c.min_match_score != null ? c.min_match_score : 65;
  $("#cfgExisting").value = c.existing_compare || "auto";
  $("#cfgExclude").value = (c.exclude_dirs || []).join(",");
  $("#cfgArtistAliases").value = (c.artist_aliases || []).join("\n");
  $("#cfgArtistSeed").checked = c.artist_alias_seed !== false;
  fillOrgForm(c);
  // 打开设置时顺手拉一次地区缓存，别让面板一直空着。
  loadRegions(false);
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
  $("#cfgVerifySkipInstr").checked = c.verify_skip_instrumental !== false;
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
  $("#cfgMailPass").placeholder = n.email_pass_set ? tr("已保存授权码，留空保持不变") : tr("留空则保持原密码");
  $("#cfgMailFrom").value = n.email_from || "";
  $("#cfgMailTo").value = n.email_to || "";
  $("#cfgNotifyWecom").checked = !!n.wecom_enabled;
  $("#cfgWecomHook").value = "";
  setWecomHookSaved(!!n.wecom_webhook_set);
  $("#cfgWecomHook").placeholder = n.wecom_webhook_set ? tr("已保存 Webhook，留空保持不变；填新值可覆盖") : "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...";
  $("#cfgNotifyDownload").checked = n.on_download !== false;
  $("#cfgNotifyAuto").checked = n.on_auto !== false;
  $("#cfgNotifyError").checked = n.on_error !== false;
  $("#cfgNotifyIngest").checked = !!n.on_ingest;
  $("#cfgUser").value = c.username || "admin";
  $("#cfgPwd").value = "";
  $("#cfgPwdCur").value = "";
  $("#cfgListenPort").value = c.listen_port || 8899;
  setDrawerTab(tab || "library");
  setDrawerOpen(true);
  loadSourceHealth(false);
  loadAutoScrapeState();
}

// 自动整理配置回填：设置抽屉与待整理工作台共用同一份表单。
// 库根下第一层文件夹名，给「地区类别表」的文件夹名一列当候选：
// 用户库里可能叫「1」「中文」这种看不出地区的名字，只能由他来指定。
let catDirCandidates = null;

async function loadCatDirCandidates(force) {
  const list = $("#orgCatDirList");
  if (!list) return;
  if (!catDirCandidates || force) {
    try {
      const d = await api("/api/library/top-dirs");
      catDirCandidates = (d && d.names) || [];
    } catch (e) {
      catDirCandidates = [];
      return;
    }
  }
  list.innerHTML = catDirCandidates
    .map(n => `<option value="${escapeAttr(n)}"></option>`)
    .join("");
}

/* 打开设置抽屉：回填配置、Cookie 状态与通知字段。 */

MLD.cmd.on("settings.loadCatDirCandidates", loadCatDirCandidates);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.settings = MLD.settings || {};
Object.assign(MLD.settings, { loadCatDirCandidates, openDrawer });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { api, esc, toast } = MLD.core;
const { startJob } = MLD.actions;
const { hideModal, showModal } = MLD.ui;
const { openDrawer } = MLD.settings;

/*

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

/* ---------------- 全自动弹窗 ---------------- */
function openAutoModal() {
  if (!(S.config.music_dirs || []).length) {
    toast(tr("请先在「目录设置」里添加音乐库路径"), "err");
    return openDrawer();
  }
  const scope = S.selAlbums.size;
  showModal(tr("全自动整理"), tr("全库走完整流程：扫描 → 专辑匹配 → 纯音乐 → 下载/补轴 → 本地修复 → 简繁/中英/抬头"), `
    <div class="checks">
      <label><input type="checkbox" id="autoDry"> ${tr("仅预检，不写入任何文件")}</label>
      <label><input type="checkbox" id="autoLocal" checked> ${tr("本地修复：乱码、时间轴、文件名、重复行，并统一简繁/中英/抬头")}</label>
      <label><input type="checkbox" id="autoDl" checked> ${tr("匹配缺失歌词 / 已有歌词但无时间轴（智能择优源）")}</label>
      <label><input type="checkbox" id="autoAlbum" checked> ${tr("先自动匹配平台专辑；失败后按单曲逐首补")}</label>
      <label><input type="checkbox" id="autoInst" checked> ${tr("纯音乐自动写占位歌词")}</label>
      <label><input type="checkbox" id="autoMeta" checked> ${tr("自动补齐歌词抬头（ti / ar / al）")}</label>
      <label><input type="checkbox" id="autoTag"> ${tr("同时刮削音频标签 / 封面（会改写音频文件并嵌入封面）")}</label>
      <label><input type="checkbox" id="autoScope" ${scope ? "" : "disabled"} ${scope ? "checked" : ""}> ${tr("仅处理已选 {n} 张专辑（不勾选则整个音乐库）", { n: scope || 0 })}</label>
    </div>
    <div class="hint">${tr("简繁：{zh}；中英：{bi}。真正写入前会在原目录留底并做写后校验，校验不过自动还原；勾选「仅预检」则只报告计划，不改任何文件。", {
      zh: esc({off: tr("不转换"), t2s: tr("繁转简"), s2t: tr("简转繁")}[S.zhMode] || S.zhMode),
      bi: esc({inter: tr("交错"), merge: tr("合并"), std: tr("标准")}[S.bi] || S.bi),
    })}</div>
    <div class="cand-foot"><button class="btn small ghost" id="autoCancel">${tr("取消")}</button>
      <button class="btn primary" id="autoStart">${tr("开始整理")}</button></div>`);
  $("#autoCancel").addEventListener("click", () => hideModal());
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
    await startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }), tr("启动全自动"));
  });
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.pages = MLD.pages || {};
MLD.pages.settings = MLD.pages.settings || {};
Object.assign(MLD.pages.settings, { openAutoModal });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { toast } = MLD.core;
const { selectedTracksInDir } = MLD.tree;
const { openDirTagsEditor } = MLD.tree;
const { albumScopeIds, flagTracks, markAlbums } = MLD.main;
const { selectedTrackIds } = MLD.main;
const { batchFixSelected } = MLD.main;
const { selectCurrentList } = MLD.main;
const { viewAlbums } = MLD.detail;
const { downloadAlbums, downloadTracks } = MLD.actions;
const { batchFixAlbums, batchFixTracks, matchAlbums, verifyContent } = MLD.actions;
const { autoProcessAlbums, scrapeAlbumTags, scrapeTrackTags } = MLD.actions;

/* 顶部“更多工具”菜单动作：从 10-init.js 拆出的导航模块。
 * 只暴露 MLD.nav.bindMenuActions，事件绑定细节留在模块内部。

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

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
          if (!S.dirFilter) return toast(tr("请先在左侧选一个目录"), "err");
          if (!selectedTracksInDir(S.dirFilter).length) return toast(tr("请先在右侧勾选要修改的曲目"), "err");
          openDirTagsEditor(S.dirFilter); break;
        case "album_verify":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          await verifyContent(aids); break;
        case "album_plan":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          await autoProcessAlbums(aids, tr("整理所选（{n} 张）", { n: aids.length })); break;
        case "album_auto":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          await autoProcessAlbums(aids); break;
        case "album_match":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          matchAlbums(aids); break;
        case "album_autoresolve": {
          const list = aids.length ? aids : viewAlbums().map(a => a.id);
          if (!list.length) return toast(tr("当前没有可自动匹配的专辑"), "err");
          await MLD.cmd.run("actions.resolveAlbums", list, true);
          break;
        }
        case "album_download":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          await downloadAlbums(aids); break;
        case "album_resolve":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          MLD.cmd.run("actions.resolveAlbums", aids, true); break;
        case "album_tag":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          await scrapeAlbumTags(aids); break;
        case "album_redownload":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          await downloadAlbums(aids, true); break;
        case "album_mark":
          await markAlbums(aids, "perfect", true); break;
        case "album_fix":
          await batchFixAlbums(aids); break;
        case "track_download":
          await downloadTracks(tids); break;
        case "track_tag":
          if (!tids.length) return toast(tr("先勾选曲目"), "err");
          await scrapeTrackTags(tids); break;
        case "track_quick_severe":
          await batchFixSelected("high"); break;
        case "track_quick_warn":
          await batchFixSelected("warn"); break;
        case "track_mark":
        case "track_perfect":
          if (!tids.length) return toast(tr("先勾选曲目"), "err");
          MLD.cmd.run("ui.confirmDo", tr("跳过并锁定"), tr("将把选中的 {n} 首标为「已处理」。歌词文件不会被修改，之后不会反复提示这些问题。", { n: tids.length }), tr("确认锁定"), () => flagTracks(tids, "perfect", true));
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
      toast(tr("操作失败：{error}", { error: err.message }), "err");
    }
  });
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.nav = MLD.nav || {};
Object.assign(MLD.nav, { bindMenuActions });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { $, $$ } = MLD.dom;
const { openToolPage } = MLD.tools;
const { renderToolFolders, setToolFolder } = MLD.tools;
const { scanCue } = MLD.services;
const { splitCue, tagCue } = MLD.services;
const { runOrganize } = MLD.organize;
const { renderIntakeList } = MLD.intake;
const { setIntakeScope } = MLD.intake;
const { applyOrgPreset, detectOrgStyle } = MLD.regions;
const { forgetRegion, runRegionCheck, setRegionCategory } = MLD.regions;
const { openDrawer } = MLD.settings;

/* 工具页与待整理/地区表事件：CUE 分割、整理参数、工具页 tab、文件夹分组、
 * 最近入库的分页与选中、地区表的「忘记 / 归类」。
 * 从 10b1 按连续区间拆出，绑定顺序与拆分前一致。
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

function bindToolEvents() {
  const btnCueScan = $("#btnCueScan");
  if (btnCueScan) btnCueScan.addEventListener("click", scanCue);
  const cueBody = $("#cueBody");
  if (cueBody) {
    cueBody.addEventListener("click", (ev) => {
      const tagBtn = ev.target.closest("[data-cuetag]");
      if (tagBtn) { tagCue(tagBtn); return; }
      const btn = ev.target.closest("[data-cuesplit]");
      if (btn) splitCue(btn);
    });
  }
  const btnOrgRun = $("#btnOrgRun");
  if (btnOrgRun) btnOrgRun.addEventListener("click", runOrganize);
  const selOrgStyle = $("#cfgOrgStyle");
  if (selOrgStyle) selOrgStyle.addEventListener("change", applyOrgPreset);
  const btnOrgDetect = $("#btnOrgDetect");
  if (btnOrgDetect) btnOrgDetect.addEventListener("click", detectOrgStyle);
  const btnRegionCheck = $("#btnRegionCheck");
  if (btnRegionCheck) btnRegionCheck.addEventListener("click", runRegionCheck);
  // 左侧「待整理」下的两个页面：和歌手/专辑、目录一样是四个互斥的 tab。
  // 工具页入口：待整理 / CUE 分割 / 最近入库，和歌手-专辑、目录互斥。
  $$(".side-tab[data-tool]").forEach(b => b.addEventListener("click", () => {
    const name = b.getAttribute("data-tool");
    if (S.toolPage === name) return;
    openToolPage(name);
  }));
  // 工具页左侧的文件夹分组：只过滤右侧列表，不重新请求。
  const toolTree = $("#toolTree");
  if (toolTree) {
    toolTree.addEventListener("click", (ev) => {
      const row = ev.target.closest("[data-intake-id]");
      if (row) {
        S.intakeSel = row.getAttribute("data-intake-id");
        renderIntakeList();
        MLD.cmd.run("intake.renderIntakeDetail");
        return;
      }
      const b = ev.target.closest("[data-folder]");
      if (!b) return;
      setToolFolder(S.toolPage, b.getAttribute("data-folder") || "");
      renderToolFolders();
      if (S.toolPage === "organize" && S.orgPreviewData) MLD.cmd.run("organize.renderOrganizePreview", S.orgPreviewData);
      if (S.toolPage === "cue" && S.cueData) MLD.cmd.run("services.renderCueList", S.cueData);
    });
  }
  const intakeScopeTabs = $("#intakeScopeTabs");
  if (intakeScopeTabs) {
    intakeScopeTabs.addEventListener("click", (ev) => {
      const btn = ev.target.closest("[data-intake-scope]");
      if (btn) setIntakeScope(btn.getAttribute("data-intake-scope"));
    });
  }
  const btnIntakeReload = $("#btnIntakeReload");
  if (btnIntakeReload) btnIntakeReload.addEventListener("click", () => MLD.cmd.run("intake.loadQueue"));
  // 整理参数统一放回设置里：工作台的「整理设置」只是打开设置抽屉的快捷入口。
  const btnToolCfg = $("#btnToolCfg");
  if (btnToolCfg) btnToolCfg.addEventListener("click", () => openDrawer("library"));
  // 地区缓存列表里的「忘记」：删掉一条，下次识别会重新查。
  const orgRegionBody = $("#orgRegionBody");
  if (orgRegionBody) {
    orgRegionBody.addEventListener("click", (ev) => {
      const btn = ev.target.closest("[data-regionforget]");
      if (btn) {
        forgetRegion(btn.getAttribute("data-regionforget"));
        return;
      }
      // 「归类」：把同行输入框里的类别固定给这位艺人。
      const setBtn = ev.target.closest("[data-regionset]");
      if (setBtn) {
        const key = setBtn.getAttribute("data-regionset");
        const inp = ev.target.closest("td").querySelector("[data-regioncat]");
        setRegionCategory(key, inp ? inp.value : "");
      }
    });
  }
}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.events = MLD.events || {};
Object.assign(MLD.events, { bindToolEvents });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { currentLang, setLang } = MLD.i18n;
const { $, $$ } = MLD.dom;
const { openStatTracks } = MLD.library;
const { setMoreTools, setSidebar } = MLD.detail;
const { catDirSeedRows } = MLD.tools;
const { closeDrawer } = MLD.tools;
const { bindCatDirRows } = MLD.tools;
const { previewOrganize } = MLD.organize;
const { setDrawerTab } = MLD.settings;
const { openDrawer } = MLD.settings;
const { bindToolEvents } = MLD.events;

/* 主界面与工具页事件：统计卡、设置入口、抽屉、侧栏、工具页、待整理/地区表。
 * 从 10b-bind-events.js 按连续区间拆出，保持原有绑定顺序。
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

function bindMainEvents() {

  $("#stats").addEventListener("click", e => {
    const stat = e.target.closest("[data-stat]");
    if (stat) openStatTracks(stat.getAttribute("data-stat"));
  });
  $("#btnSettings").addEventListener("click", () => openDrawer("library"));
  const themeBtn = $("#btnTheme");
  if (themeBtn) themeBtn.addEventListener("click", () => openDrawer("appearance"));
  const langSel = $("#cfgLang");
  if (langSel) {
    langSel.value = currentLang();
    langSel.addEventListener("change", () => {
      setLang(langSel.value);
      location.reload();
    });
  }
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
  $("#cfgSave").addEventListener("click", MLD.pages.settings.saveConfig);
  const btnOrgPreview = $("#btnOrgPreview");
  if (btnOrgPreview) btnOrgPreview.addEventListener("click", previewOrganize);
  // 两个开关勾掉时灰掉它管着的输入框：免得用户改了规则/映射，却发现没生效。
  const regionOn = $("#cfgOrgRegionOn");
  if (regionOn) regionOn.addEventListener("change", () => {
    $$("#cfgOrgCategories, #cfgOrgRegionDefault").forEach(el => { el.disabled = !regionOn.checked; });
    $$("#orgCatDirRows input").forEach(el => { el.disabled = !regionOn.checked; });
  });
  // 地区类别表：行内编辑与「新增类别」。
  bindCatDirRows();
  const btnCatDirAdd = $("#btnCatDirAdd");
  if (btnCatDirAdd) btnCatDirAdd.addEventListener("click", () => {
    if (!MLD.shared.catDirRows.length) MLD.shared.catDirRows = catDirSeedRows();
    // 末尾已经是一行空的，就别再叠一行空的：否则满屏「新类别」看不出真假。
    const lastRow = MLD.shared.catDirRows[MLD.shared.catDirRows.length - 1];
    const blank = lastRow && !String(lastRow.cat || "").trim()
      && !String(lastRow.dir || "").trim() && !String(lastRow.codes || "").trim();
    if (!blank) {
      MLD.shared.catDirRows.push({ cat: "", dir: "", codes: "" });
      MLD.cmd.run("tools.renderCatDirRows");
    }
    const last = $$("#orgCatDirRows [data-k=cat]").pop();
    if (last) { last.focus(); last.scrollIntoView({ block: "nearest" }); }
  });
  const splitOn = $("#cfgOrgSplitOn");
  if (splitOn) splitOn.addEventListener("change", () => {
    $$("#cfgOrgSplitMode, #cfgOrgSplitMale, #cfgOrgSplitFemale, #cfgOrgSplitGroup")
      .forEach(el => { el.disabled = !splitOn.checked; });
  });

  // 工具页 / 待整理 / 地区表的事件在 10b1a（加载晚于本段），运行时调用。
  bindToolEvents();

}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.events = MLD.events || {};
Object.assign(MLD.events, { main: bindMainEvents });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { $ } = MLD.dom;
const { api, API_BASE, toast } = MLD.core;
const { loadSourceHealth } = MLD.services;
const { clearCookie } = MLD.services;
const { invalidateCookieState, scheduleCookieCheck } = MLD.services;
const { lookupArtistAliases, runNetprobe } = MLD.services;
const { organizeAlbum, organizeOne } = MLD.organize;
const { openOrgAlbumTagEditor } = MLD.organize;
const { openOrgTagEditor } = MLD.organize;
const { triggerAutoScrape } = MLD.settings;
const { testNotifyChannel } = MLD.settings;
const { refreshDirProbe } = MLD.settings;
const { clearCoverCache, clearPlayCache } = MLD.settings;
const { openAuditHistory } = MLD.settings;

/* 整理预览、设置与服务事件：标签编辑器、探测、Cookie、通知、密码、缓存、别名。
 * 从 10b-bind-events.js 按连续区间拆出，保持原有绑定顺序。


 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

function bindSettingsEvents() {

  // 预览表格代理：[data-orgsrc] 按钮 = 手动入库单条
  const orgPreviewBody = $("#orgPreviewBody");
  if (orgPreviewBody) {
    orgPreviewBody.addEventListener("click", (ev) => {
      const tagBtn = ev.target.closest("[data-orgtag]");
      if (tagBtn) {
        openOrgTagEditor(tagBtn.getAttribute("data-orgtag"));
        return;
      }
      const albumTagBtn = ev.target.closest("[data-orgalbumtag]");
      if (albumTagBtn) {
        openOrgAlbumTagEditor(albumTagBtn.getAttribute("data-orgalbumtag"), albumTagBtn.getAttribute("data-orgalbumtaglabel") || "");
        return;
      }
      const albumBtn = ev.target.closest("[data-orgalbum]");
      if (albumBtn) {
        organizeAlbum(albumBtn.getAttribute("data-orgalbum"), albumBtn.getAttribute("data-orgalbumname") || "", albumBtn);
        return;
      }
      const btn = ev.target.closest("[data-orgsrc]");
      if (!btn) return;
      const row = btn.closest("tr");
      const input = row ? row.querySelector(".org-dst") : null;
      const dst = input ? input.value.trim() : "";
      const res = row ? row.querySelector(".org-res") : null;
      if (!dst) {
        if (res) { res.style.color = "#c0392b"; res.textContent = tr("目标路径不能为空"); }
        return;
      }
      const overwrite = btn.getAttribute("data-orgov") === "1";
      if (overwrite && !window.confirm(tr("库里已有同名文件，入库会把它替换掉（旧文件删除，不能恢复）。确定覆盖？"))) return;
      organizeOne(btn.getAttribute("data-orgsrc"), dst, overwrite, row);
    });
  }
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
    if (!current_password) return toast(tr("请先填写当前密码"), "err");
    if (password && password.length < 8) return toast(tr("新密码至少 8 位"), "err");
    if (!password && !username) return toast(tr("没有要修改的内容"), "err");
    try {
      const r = await api("/api/password", {
        method: "POST", body: JSON.stringify({ username, password, current_password })
      });
      $("#cfgPwd").value = "";
      if (curInput) curInput.value = "";
      if (password) {
        toast(tr("账号密码已更新，其它设备的登录已失效，请重新登录"), "ok");
        setTimeout(() => location.replace((API_BASE || "") + "/"), 800);
      } else {
        toast(tr("账号已更新：{name}", { name: r.username || username }), "ok");
      }
      MLD.cmd.run("settings.refreshData");
    } catch (e) {
      toast(tr("保存失败：{error}", { error: e.message }), "err");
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
  const btnCoverGc = $("#btnCoverGc");
  if (btnCoverGc) btnCoverGc.addEventListener("click", clearCoverCache);
  const btnAliases = $("#btnArtistLookup");
  if (btnAliases) btnAliases.addEventListener("click", lookupArtistAliases);

}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.events = MLD.events || {};
Object.assign(MLD.events, { settings: bindSettingsEvents });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { tr } = MLD.i18n;
const { restoreMode, saveMode } = MLD.stateApi;
const { $, $$ } = MLD.dom;
const { NOTICE, api, API_BASE, closeNotice, toast } = MLD.core;
const { selectCurrentList } = MLD.main;
const { bindGridSearch } = MLD.detail;
const { startJob, syncJobbarSpace } = MLD.actions;
const { hideModal } = MLD.ui;
const { closeJobDetail, openJobDetail } = MLD.jobs;
const { cancelJob } = MLD.jobs;
const { closeToolPage } = MLD.tools;
const { closeDrawer } = MLD.tools;
const { checkUpdateNow } = MLD.about;
const { openDrawer } = MLD.settings;
const { bindMenuActions } = MLD.nav;

/* 任务、弹窗与全局事件：扫描、选择、任务详情、Esc、复制、模式切换。
 * 从 10b-bind-events.js 按连续区间拆出，保持原有绑定顺序。



 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

function bindJobsEvents() {

  $("#btnScan").addEventListener("click", async () => {
    if (!(S.config.music_dirs || []).length) { toast(tr("请先添加音乐目录"), "err"); return openDrawer(); }
    const full = !!($("#scanFull") && $("#scanFull").checked);
    await startJob(api("/api/scan", { method: "POST", body: JSON.stringify(Object.assign({ bi: S.bi || "std" }, full ? { full: true } : {})) }),
                   full ? tr("扫描（全量）") : tr("扫描"));
  });

  $("#btnAuto").addEventListener("click", MLD.pages.settings.openAutoModal);
  $("#btnSelectAll").addEventListener("click", () => {
    if (S.view === "detail" && S.currentAlbum) {
      // 专辑详情里「全选当前」= 勾上这张专辑的所有曲目，方便批量标记
      const al = (S.lib.albums || []).find(a => a.id === S.currentAlbum);
      (al && al.tracks || []).forEach(t => S.selTracks.add(t.id));
      MLD.cmd.run("main.render");
      return;
    }
    // 列表/曲目页只选当前这一屏列表，不再悄悄选全库
    selectCurrentList(true);
  });
  $("#btnClearSel").addEventListener("click", () => {
    S.selAlbums.clear(); S.selArtists.clear(); S.selTracks.clear();
    MLD.cmd.run("tree.renderTree"); MLD.cmd.run("main.render");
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

  $$("#sideTabs .side-tab[data-stab]").forEach(b => b.addEventListener("click", () => {
    if (S.toolPage) closeToolPage();
    const tab = b.getAttribute("data-stab");
    if (tab === S.sideTab) return;
    // 两种模式各自保存/还原状态，互不干扰；不再共用一套字段、不再硬重置。
    saveMode(S.sideTab);
    restoreMode(tab);
    $$("#sideTabs .side-tab[data-stab]").forEach(x => x.classList.toggle("active", x === b));
    const input = $("#treeSearch");
    if (input) {
      input.value = S.treeSearch;
      input.placeholder = tab === "dir" ? tr("搜索目录 / 歌曲") : tr("搜索歌手 / 专辑 / 歌曲");
    }
    MLD.cmd.run("tree.renderTree");
    MLD.cmd.run("main.render");
  }));
  $("#treeSearch").addEventListener("input", e => { S.treeSearch = e.target.value; MLD.cmd.run("tree.renderTree"); });
  bindGridSearch();
  $("#jobDetail").addEventListener("click", () => openJobDetail());
  $("#jobModalClose").addEventListener("click", () => closeJobDetail());
  $("#jobClose").addEventListener("click", () => { $("#jobbar").classList.add("hidden"); $("#jobbarSlot").classList.add("hidden"); syncJobbarSpace(); });
  $("#jobCancel").addEventListener("click", () => cancelJob());
  $("#modalClose").addEventListener("click", () => hideModal());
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
      toast(tr("已复制到剪贴板"));
    } catch (e) {
      const ta = document.createElement("textarea");
      ta.value = text; ta.style.position = "fixed"; ta.style.opacity = "0";
      document.body.appendChild(ta); ta.select();
      try { document.execCommand("copy"); toast(tr("已复制到剪贴板")); }
      catch (_) { toast(tr("复制失败，请手动选中文本"), "err"); }
      ta.remove();
    }
  });

}
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */
MLD.events = MLD.events || {};
Object.assign(MLD.events, { jobs: bindJobsEvents });
})(window.MLD = window.MLD || {});
(function (MLD) {
const { main } = MLD.events;
const { settings } = MLD.events;
const { jobs } = MLD.events;

/* 事件绑定编排：按原顺序调用三个域模块，不在这里写具体事件。
 * 通过 MLD.init.register 注册，99-boot.js 统一执行。
 * @sideeffect 本段唯一职责就是把 bindEvents 登记进初始化钩子
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

function bindEvents() {
  main();
  settings();
  jobs();
}

MLD.init.register(bindEvents);
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */

})(window.MLD = window.MLD || {});
(function (MLD) {
const { applyI18nDOM, tr, trApi } = MLD.i18n;
const { $ } = MLD.dom;
const { api, API_BASE, apiUrl, toast } = MLD.core;
const { initTheme, markEmbedded } = MLD.core;
const { loadConfig, loadLibrary, loadStatus } = MLD.library;
const { isNarrow, setMoreTools, setSidebar } = MLD.detail;
const { ensureScanBusyPoll } = MLD.jobs;
const { checkLibraryAutoRefresh, startLibraryAutoRefresh } = MLD.settings;
const { loadVersion } = MLD.about;
const { openDrawer } = MLD.settings;

/* 启动编排：只做 health 检查、初始化钩子、首屏数据加载。
 * 具体页面逻辑在 09x/10x 模块里，本文件不绑定业务事件。

 * @sideeffect 本段就是启动入口本身：加载时立刻跑 boot()，是全应用唯一允许的
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const S = MLD.state;

(async function boot() {
  markEmbedded();
  applyI18nDOM(document);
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
          tr("配置文件损坏，已停止首次设置与配置写入。") +
          (health.config_backup ? tr(" 可用恢复源：{path}", { path: health.config_backup }) : tr(" 未找到可用备份。"));
        if (!health.config_restore_allowed) $("#btnRestoreConfig").hidden = true;
      }
    }
    if (health && (health.first_setup || health.must_change_password)) {
      location.replace((API_BASE || "") + "/login.html");
      return;
    }
  } catch (e) { /* 探不到就继续正常启动 */ }
  initTheme();
  await MLD.init.run();
  const restoreCfgBtn = $("#btnRestoreConfig");
  if (restoreCfgBtn) {
    restoreCfgBtn.addEventListener("click", async () => {
      if (!confirm(tr("从最近的配置备份恢复会覆盖当前 config.json，继续？"))) return;
      restoreCfgBtn.disabled = true;
      restoreCfgBtn.textContent = tr("恢复中…");
      try {
        const r = await fetch(apiUrl("/api/config/restore-corrupt"), { method: "POST" });
        const j = await r.json().catch(() => ({}));
        if (!r.ok) { const err = new Error(j.error || ("HTTP " + r.status)); err.api = j.error ? j : { error: err.message }; throw err; }
        toast(tr("配置已恢复，正在重新载入"), "ok");
        setTimeout(() => location.reload(), 700);
      } catch (e) {
        toast(tr("恢复失败：{error}", { error: trApi(e.api || { error: e.message }) }), "err");
        restoreCfgBtn.disabled = false;
        restoreCfgBtn.textContent = tr("从备份恢复配置");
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
  // 放在 try 之外：即使曲库接口暂时失败，按钮锁也要跟着后端槽位走。
  ensureScanBusyPoll(); // 跨客户端占用：别的设备在扫描时锁住「扫描音乐库」
  try {
    await loadConfig();
    await loadStatus();
    await loadLibrary();
    MLD.shared.libStatsSig = JSON.stringify(S.stats || {}); // 建立基线，避免首次轮询误报
    startLibraryAutoRefresh();
    // 首次使用引导：没有音乐目录时自动打开设置抽屉的「乐库目录」tab。
    // 首次安装直接在登录页设置管理员账号和密码，登录后在这里引导填音乐目录。
    if (!(S.config.music_dirs || []).length) {
      toast(tr("首次使用：请先填写音乐库目录"), "ok");
      setTimeout(() => openDrawer("library"), 600);
    }
  } catch (e) {
    toast(tr("初始化失败：{error}", { error: e.message }), "err");
  }
})();
/* 自动包回：本段源码是 ES module，构建时转成 IIFE 并挂到命名空间 */

})(window.MLD = window.MLD || {});
