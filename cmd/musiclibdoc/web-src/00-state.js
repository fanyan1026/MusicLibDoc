(function (MLD) {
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

try {
  if (location.search.indexOf("statecheck=1") >= 0) stateCheck();
} catch (e) { /* 非浏览器环境忽略 */ }

/* ---------------- 前端模块命名空间 ----------------
 * 分段按 tools/split_web.py 的 CUTS 顺序拼成一个 app.js，但每块通过
 * window.MLD 暴露明确入口，内部函数留在各自的 IIFE 里，不再往全局堆符号。
 * 旧调用点已在各模块顶部改成 MLD 别名，没有新增全局。
 */
window.MLD = window.MLD || {};
MLD.state = S;
MLD.pages = MLD.pages || {};
MLD.init = MLD.init || { hooks: [] };
MLD.shared = MLD.shared || { refreshPromise: null, libStatsSig: null, modalRequestSeq: 0, catDirRows: [], cacheBusyTimer: null, drawerOpen: false };
MLD.init.register = function (fn) {
  if (typeof fn === "function") MLD.init.hooks.push(fn);
};
MLD.init.run = async function () {
  for (const fn of MLD.init.hooks) await fn();
};
MLD.stateApi = { setState, dumpState, stateCheck, defaultsForMode, saveMode, restoreMode, STATE_SCHEMA, MODE_STATE_KEYS, MODE_SET_KEYS };
})(window.MLD = window.MLD || {});
