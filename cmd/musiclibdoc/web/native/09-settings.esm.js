/* 原生 ES module 构建产物（源：web-src/09-settings.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02-library.esm.js";
import "./09b-organize.esm.js";
import "./09c0-intake-model.esm.js";

/*
 * @export settings: checkLibraryAutoRefresh, refreshData, startLibraryAutoRefresh
 * @import cmd: on, run
 * @import core: api, toast

 * @import i18n: tr
 * @import intake: intakeDraftDirty
 * @import library: loadLibrary, loadStatus

 * @import organize: orgMarkPreviewStale
 * @import cmd: on, run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { api, toast } from "./01-core.esm.js";
import { loadLibrary, loadStatus } from "./02-library.esm.js";
import { orgMarkPreviewStale } from "./09b-organize.esm.js";
import { intakeDraftDirty } from "./09c0-intake-model.esm.js";

const S = MLD.state;

// JOB_WRITES_LIBRARY 是会写曲库记录的任务类型：它们跑到一半统计（曲目数、缺歌词数、
// 问题数）就在变，自动刷新轮询必须让路，等任务收尾再统一刷新。
// 让路不会丢刷新：基线不更新，任务结束后那一轮轮询照样能发现变化并刷新。
const JOB_WRITES_LIBRARY = new Set([
  "scan", "watchscan", "auto", "resolve", "lossless",
  "fix", "download", "organize", "cue", "region",
]);
export function refreshData() {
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
export async function checkLibraryAutoRefresh() {
  try {
    const d = await api("/api/status");
    const sig = JSON.stringify(d.stats || {});
    if (MLD.shared.libStatsSig === null) { MLD.shared.libStatsSig = sig; return; } // 首次只建基线
    if (sig === MLD.shared.libStatsSig) return;
    // 有写库任务正在跑时跳过：任务结束时 finish() 自己会 refreshData，
    // 避免读到中途态触发多余刷新和误报。自动匹配专辑走 live_items 静默刷新，
    // 也不能在这里弹「曲库已更新」的提示。真假无损检测是每 20 首攒批写库，
    // 判成有损还会新增 fake_lossless 问题，中途统计一直在变——不跳过就会在
    // 检测过程中反复弹「曲库已更新，列表已自动刷新」。
    if ((d.running || []).some(j => JOB_WRITES_LIBRARY.has(j.kind))) return;
    // 曲库统计变了，说明后台扫描/自动入库搬过文件：待整理预览可能已经和磁盘
    // 不一致。先标过期，用户下次进入时重算；不要直接覆盖用户正在改的路径。
    orgMarkPreviewStale();
    await refreshData();
    toast(tr("曲库已更新，列表已自动刷新"), "ok");
  } catch (_) { /* 轮询失败静默，下一轮重试 */ }
}
export function startLibraryAutoRefresh() {
  // 30 秒一次；页面不可见时浏览器会节流定时器，回来时靠 visibilitychange 补一次。
  setInterval(() => {
    if (document.visibilityState === "visible") checkLibraryAutoRefresh().catch(() => {});
  }, 30000);
}

/* 设置抽屉核心入口：曲库刷新与自动刷新。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.settings = MLD.settings || {};
Object.assign(MLD.settings, { checkLibraryAutoRefresh, refreshData, startLibraryAutoRefresh });
