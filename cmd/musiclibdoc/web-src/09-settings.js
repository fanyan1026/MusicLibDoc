/*
 * @export settings: checkLibraryAutoRefresh, refreshData, startLibraryAutoRefresh
 * @export shared: libStatsSig, refreshPromise
 * @import core: api, toast
 * @import detail: renderDetail
 * @import i18n: tr
 * @import intake: intakeDraftDirty, loadIntakeQueue
 * @import library: loadLibrary, loadStatus
 * @import main: renderMain
 * @import organize: orgMarkPreviewStale
 * @import shared: libStatsSig, refreshPromise
 */
(function (MLD) {
const S = MLD.state;
const { api, toast } = MLD.core;
const { tr } = MLD.i18n;
function refreshData() {
  // 并发调用合并成一次；全部拉完再统一重绘，避免扫描完成后统计、专辑、曲目三份数据不同步
  if (MLD.shared.refreshPromise) return MLD.shared.refreshPromise;
  MLD.shared.refreshPromise = Promise.all([MLD.library.loadLibrary(), MLD.library.loadStatus()])
    .then(() => {
      MLD.shared.libStatsSig = JSON.stringify(S.stats || {});
      MLD.main.renderMain();
      if (S.view === "detail") MLD.detail.renderDetail();
      // 顶部「最近入库」的待确认计数要跟着曲库一起更新；但用户正在改路径时
      // 不要整体重绘右侧详情，否则输入框会被重置回原值。
      if (typeof MLD.intake?.loadIntakeQueue === "function" && !MLD.intake.intakeDraftDirty()) MLD.intake.loadIntakeQueue();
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
    MLD.organize.orgMarkPreviewStale();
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
MLD.settings = MLD.settings || {};
Object.assign(MLD.settings, {
  refreshData, checkLibraryAutoRefresh, startLibraryAutoRefresh,
});
})(window.MLD = window.MLD || {});
