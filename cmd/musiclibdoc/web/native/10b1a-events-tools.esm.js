/* 原生 ES module 构建产物（源：web-src/10b1a-events-tools.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./09a1-tool-pages.esm.js";
import "./09a1a-tool-init.esm.js";
import "./09a4-cue.esm.js";
import "./09a4a-cue-actions.esm.js";
import "./09b1-organize-run.esm.js";
import "./09c1-intake-render.esm.js";
import "./09c2-intake-actions.esm.js";
import "./09d-regions.esm.js";
import "./09d1-regions-view.esm.js";
import "./09h1-settings-open.esm.js";

/* 工具页与待整理/地区表事件：CUE 分割、整理参数、工具页 tab、文件夹分组、
 * 最近入库的分页与选中、地区表的「忘记 / 归类」。
 * 从 10b1 按连续区间拆出，绑定顺序与拆分前一致。
 * @export events: bindToolEvents
 * @import dom: $, $$
 * @import cmd: run
 * @import intake: renderIntakeList, setIntakeScope
 * @import organize: runOrganize
 * @import regions: applyOrgPreset, detectOrgStyle, forgetRegion, runRegionCheck, setRegionCategory
 * @import services: scanCue, splitCue, tagCue
 * @import settings: openDrawer
 * @import tools: openToolPage, renderToolFolders, setToolFolder
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

import { $, $$ } from "./01-core.esm.js";
import { openToolPage } from "./09a1-tool-pages.esm.js";
import { renderToolFolders, setToolFolder } from "./09a1a-tool-init.esm.js";
import { scanCue } from "./09a4-cue.esm.js";
import { splitCue, tagCue } from "./09a4a-cue-actions.esm.js";
import { runOrganize } from "./09b1-organize-run.esm.js";
import { renderIntakeList } from "./09c1-intake-render.esm.js";
import { setIntakeScope } from "./09c2-intake-actions.esm.js";
import { applyOrgPreset, detectOrgStyle } from "./09d-regions.esm.js";
import { forgetRegion, runRegionCheck, setRegionCategory } from "./09d1-regions-view.esm.js";
import { openDrawer } from "./09h1-settings-open.esm.js";

const S = MLD.state;

export function bindToolEvents() {
  const btnCueScan = $("#btnCueScan");
  if (btnCueScan) btnCueScan.addEventListener("click", scanCue);
  const cueBody = $("#cueBody");
  if (cueBody) {
    cueBody.addEventListener("click", (ev) => {
      const tagBtn = ev.target.closest("[data-cuetag]");
      if (tagBtn) { tagCue(tagBtn); return; }
      const btn = ev.target.closest("[data-cuesplit]");
      if (btn) splitCue(btn);
    });
  }
  const btnOrgRun = $("#btnOrgRun");
  if (btnOrgRun) btnOrgRun.addEventListener("click", runOrganize);
  const selOrgStyle = $("#cfgOrgStyle");
  if (selOrgStyle) selOrgStyle.addEventListener("change", applyOrgPreset);
  const btnOrgDetect = $("#btnOrgDetect");
  if (btnOrgDetect) btnOrgDetect.addEventListener("click", detectOrgStyle);
  const btnRegionCheck = $("#btnRegionCheck");
  if (btnRegionCheck) btnRegionCheck.addEventListener("click", runRegionCheck);
  // 左侧「待整理」下的两个页面：和歌手/专辑、目录一样是四个互斥的 tab。
  // 工具页入口：待整理 / CUE 分割 / 最近入库，和歌手-专辑、目录互斥。
  $$(".side-tab[data-tool]").forEach(b => b.addEventListener("click", () => {
    const name = b.getAttribute("data-tool");
    if (S.toolPage === name) return;
    openToolPage(name);
  }));
  // 工具页左侧的文件夹分组：只过滤右侧列表，不重新请求。
  const toolTree = $("#toolTree");
  if (toolTree) {
    toolTree.addEventListener("click", (ev) => {
      const row = ev.target.closest("[data-intake-id]");
      if (row) {
        S.intakeSel = row.getAttribute("data-intake-id");
        renderIntakeList();
        MLD.cmd.run("intake.renderIntakeDetail");
        return;
      }
      const b = ev.target.closest("[data-folder]");
      if (!b) return;
      setToolFolder(S.toolPage, b.getAttribute("data-folder") || "");
      renderToolFolders();
      if (S.toolPage === "organize" && S.orgPreviewData) MLD.cmd.run("organize.renderOrganizePreview", S.orgPreviewData);
      if (S.toolPage === "cue" && S.cueData) MLD.cmd.run("services.renderCueList", S.cueData);
    });
  }
  const intakeScopeTabs = $("#intakeScopeTabs");
  if (intakeScopeTabs) {
    intakeScopeTabs.addEventListener("click", (ev) => {
      const btn = ev.target.closest("[data-intake-scope]");
      if (btn) setIntakeScope(btn.getAttribute("data-intake-scope"));
    });
  }
  const btnIntakeReload = $("#btnIntakeReload");
  if (btnIntakeReload) btnIntakeReload.addEventListener("click", () => MLD.cmd.run("intake.loadQueue"));
  // 整理参数统一放回设置里：工作台的「整理设置」只是打开设置抽屉的快捷入口。
  const btnToolCfg = $("#btnToolCfg");
  if (btnToolCfg) btnToolCfg.addEventListener("click", () => openDrawer("library"));
  // 地区缓存列表里的「忘记」：删掉一条，下次识别会重新查。
  const orgRegionBody = $("#orgRegionBody");
  if (orgRegionBody) {
    orgRegionBody.addEventListener("click", (ev) => {
      const btn = ev.target.closest("[data-regionforget]");
      if (btn) {
        forgetRegion(btn.getAttribute("data-regionforget"));
        return;
      }
      // 「归类」：把同行输入框里的类别固定给这位艺人。
      const setBtn = ev.target.closest("[data-regionset]");
      if (setBtn) {
        const key = setBtn.getAttribute("data-regionset");
        const inp = ev.target.closest("td").querySelector("[data-regioncat]");
        setRegionCategory(key, inp ? inp.value : "");
      }
    });
  }
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.events = MLD.events || {};
Object.assign(MLD.events, { bindToolEvents });
