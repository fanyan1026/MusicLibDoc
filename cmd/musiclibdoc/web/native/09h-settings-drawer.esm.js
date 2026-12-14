/* 原生 ES module 构建产物（源：web-src/09h-settings-drawer.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./07-modal.esm.js";
import "./09a2d-services-cookie-check.esm.js";
import "./09d-regions.esm.js";
import "./09g-settings-panels.esm.js";
import "./09g3-settings-dirprobe.esm.js";

/*
 * @export settings: openAuditHistory, setDrawerTab
 * @import core: api, esc, toast
 * @import dom: $, $$
 * @import i18n: tr, trAuditAction
 * @import regions: loadOrgStyle
 * @import services: checkCookies
 * @import settings: loadCacheInfo, loadDirProbe, stopDirProbeTimer
 * @import ui: hideModal, showModal
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr, trAuditAction } = MLD.i18n;import { $, $$, api, esc, toast } from "./01-core.esm.js";
import { hideModal, showModal } from "./07-modal.esm.js";
import { checkCookies } from "./09a2d-services-cookie-check.esm.js";
import { loadCacheInfo } from "./09g-settings-panels.esm.js";
import { loadDirProbe, stopDirProbeTimer } from "./09g3-settings-dirprobe.esm.js";

/* ---------------- 设置 ---------------- */

/* ---------------- 操作记录 ---------------- */

export async function openAuditHistory() {
  try {
    const d = await api("/api/audit?limit=200");
    const items = d.items || [];
    const rows = items.map(it => {
      const status = Number(it.status || 0);
      const code = String(it.action_code || "");
      const cls = status >= 400 ? "bad" : ((code === "config_restore" || code === "config_restore_corrupt") ? "warn" : "");
      return `<tr>
        <td>${esc(it.time || "")}</td>
        <td class="${cls}">${esc(trAuditAction(code, it.action || ""))}</td>
        <td>${esc(it.user || "-")}</td>
        <td>${status ? esc(String(status)) : "-"}</td>
        <td>${esc(it.detail || it.target || "")}</td>
      </tr>`;
    }).join("");
    showModal(tr("操作记录"), tr("最近 200 条写操作与备份回滚"), `
      <div class="hint" style="margin-bottom:12px">${tr("只记录动作、目标、操作者和结果，不保存 Cookie、密码或请求正文。新记录在前。")}</div>
      ${rows ? `<table><thead><tr><th>${tr("时间")}</th><th>${tr("动作")}</th><th>${tr("操作者")}</th><th>${tr("状态")}</th><th>${tr("说明")}</th></tr></thead><tbody>${rows}</tbody></table>` : `<div class="empty">${tr("还没有操作记录。保存设置、扫描、修复、写歌词或还原备份后会出现在这里。")}</div>`}
    `, `<button class="btn small ghost" id="auditModalClose">${tr("关闭")}</button>`);
    const close = $("#auditModalClose");
    if (close) close.addEventListener("click", () => hideModal());
  } catch (e) {
    toast(tr("读取操作记录失败：{error}", { error: e.message }), "err");
  }
}

export function setDrawerTab(name) {
  $$("#drawerTabs .drawer-tab").forEach(b => {
    const on = b.getAttribute("data-dtab") === name;
    b.classList.toggle("active", on);
    b.setAttribute("aria-selected", on ? "true" : "false");
  });
  $$("#drawerPanels .drawer-panel").forEach(p => {
    p.classList.toggle("active", p.getAttribute("data-dpanel") === name);
  });
  // 「最近入库」已经移到左侧「待整理」组，不再是设置页，这里不再按需拉账本。
  const panels = $("#drawerPanels");
  if (panels) panels.scrollTop = 0;
  if (name === "library") {
    loadCacheInfo();
    if (MLD.shared.drawerOpen) loadDirProbe();
    if (typeof MLD.regions?.loadOrgStyle === "function") MLD.regions.loadOrgStyle();
  } else {
    stopDirProbeTimer();
    if (MLD.shared.cacheBusyTimer) { clearTimeout(MLD.shared.cacheBusyTimer); MLD.shared.cacheBusyTimer = null; }
  }
  if (name === "cookie") checkCookies();
}

/* 设置抽屉辅助：操作记录、页签切换与目录候选。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.settings = MLD.settings || {};
Object.assign(MLD.settings, { openAuditHistory, setDrawerTab });
