/* 原生 ES module 构建产物（源：web-src/10b1-events-main.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02a-library-stats.esm.js";
import "./05-album-detail.esm.js";
import "./09a0-tools-categories.esm.js";
import "./09a2-drawer.esm.js";
import "./09a5-tools-table.esm.js";
import "./09b-organize.esm.js";
import "./09e1-settings-save.esm.js";
import "./09h-settings-drawer.esm.js";
import "./09h1-settings-open.esm.js";
import "./10b1a-events-tools.esm.js";

/* 主界面与工具页事件：统计卡、设置入口、抽屉、侧栏、工具页、待整理/地区表。
 * 从 10b-bind-events.js 按连续区间拆出，保持原有绑定顺序。
 * @import cmd: run
 * @export events: main=bindMainEvents
 * @import detail: setMoreTools, setSidebar
 * @import dom: $, $$
 * @import events: bindToolEvents
 * @import i18n: currentLang, setLang
 * @import library: openStatTracks
 * @import organize: previewOrganize
 * @import pages.settings: saveConfig
 * @import settings: openDrawer, setDrawerTab
 * @import tools: bindCatDirRows, catDirSeedRows, closeDrawer
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { currentLang, setLang } = MLD.i18n;import { $, $$ } from "./01-core.esm.js";
import { openStatTracks } from "./02a-library-stats.esm.js";
import { setMoreTools, setSidebar } from "./05-album-detail.esm.js";
import { catDirSeedRows } from "./09a0-tools-categories.esm.js";
import { closeDrawer } from "./09a2-drawer.esm.js";
import { bindCatDirRows } from "./09a5-tools-table.esm.js";
import { previewOrganize } from "./09b-organize.esm.js";
import { setDrawerTab } from "./09h-settings-drawer.esm.js";
import { openDrawer } from "./09h1-settings-open.esm.js";
import { bindToolEvents } from "./10b1a-events-tools.esm.js";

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

export { bindMainEvents as main };

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.events = MLD.events || {};
Object.assign(MLD.events, { main: bindMainEvents });
