/* 原生 ES module 构建产物（源：web-src/10b3-events-jobs.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./00-state2-schema.esm.js";
import "./01-core.esm.js";
import "./04d1-tool-actions.esm.js";
import "./05a-album-grid.esm.js";
import "./06a-actions-core.esm.js";
import "./07-modal.esm.js";
import "./08a1-job-modal.esm.js";
import "./08b-job-watch.esm.js";
import "./09a1-tool-pages.esm.js";
import "./09a2-drawer.esm.js";
import "./09e2-auto-modal.esm.js";
import "./09f-about.esm.js";
import "./09h1-settings-open.esm.js";
import "./10a-bind-menu.esm.js";

/* 任务、弹窗与全局事件：扫描、选择、任务详情、Esc、复制、模式切换。
 * 从 10b-bind-events.js 按连续区间拆出，保持原有绑定顺序。
 * @export events: jobs=bindJobsEvents
 * @import about: checkUpdateNow
 * @import actions: startJob, syncJobbarSpace
 * @import core: API_BASE, closeNotice, toast
 * @import detail: bindGridSearch
 * @import dom: $, $$
 * @import i18n: tr
 * @import jobs: cancelJob, closeJobDetail, openJobDetail
 * @import main: selectCurrentList

 * @import nav: bindMenuActions
 * @import net: api
 * @import pages.settings: openAutoModal
 * @import settings: openDrawer
 * @import stateApi: restoreMode, saveMode
 * @import tools: closeDrawer, closeToolPage

 * @import ui: hideModal
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 * @import cmd: run
 */

const { tr } = MLD.i18n;import { restoreMode, saveMode } from "./00-state2-schema.esm.js";
import { $, $$, API_BASE, closeNotice, toast } from "./01-core.esm.js";
import { selectCurrentList } from "./04d1-tool-actions.esm.js";
import { bindGridSearch } from "./05a-album-grid.esm.js";
import { startJob, syncJobbarSpace } from "./06a-actions-core.esm.js";
import { hideModal } from "./07-modal.esm.js";
import { closeJobDetail, openJobDetail } from "./08a1-job-modal.esm.js";
import { cancelJob } from "./08b-job-watch.esm.js";
import { closeToolPage } from "./09a1-tool-pages.esm.js";
import { closeDrawer } from "./09a2-drawer.esm.js";
import { checkUpdateNow } from "./09f-about.esm.js";
import { openDrawer } from "./09h1-settings-open.esm.js";
import { bindMenuActions } from "./10a-bind-menu.esm.js";

const S = MLD.state;

function bindJobsEvents() {

  $("#btnScan").addEventListener("click", async () => {
    if (!(S.config.music_dirs || []).length) { toast(tr("请先添加音乐目录"), "err"); return openDrawer(); }
    const full = !!($("#scanFull") && $("#scanFull").checked);
    await startJob(MLD.net.api("/api/scan", { method: "POST", body: JSON.stringify(Object.assign({ bi: S.bi || "std" }, full ? { full: true } : {})) }),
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
  $("#jobClose").addEventListener("click", () => { $("#jobbar").classList.add("hidden"); $("#jobbarSlot").classList.add("hidden"); MLD.actions.MLD.actions.syncJobbarSpace(); });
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
    const text = MLD.core.NOTICE.msg || "";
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

export { bindJobsEvents as jobs };

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.events = MLD.events || {};
Object.assign(MLD.events, { jobs: bindJobsEvents });
