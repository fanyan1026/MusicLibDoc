/* 原生 ES module 构建产物（源：web-src/05-album-detail.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02-library.esm.js";
import "./04a-selection.esm.js";
import "./04b2-category-menu.esm.js";
import "./04d2-album-badges.esm.js";
import "./05a-album-grid.esm.js";
import "./05a0-album-actions.esm.js";
import "./05a1-album-pager.esm.js";
import "./05b-track-card.esm.js";
import "./07-modal.esm.js";

/*
 * @export detail: isNarrow, openAlbum, renderDetail, setMoreTools, setSidebar
 * @export ui: confirmDo
 * @import core: esc, mediaUrl
 * @import detail: albumDetailPlan, albumTrackCardHtml, handleDetailAction, renderGrid, setPager
 * @import dom: $, $$
 * @import i18n: tr
 * @import library: ensureAlbumTracks
 * @import main: albumStateTags, renderMenu, updateSelInfo
 * @import ui: hideModal, showModal
 * @import cmd: on
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $, $$, esc, mediaUrl } from "./01-core.esm.js";
import { ensureAlbumTracks } from "./02-library.esm.js";
import { updateSelInfo } from "./04a-selection.esm.js";
import { renderMenu } from "./04b2-category-menu.esm.js";
import { albumStateTags } from "./04d2-album-badges.esm.js";
import { renderGrid } from "./05a-album-grid.esm.js";
import { albumDetailPlan, handleDetailAction } from "./05a0-album-actions.esm.js";
import { setPager } from "./05a1-album-pager.esm.js";
import { albumTrackCardHtml } from "./05b-track-card.esm.js";
import { hideModal, showModal } from "./07-modal.esm.js";

const S = MLD.state;

/* ---------------- 手机端布局开关 ---------------- */
export function isNarrow() {
  try { return window.matchMedia("(max-width: 720px)").matches; } catch (e) { return false; }
}
export function setSidebar(open) {
  document.body.classList.toggle("side-open", !!open);
  const b = $("#btnSidebar");
  if (b) b.setAttribute("aria-expanded", open ? "true" : "false");
}
export function setMoreTools(open) {
  const box = $("#menuSettings");
  if (!box) return;
  box.classList.toggle("more-open", open);
  const b = $("#btnMoreTools");
  if (b) b.setAttribute("aria-expanded", open ? "true" : "false");
  if (b) b.textContent = open ? tr("收起设置") : tr("更多设置");
}

export async function openAlbum(id) {
  S.currentAlbum = id;
  S.view = "detail";
  S.filter = "all";
  S.statKind = null;
  if (isNarrow()) setSidebar(false);
  renderMenu();
  // 曲目明细不在首屏下发：先画专辑头，补拉曲目后再画曲目列表。
  S.detailLoading = true;
  renderDetail();
  await ensureAlbumTracks(id);
  // 补拉期间用户可能已切回网格或打开了另一张专辑：此时不能再画这张旧视图，
  // 也不能把新专辑的 detailLoading 提前清掉。
  if (S.view !== "detail" || S.currentAlbum !== id) return;
  S.detailLoading = false;
  renderDetail();
}

/* 详情页渲染：头信息、整张动作按钮、曲目列表与按钮绑定。
   动作计划与分派在 05a0 里，加载晚于本段，统一走 MLD.detail 运行时取。 */
export function renderDetail() {
  setPager("");
  const al = (S.lib.albums || []).find(a => a.id === S.currentAlbum);
  if (!al) { S.view = "albums"; return renderGrid(); }
  $("#mainView").innerHTML = `
    <div class="detail-head">
      ${al.cover ? `<img src="${mediaUrl(al.cover)}" onerror="this.style.display='none'">` : ""}
      <div>
        <h2>${esc(al.name)} ${albumStateTags(al)}</h2>
        <p>${esc(al.artist)} · ${tr("{n} 首", { n: al.stats.tracks })}${(al.discs || 0) > 1 ? tr(" · {n} 碟（已合并不拆分）", { n: al.discs }) : ""} · ${tr("{n} 首缺歌词 · {issues} 处问题", { n: al.stats.missing, issues: al.stats.issues })}</p>
        ${(al.songs_total || 0) > 0 && al.stats.tracks > al.songs_total ? `<p style="font-size:12px;color:var(--amber);margin:2px 0 0">${tr("提醒：本地 {local} 首，平台专辑 {platform} 首；多出的 {extra} 首没有平台槽位，不会按歌名换源。", { local: al.stats.tracks, platform: al.songs_total, extra: al.stats.tracks - al.songs_total })}</p>` : ""}
        ${al.name_source ? `<p class="muted" style="font-size:12px">${tr("专辑名来源：{source}", { source: esc(al.name_source) })}${al.platform_id ? " · id " + esc(al.platform_id) : ""}${al.year ? " · " + al.year : ""}${al.dir_name && al.dir_name !== al.name ? tr("｜文件夹名：{name}", { name: esc(al.dir_name) }) : ""}</p>` : ""}
        <p class="muted" style="font-size:12px">${esc(al.dir || al.path || "")}</p>
      </div>
      <div class="spacer"></div>
      <div class="detail-actions-wrap">
        <button class="btn small ghost" data-act="back">${tr("← 返回专辑")}</button>
        ${(() => {
          const plan = albumDetailPlan(al);
          const all = [plan.primary, plan.secondary, ...plan.more].filter(Boolean);
          return `<div class="row-actions">${all.map((x, i) =>
            `<button class="btn small ${i === 0 ? "primary" : "ghost"}" data-act="${x.act}"${x.disabled ? " disabled" : ""}${x.title ? ` title="${esc(x.title)}"` : ""}>${x.label}</button>`).join("")}</div>`;
        })()}
      </div>
    </div>
    <div class="stat-list album-track-list">
      ${S.detailLoading ? `<div class="empty">${tr("正在读取曲目…")}</div>` : (al.tracks || []).map(t => albumTrackCardHtml(t, al)).join("")}
    </div>`;
  $$("#mainView [data-act]").forEach(b => b.addEventListener("click", () => {
    handleDetailAction(al, b.getAttribute("data-act"), b);
  }));
  $$("#mainView [data-tk]").forEach(box => box.addEventListener("change", () => {
    const tid = box.getAttribute("data-tk");
    if (box.checked) S.selTracks.add(tid); else S.selTracks.delete(tid);
    updateSelInfo();
  }));
}

/* ---------------- 动作 ---------------- */
export function confirmDo(title, bodyHtml, okText, onOk) {
  // 统一确认框：只能点「关闭」或点确认按钮关掉（1.8.31 起遮罩点击一律不关）
  showModal(title, "", `
    <div class="hint" style="font-size:14px;line-height:1.8">${bodyHtml}</div>
    <div class="cand-foot" style="margin-top:14px">
      <button class="btn small ghost" data-cfm="no">${tr("取消")}</button>
      <button class="btn small primary" data-cfm="yes">${esc(okText || tr("确定"))}</button>
    </div>`);
  $$("#modalBody [data-cfm]").forEach(b => b.addEventListener("click", () => {
    const yes = b.getAttribute("data-cfm") === "yes";
    hideModal();
    if (yes) onOk();
  }));
}

/* 专辑详情页、手机端布局与确认框。 */

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("detail.openAlbum", openAlbum);

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("detail.renderDetail", renderDetail);

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("ui.confirmDo", confirmDo);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.detail = MLD.detail || {};
MLD.ui = MLD.ui || {};
Object.assign(MLD.detail, { isNarrow, openAlbum, renderDetail, setMoreTools, setSidebar });
Object.assign(MLD.ui, { confirmDo });
