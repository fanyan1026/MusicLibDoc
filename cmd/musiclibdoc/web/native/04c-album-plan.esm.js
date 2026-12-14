/* 原生 ES module 构建产物（源：web-src/04c-album-plan.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./04c-album-actions.esm.js";
import "./06b-download-fix.esm.js";
import "./06b2-download-fix-actions.esm.js";
import "./06c-actions-album.esm.js";
import "./07-modal.esm.js";

/* 专辑卡片按钮与「逐张处理」计划弹窗：只负责按钮文案与弹窗渲染，状态口径统一取
 * albumUiState（04c 定义）。
 * @export main: albumCardActions, openAlbumPlan
 * @import actions: albumById, albumIsMatched, autoMatchAlbum, fixAlbum, previewAlbumDownload, verifyContent

 * @import core: esc, toast
 * @import dom: $$
 * @import i18n: tr
 * @import main: albumUiState
 * @import ui: hideModal, showModal
 * @import cmd: on, run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $$, esc, toast } from "./01-core.esm.js";
import { albumUiState } from "./04c-album-actions.esm.js";
import { albumById, albumIsMatched, autoMatchAlbum, previewAlbumDownload } from "./06b-download-fix.esm.js";
import { fixAlbum } from "./06b2-download-fix-actions.esm.js";
import { verifyContent } from "./06c-actions-album.esm.js";
import { hideModal, showModal } from "./07-modal.esm.js";

export function albumCardActions(al) {
  const view = `<button data-act="view" data-album="${al.id}" title="${tr("打开专辑详情")}">${tr("查看专辑")}</button>`;
  if (!albumIsMatched(al)) {
    return view
      + `<button data-act="match" data-album="${al.id}" class="primary" title="${tr("只建立平台专辑映射，不下载歌词")}">${tr("匹配专辑")}</button>`
      + `<button data-act="dl" data-album="${al.id}" title="${tr("先选平台专辑（元数据），再进入歌词预览；确认后才写盘")}">${tr("下载歌词")}</button>`
      + `<button data-act="tag" data-album="${al.id}" title="${tr("写专辑/演唱者标签并嵌入封面；不改歌词")}">${tr("刮削标签")}</button>`;
  }
  return view
    + `<button data-act="dl" data-album="${al.id}" class="primary" title="${tr("按整张专辑生成补缺与差异预览，确认后才写盘")}">${tr("下载歌词")}</button>`
    + `<button data-act="verify" data-album="${al.id}" title="${tr("只读核对，不改歌词")}">${tr("核对")}</button>`
    + `<button data-act="tag" data-album="${al.id}" title="${tr("写专辑/演唱者标签并嵌入封面；不改歌词")}">${tr("刮削标签")}</button>`;
}

/* 多张专辑不复制详情页那排按钮：只生成一张逐张处理的计划 */
export function openAlbumPlan(ids, overwrite, mode) {
  const wantDownload = mode === "download";
  const list = ids.map(id => albumById(id)).filter(Boolean);
  if (!list.length) return toast(tr("先勾选专辑"), "err");
  if (list.length === 1) {
    const al = list[0];
    if (!albumIsMatched(al)) {
      // 从「下载歌词」进来：先选平台专辑（元数据），选完直接进歌词预览。
      // 从「整理所选」进来：只匹配，不下载。
      return MLD.cmd.run("actions.openVersions", al.id, wantDownload ? {} : { matchOnly: true });
    }
    return previewAlbumDownload(al.id, { forceAll: !!overwrite });
  }
  const rows = list.map(al => {
    const ui = albumUiState(al);
    let act = "verify", label = tr("核对歌词"), hint = tr("歌词完整，只读核对");
    if (!ui.matched) {
      act = wantDownload ? "download" : "match";
      label = wantDownload ? tr("下载歌词") : tr("匹配这张");
      hint = wantDownload ? tr("先选平台专辑（元数据），再进入歌词预览") : tr("只建立平台身份");
    } else if (ui.missing) {
      act = "preview"; label = wantDownload ? tr("下载歌词") : tr("预览补缺 {n} 首", { n: ui.missing }); hint = tr("缺 {n} 首", { n: ui.missing });
    } else if (ui.fixable > 0 || (ui.fixable < 0 && ui.issues > 0)) {
      act = wantDownload ? "preview" : "fix";
      label = wantDownload ? tr("下载歌词") : (ui.fixable > 0 ? tr("修复 {n} 首", { n: ui.fixable }) : tr("本地问题 {n} 处", { n: ui.issues }));
      hint = tr("{n} 处本地问题", { n: ui.issues });
    } else if (ui.diff) {
      act = "preview"; label = wantDownload ? tr("下载歌词") : tr("预览对比"); hint = tr("平台曲目数与本地不同");
    } else if (wantDownload) {
      act = "preview"; label = tr("下载歌词"); hint = tr("按整张专辑预览，已有且差异不大的歌词保留");
    }
    return `<div class="job-row" style="align-items:flex-start;gap:12px">
      <div style="flex:1;min-width:0">
        <div class="jr-title" style="white-space:normal;font-weight:600">${esc(al.name || al.dir_name || tr("未命名专辑"))}</div>
        <div class="jr-stage" style="white-space:normal;color:var(--muted)">${esc(al.artist || "")} · ${tr("{n} 首", { n: ui.tracks })} · ${esc(hint)}</div>
      </div>
      <button class="btn small ghost" data-plan-act="${act}" data-plan-id="${al.id}">${label}</button>
    </div>`;
  }).join("");
  showModal(wantDownload ? tr("下载所选专辑歌词") : (overwrite ? tr("重新整理所选专辑") : tr("整理所选专辑")),
    wantDownload ? tr("逐张进入歌词预览；未匹配先选平台专辑，确认后才写盘") : tr("先看计划，再逐张处理；这里不会一次写盘"), `
    <div class="hint" style="margin-bottom:10px">${tr("共 {n} 张。点每张专辑的按钮进入对应的预览或修复；写盘仍然要再确认。", { n: list.length })}</div>
    <div class="job-list" style="max-height:52vh;display:flex">${rows}</div>`);
  $$("#modalBody [data-plan-act]").forEach(b => b.addEventListener("click", () => {
    const id = b.getAttribute("data-plan-id");
    const act = b.getAttribute("data-plan-act");
    hideModal();
    if (act === "download") {
      const al = albumById(id);
      if (al && !albumIsMatched(al)) MLD.cmd.run("actions.openVersions", id, {});
      else previewAlbumDownload(id, { forceAll: !!overwrite });
    }
    else if (act === "match") autoMatchAlbum(albumById(id));
    else if (act === "fix") fixAlbum(albumById(id));
    else if (act === "verify") verifyContent([id]);
    else previewAlbumDownload(id, { forceAll: !!overwrite });
  }));
}

/* 专辑卡片动作与多选计划弹窗（视图层）。 */

MLD.cmd.on("main.openAlbumPlan", openAlbumPlan);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { albumCardActions, openAlbumPlan });
