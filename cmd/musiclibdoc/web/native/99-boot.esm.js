/* 原生 ES module 构建产物（源：web-src/99-boot.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./01a-theme.esm.js";
import "./01b-platforms.esm.js";
import "./02-library.esm.js";
import "./05-album-detail.esm.js";
import "./08-jobs2-scan-slot.esm.js";
import "./09-settings.esm.js";
import "./09f-about.esm.js";
import "./09h1-settings-open.esm.js";

/* 启动编排：只做 health 检查、初始化钩子、首屏数据加载。
 * 具体页面逻辑在 09x/10x 模块里，本文件不绑定业务事件。
 * @import about: loadVersion
 * @import core: api, API_BASE, apiUrl, initTheme, markEmbedded, toast
 * @import detail: isNarrow, setMoreTools, setSidebar
 * @import dom: $
 * @import i18n: applyI18nDOM, tr, trApi
 * @import init: run
 * @import jobs: ensureScanBusyPoll
 * @import library: loadConfig, loadLibrary, loadStatus

 * @import settings: checkLibraryAutoRefresh, openDrawer, startLibraryAutoRefresh
 * @sideeffect 本段就是启动入口本身：加载时立刻跑 boot()，是全应用唯一允许的
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { applyI18nDOM, tr, trApi } = MLD.i18n;import { $, api, API_BASE, apiUrl, toast } from "./01-core.esm.js";
import { initTheme, markEmbedded } from "./01a-theme.esm.js";
import { loadConfig, loadLibrary, loadStatus } from "./02-library.esm.js";
import { isNarrow, setMoreTools, setSidebar } from "./05-album-detail.esm.js";
import { ensureScanBusyPoll } from "./08-jobs2-scan-slot.esm.js";
import { checkLibraryAutoRefresh, startLibraryAutoRefresh } from "./09-settings.esm.js";
import { loadVersion } from "./09f-about.esm.js";
import { openDrawer } from "./09h1-settings-open.esm.js";
import { loadPlatforms } from "./01b-platforms.esm.js";

const S = MLD.state;

(async function boot() {
  markEmbedded();
  applyI18nDOM(document);
  // 平台清单先拉一次：专辑卡片上的来源标签、「手动查版本」的平台选项都靠它，
  // 失败也不影响首屏（各处都有兜底）。
  loadPlatforms();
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


