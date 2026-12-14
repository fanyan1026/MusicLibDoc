/* 原生 ES module 构建产物（源：web-src/00-state2-schema.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./00-state.esm.js";

/*
 * @export stateApi: MODE_SET_KEYS, MODE_STATE_KEYS, STATE_SCHEMA, defaultsForMode, dumpState, restoreMode, saveMode, setState, stateCheck
 * @import init: register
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
export const STATE_SCHEMA = {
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
export const MODE_STATE_KEYS = MODE_ALL_KEYS.filter(k => !STATE_SCHEMA[k].set);
export const MODE_SET_KEYS = MODE_ALL_KEYS.filter(k => STATE_SCHEMA[k].set);

export function defaultsForMode(tab) {
  const out = {};
  MODE_ALL_KEYS.forEach(k => { out[k] = STATE_SCHEMA[k].def(tab); });
  return out;
}

export function saveMode(tab) {
  const snap = {};
  MODE_STATE_KEYS.forEach(k => { snap[k] = S[k]; });
  MODE_SET_KEYS.forEach(k => { snap[k] = new Set(S[k]); });
  S.modes[tab] = snap;
}

export function restoreMode(tab) {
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
export function setState(patch) {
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
export function dumpState() {
  const replacer = (k, v) => (v instanceof Set ? Array.from(v) : v);
  try { console.log(JSON.stringify(S, replacer, 2)); } catch (e) { console.log(S); }
  return S;
}

// ?statecheck=1 打开：核对 S 上的字段与登记表是否一致。
// 只做检查，不改变任何运行时行为。
export function stateCheck() {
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

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.stateApi = MLD.stateApi || {};
Object.assign(MLD.stateApi, { MODE_SET_KEYS, MODE_STATE_KEYS, STATE_SCHEMA, defaultsForMode, dumpState, restoreMode, saveMode, setState, stateCheck });
