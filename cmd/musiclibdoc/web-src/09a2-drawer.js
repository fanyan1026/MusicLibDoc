/*
 * @export shared: cacheBusyTimer, drawerOpen
 * @export tools: closeDrawer, setDrawerOpen
 * @import dom: $
 * @import settings: cacheSectionVisible, loadCacheInfo, loadDirProbe, stopDirProbeTimer
 * @import shared: cacheBusyTimer
 */
(function (MLD) {
const { $ } = MLD.dom;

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
    MLD.settings.stopDirProbeTimer();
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
    if (MLD.settings.cacheSectionVisible()) MLD.settings.loadDirProbe();
    // 同理：封面缓存按钮的「任务进行中」轮询也要求 MLD.shared.drawerOpen=true，
    // 首次打开时那次 MLD.settings.loadCacheInfo 不会起轮询，这里必须重新拉一次，
    // 否则有扫描/下载在跑时按钮会一直卡在禁用态，直到切标签或重开抽屉。
    if (MLD.settings.cacheSectionVisible()) MLD.settings.loadCacheInfo();
  } else if (!open && wasOpen) {
    document.body.style.top = "";
    window.scrollTo(0, drawerScrollY);
  }
}

function closeDrawer() {
  setDrawerOpen(false);
}

/* 设置抽屉开关：滚动锁定与关闭时停轮询。 */
Object.assign(MLD.tools, { setDrawerOpen, closeDrawer });
})(window.MLD = window.MLD || {});
