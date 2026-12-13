/*
 * @export jobs: SCAN_SLOT_KINDS, ensureScanBusyPoll, setScanBusy, syncScanBusy
 * @import dom: $
 * @import i18n: tr
 * @import net: api
 * @import cmd: on, run, run
 */
(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { tr } = MLD.i18n;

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
      const d = await MLD.net.api("/api/jobs");
      const next = !!(d && d.scan_busy);
      if (next !== !!S.scanBusyRemote) {
        S.scanBusyRemote = next;
        MLD.cmd.run("jobs.syncScanBusy");
      }
    } catch (e) { /* 网络抖动忽略，下次再试 */ }
  }, 4000);
}

MLD.jobs = MLD.jobs || {};

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("jobs.syncScanBusy", syncScanBusy);
Object.assign(MLD.jobs, { setScanBusy, SCAN_SLOT_KINDS, syncScanBusy, ensureScanBusyPoll });
})(window.MLD = window.MLD || {});
