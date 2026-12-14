/* 原生 ES module 构建产物（源：web-src/09a2-drawer.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./09g-settings-panels.esm.js";
import "./09g3-settings-dirprobe.esm.js";

/*
 * @export tools: closeDrawer, setDrawerOpen
 * @import dom: $
 * @import settings: cacheSectionVisible, loadCacheInfo, loadDirProbe, stopDirProbeTimer
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

import { $ } from "./01-core.esm.js";
import { cacheSectionVisible, loadCacheInfo } from "./09g-settings-panels.esm.js";
import { loadDirProbe, stopDirProbeTimer } from "./09g3-settings-dirprobe.esm.js";

let drawerScrollY = 0;
export function setDrawerOpen(open) {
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

export function closeDrawer() {
  setDrawerOpen(false);
}

/* 设置抽屉开关：滚动锁定与关闭时停轮询。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.tools = MLD.tools || {};
Object.assign(MLD.tools, { closeDrawer, setDrawerOpen });
