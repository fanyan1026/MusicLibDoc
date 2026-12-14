/* 原生 ES module 构建产物（源：web-src/04b2-category-menu.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./04a-selection.esm.js";
import "./04b1-category-counts.esm.js";

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 * @export main: renderMenu
 * @import cmd: run
 * @import core: esc, toast
 * @import dom: $, $$
 * @import i18n: tr
 * @import main: MENU_TABS, categoryCounts, updateSelInfo
 */

const { tr } = MLD.i18n;import { $, $$, esc, toast } from "./01-core.esm.js";
import { updateSelInfo } from "./04a-selection.esm.js";
import { MENU_TABS, categoryCounts } from "./04b1-category-counts.esm.js";

const S = MLD.state;

/* 类目菜单与类目点击：切换全库/范围、专辑/曲目两种口径。
   类目计数与类目表在 04b1 里，加载早于本段。 */
export function renderMenu() {
  // 目录模式是独立模式：顶部不显示专辑类目 chips（那些会切到专辑模式），
  // 只留目录专属动作栏，避免两个模式的入口混在一起。
  if (S.sideTab === "dir") {
    $("#filterChips").innerHTML = `<div class="menu-row"><span class="menu-empty">${tr("目录模式 · 从左侧选文件夹，可整夹修改标签")}</span></div>`;
    MLD.cmd.run("main.renderToolActions");
    updateSelInfo();
    return;
  }
  // 第一行永远是全库口径的八个主类目；只有选中艺术家时，第二行才出现「范围 · 艺术家」。
  const counts = categoryCounts("");
  // 范围行只在“真的处于某个歌手范围”时出现；点顶部八类目回全库后不再残留，
  // 避免和左侧树、顶部计数同时显示同一个范围。
  const scopeArtist = S.artistFilter
    ? (S.lib.artists || []).find(a => a.id === S.artistFilter)
    : null;
  const scopeCounts = scopeArtist ? categoryCounts(scopeArtist.id) : null;
  const cur = S.view === "detail" ? "all" : S.filter;
  const tabHtml = ([k, label]) => {
    const albumTab = k === "all" || k === "none" || k === "review" || k === "matched";
    const active = !S.artistFilter && cur === k;
    return `<button class="menu-tab ${active ? "active" : ""}" data-filter="${k}">${esc(label)}<span class="tab-n">${counts[k] || 0} ${albumTab ? tr("张") : tr("首")}</span></button>`;
  };
  const scopeTab = scopeArtist ? `<button class="menu-tab scope-tab ${S.artistFilter ? "active" : ""}" data-filter="scope" title="${tr("只统计 {name} 的专辑与曲目；点上面一行可回到全库", { name: esc(scopeArtist.name) })}">${tr("范围 · {name}", { name: esc(scopeArtist.name) })}<span class="tab-n">${tr("{n} 张", { n: scopeCounts.all })}</span></button>` : "";
  // 「最近入库」不是专辑口径，是自动入库的待确认队列；放在主类目行末尾当入口，
  // 点进去是左侧列表 + 右侧内容的独立工作台。
  // 「最近入库」不是专辑口径，不挤进这一排类目；它的入口在左侧「乐库」组、
  // 「目录」旁边，点进去是左侧列表 + 右侧内容的工作台。
  $("#filterChips").innerHTML = `<div class="menu-row">${MENU_TABS.map(tabHtml).join("")}</div>${scopeTab ? `<div class="menu-row scope-row">${scopeTab}</div>` : ""}`;
  const intakeN = $("#sideIntakeN");
  if (intakeN) intakeN.textContent = tr("{n} 首", { n: S.intakeCount || 0 });
  $$("#filterChips .menu-tab[data-filter]").forEach(b => b.addEventListener("click", () => {
    const k = b.getAttribute("data-filter");
    S.search = "";
    const gs = $("#gridSearch");
    if (gs) gs.value = "";
    S.currentAlbum = null;
    if (k === "scope") {
      // 切回范围行：沿用最近一次选中的艺术家，不再从全库重新挑。
      S.artistFilter = S.lastScopeArtist;
      S.selAlbums.clear();
      S.selTracks.clear();
      S.filter = "all";
      S.view = "albums";
      S.statKind = null;
      S.gridPage = 1;
      MLD.cmd.run("tree.renderTree");
      try {
        MLD.cmd.run("main.render");
        window.scrollTo({ top: 0, behavior: "smooth" });
      } catch (e) {
        toast(tr("列表加载失败：{error}", { error: e.message }), "err");
      }
      return;
    }
    // 点第一行任意类目 = 回到全库口径，范围行隐藏；要再进范围，点左侧树。
    S.artistFilter = "";
    const albumTab = k === "all" || k === "none" || k === "review" || k === "matched";
    if (albumTab) {
      if (S.filter !== k) S.selAlbums.clear();
      S.selTracks.clear();
      S.view = "albums";
      S.statKind = null;
      S.filter = k;
      S.gridPage = 1;
    } else {
      if (S.statKind !== k) S.selTracks.clear();
      S.statKind = k;
      S.view = "tracks";
      S.filter = k;
      S.statPage = 1;
    }
    MLD.cmd.run("tree.renderTree");
    try {
      MLD.cmd.run("main.render");
      window.scrollTo({ top: 0, behavior: "smooth" });
    } catch (e) {
      toast(tr("列表加载失败：{error}", { error: e.message }), "err");
    }
  }));
  MLD.cmd.run("main.renderToolActions");
  const activeTab = $("#filterChips .menu-tab.active");
  if (activeTab) activeTab.scrollIntoView({ block: "nearest", inline: "nearest" });
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { renderMenu });
