/* 主界面与工具页事件：统计卡、设置入口、抽屉、侧栏、工具页、待整理/地区表。
 * 从 10b-bind-events.js 按连续区间拆出，保持原有绑定顺序。 */
(function (MLD) {
const S = MLD.state;
const { $$, $ } = MLD.dom;
const { currentLang, setLang } = MLD.i18n;

function bindMainEvents() {

  $("#stats").addEventListener("click", e => {
    const stat = e.target.closest("[data-stat]");
    if (stat) MLD.library.openStatTracks(stat.getAttribute("data-stat"));
  });
  $("#btnSettings").addEventListener("click", () => MLD.settings.openDrawer("library"));
  const themeBtn = $("#btnTheme");
  if (themeBtn) themeBtn.addEventListener("click", () => MLD.settings.openDrawer("appearance"));
  const langSel = $("#cfgLang");
  if (langSel) {
    langSel.value = currentLang();
    langSel.addEventListener("change", () => {
      setLang(langSel.value);
      location.reload();
    });
  }
  const sb = $("#btnSidebar");
  if (sb) sb.addEventListener("click", () => MLD.detail.setSidebar(!document.body.classList.contains("side-open")));
  const sbc = $("#btnSidebarClose");
  if (sbc) sbc.addEventListener("click", () => MLD.detail.setSidebar(false));
  const mt = $("#btnMoreTools");
  if (mt) mt.addEventListener("click", () => MLD.detail.setMoreTools(!$("#menuSettings").classList.contains("more-open")));
  $("#drawerClose").addEventListener("click", MLD.tools.closeDrawer);
  const drawerTabs = $("#drawerTabs");
  if (drawerTabs) drawerTabs.addEventListener("click", e => {
    const b = e.target.closest("[data-dtab]");
    if (!b) return;
    MLD.settings.setDrawerTab(b.getAttribute("data-dtab"));
  });
  $("#cfgSave").addEventListener("click", MLD.pages.settings.saveConfig);
  const btnOrgPreview = $("#btnOrgPreview");
  if (btnOrgPreview) btnOrgPreview.addEventListener("click", MLD.organize.previewOrganize);
  // 两个开关勾掉时灰掉它管着的输入框：免得用户改了规则/映射，却发现没生效。
  const regionOn = $("#cfgOrgRegionOn");
  if (regionOn) regionOn.addEventListener("change", () => {
    $$("#cfgOrgCategories, #cfgOrgRegionDefault").forEach(el => { el.disabled = !regionOn.checked; });
    $$("#orgCatDirRows input").forEach(el => { el.disabled = !regionOn.checked; });
  });
  // 地区类别表：行内编辑与「新增类别」。
  MLD.tools.bindCatDirRows();
  const btnCatDirAdd = $("#btnCatDirAdd");
  if (btnCatDirAdd) btnCatDirAdd.addEventListener("click", () => {
    if (!MLD.shared.catDirRows.length) MLD.shared.catDirRows = MLD.tools.catDirSeedRows();
    // 末尾已经是一行空的，就别再叠一行空的：否则满屏「新类别」看不出真假。
    const lastRow = MLD.shared.catDirRows[MLD.shared.catDirRows.length - 1];
    const blank = lastRow && !String(lastRow.cat || "").trim()
      && !String(lastRow.dir || "").trim() && !String(lastRow.codes || "").trim();
    if (!blank) {
      MLD.shared.catDirRows.push({ cat: "", dir: "", codes: "" });
      MLD.tools.renderCatDirRows();
    }
    const last = $$("#orgCatDirRows [data-k=cat]").pop();
    if (last) { last.focus(); last.scrollIntoView({ block: "nearest" }); }
  });
  const splitOn = $("#cfgOrgSplitOn");
  if (splitOn) splitOn.addEventListener("change", () => {
    $$("#cfgOrgSplitMode, #cfgOrgSplitMale, #cfgOrgSplitFemale, #cfgOrgSplitGroup")
      .forEach(el => { el.disabled = !splitOn.checked; });
  });

  const btnCueScan = $("#btnCueScan");
  if (btnCueScan) btnCueScan.addEventListener("click", MLD.services.scanCue);
  const cueBody = $("#cueBody");
  if (cueBody) {
    cueBody.addEventListener("click", (ev) => {
      const tagBtn = ev.target.closest("[data-cuetag]");
      if (tagBtn) { MLD.services.tagCue(tagBtn); return; }
      const btn = ev.target.closest("[data-cuesplit]");
      if (btn) MLD.services.splitCue(btn);
    });
  }
  const btnOrgRun = $("#btnOrgRun");
  if (btnOrgRun) btnOrgRun.addEventListener("click", MLD.organize.runOrganize);
  const selOrgStyle = $("#cfgOrgStyle");
  if (selOrgStyle) selOrgStyle.addEventListener("change", MLD.regions.applyOrgPreset);
  const btnOrgDetect = $("#btnOrgDetect");
  if (btnOrgDetect) btnOrgDetect.addEventListener("click", MLD.regions.detectOrgStyle);
  const btnRegionCheck = $("#btnRegionCheck");
  if (btnRegionCheck) btnRegionCheck.addEventListener("click", MLD.regions.runRegionCheck);
  // 左侧「待整理」下的两个页面：和歌手/专辑、目录一样是四个互斥的 tab。
  // 工具页入口：待整理 / CUE 分割 / 最近入库，和歌手-专辑、目录互斥。
  $$(".side-tab[data-tool]").forEach(b => b.addEventListener("click", () => {
    const name = b.getAttribute("data-tool");
    if (S.toolPage === name) return;
    MLD.tools.openToolPage(name);
  }));
  // 工具页左侧的文件夹分组：只过滤右侧列表，不重新请求。
  const toolTree = $("#toolTree");
  if (toolTree) {
    toolTree.addEventListener("click", (ev) => {
      const row = ev.target.closest("[data-intake-id]");
      if (row) {
        S.intakeSel = row.getAttribute("data-intake-id");
        MLD.intake.renderIntakeList();
        MLD.intake.renderIntakeDetail();
        return;
      }
      const b = ev.target.closest("[data-folder]");
      if (!b) return;
      MLD.tools.setToolFolder(S.toolPage, b.getAttribute("data-folder") || "");
      MLD.tools.renderToolFolders();
      if (S.toolPage === "organize" && S.orgPreviewData) MLD.organize.renderOrganizePreview(S.orgPreviewData);
      if (S.toolPage === "cue" && S.cueData) MLD.services.renderCueList(S.cueData);
    });
  }
  const intakeScopeTabs = $("#intakeScopeTabs");
  if (intakeScopeTabs) {
    intakeScopeTabs.addEventListener("click", (ev) => {
      const btn = ev.target.closest("[data-intake-scope]");
      if (btn) MLD.intake.setIntakeScope(btn.getAttribute("data-intake-scope"));
    });
  }
  const btnIntakeReload = $("#btnIntakeReload");
  if (btnIntakeReload) btnIntakeReload.addEventListener("click", () => MLD.intake.loadIntakeQueue());
  // 整理参数统一放回设置里：工作台的「整理设置」只是打开设置抽屉的快捷入口。
  const btnToolCfg = $("#btnToolCfg");
  if (btnToolCfg) btnToolCfg.addEventListener("click", () => MLD.settings.openDrawer("library"));
  // 地区缓存列表里的「忘记」：删掉一条，下次识别会重新查。
  const orgRegionBody = $("#orgRegionBody");
  if (orgRegionBody) {
    orgRegionBody.addEventListener("click", (ev) => {
      const btn = ev.target.closest("[data-regionforget]");
      if (btn) {
        MLD.regions.forgetRegion(btn.getAttribute("data-regionforget"));
        return;
      }
      // 「归类」：把同行输入框里的类别固定给这位艺人。
      const setBtn = ev.target.closest("[data-regionset]");
      if (setBtn) {
        const key = setBtn.getAttribute("data-regionset");
        const inp = ev.target.closest("td").querySelector("[data-regioncat]");
        MLD.regions.setRegionCategory(key, inp ? inp.value : "");
      }
    });
  }

}

  MLD.events = MLD.events || {};
  MLD.events.main = bindMainEvents;
})(window.MLD = window.MLD || {});
