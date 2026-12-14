/* 原生 ES module 构建产物（源：web-src/10b2-events-settings.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./09a2-services.esm.js";
import "./09a2b-cookie-rows.esm.js";
import "./09a2c-services-cookie.esm.js";
import "./09a2d-services-cookie-check.esm.js";
import "./09a3-services-net.esm.js";
import "./09b0-organize-ops.esm.js";
import "./09b3-organize-tags.esm.js";
import "./09b3a-org-tag-single.esm.js";
import "./09g1-settings-autoscrape.esm.js";
import "./09g2-settings-notify.esm.js";
import "./09g3-settings-dirprobe.esm.js";
import "./09g4-settings-cache-clear.esm.js";
import "./09h-settings-drawer.esm.js";

/* 整理预览、设置与服务事件：标签编辑器、探测、Cookie、通知、密码、缓存、别名。
 * 从 10b-bind-events.js 按连续区间拆出，保持原有绑定顺序。
 * @export events: settings=bindSettingsEvents
 * @import core: api, API_BASE, toast
 * @import dom: $
 * @import i18n: tr

 * @import organize: openOrgAlbumTagEditor, openOrgTagEditor, organizeAlbum, organizeOne
 * @import services: clearCookie, cookieRows, ensureCookieRows, invalidateCookieState, loadSourceHealth, lookupArtistAliases, runNetprobe, scheduleCookieCheck
 * @import settings: clearCoverCache, clearPlayCache, openAuditHistory, refreshDirProbe, testNotifyChannel, triggerAutoScrape

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 * @import cmd: run
 */

const { tr } = MLD.i18n;import { $, api, API_BASE, toast } from "./01-core.esm.js";
import { loadSourceHealth } from "./09a2-services.esm.js";
import { clearCookie } from "./09a2c-services-cookie.esm.js";
import { invalidateCookieState, scheduleCookieCheck } from "./09a2d-services-cookie-check.esm.js";
import { cookieRows, ensureCookieRows } from "./09a2b-cookie-rows.esm.js";
import { lookupArtistAliases, runNetprobe } from "./09a3-services-net.esm.js";
import { organizeAlbum, organizeOne } from "./09b0-organize-ops.esm.js";
import { openOrgAlbumTagEditor } from "./09b3-organize-tags.esm.js";
import { openOrgTagEditor } from "./09b3a-org-tag-single.esm.js";
import { triggerAutoScrape } from "./09g1-settings-autoscrape.esm.js";
import { testNotifyChannel } from "./09g2-settings-notify.esm.js";
import { refreshDirProbe } from "./09g3-settings-dirprobe.esm.js";
import { clearCoverCache, clearPlayCache } from "./09g4-settings-cache-clear.esm.js";
import { openAuditHistory } from "./09h-settings-drawer.esm.js";

function bindSettingsEvents() {

  // 预览表格代理：[data-orgsrc] 按钮 = 手动入库单条
  const orgPreviewBody = $("#orgPreviewBody");
  if (orgPreviewBody) {
    orgPreviewBody.addEventListener("click", (ev) => {
      const tagBtn = ev.target.closest("[data-orgtag]");
      if (tagBtn) {
        openOrgTagEditor(tagBtn.getAttribute("data-orgtag"));
        return;
      }
      const albumTagBtn = ev.target.closest("[data-orgalbumtag]");
      if (albumTagBtn) {
        openOrgAlbumTagEditor(albumTagBtn.getAttribute("data-orgalbumtag"), albumTagBtn.getAttribute("data-orgalbumtaglabel") || "");
        return;
      }
      const albumBtn = ev.target.closest("[data-orgalbum]");
      if (albumBtn) {
        organizeAlbum(albumBtn.getAttribute("data-orgalbum"), albumBtn.getAttribute("data-orgalbumname") || "", albumBtn);
        return;
      }
      const btn = ev.target.closest("[data-orgsrc]");
      if (!btn) return;
      const row = btn.closest("tr");
      const input = row ? row.querySelector(".org-dst") : null;
      const dst = input ? input.value.trim() : "";
      const res = row ? row.querySelector(".org-res") : null;
      if (!dst) {
        if (res) { res.style.color = "#c0392b"; res.textContent = tr("目标路径不能为空"); }
        return;
      }
      const overwrite = btn.getAttribute("data-orgov") === "1";
      if (overwrite && !window.confirm(tr("库里已有同名文件，入库会把它替换掉（旧文件删除，不能恢复）。确定覆盖？"))) return;
      organizeOne(btn.getAttribute("data-orgsrc"), dst, overwrite, row);
    });
  }
  const btnAuditOpen = $("#btnAuditOpen");
  if (btnAuditOpen) btnAuditOpen.addEventListener("click", openAuditHistory);
  const btnAutoRun = $("#btnAutoRun");
  if (btnAutoRun) btnAutoRun.addEventListener("click", triggerAutoScrape);
  const btnNotifyTestEmail = $("#btnNotifyTestEmail");
  if (btnNotifyTestEmail) btnNotifyTestEmail.addEventListener("click", () => testNotifyChannel("email"));
  const btnNotifyTestWecom = $("#btnNotifyTestWecom");
  if (btnNotifyTestWecom) btnNotifyTestWecom.addEventListener("click", () => testNotifyChannel("wecom"));
  const btnDirProbe = $("#btnDirProbeRefresh");
  if (btnDirProbe) btnDirProbe.addEventListener("click", () => refreshDirProbe(btnDirProbe));
  const btnPwd = $("#btnPwdSave");
  if (btnPwd) btnPwd.addEventListener("click", async () => {
    const username = $("#cfgUser").value.trim();
    const password = $("#cfgPwd").value;
    const curInput = $("#cfgPwdCur");
    const current_password = curInput ? curInput.value : "";
    if (!current_password) return toast(tr("请先填写当前密码"), "err");
    if (password && password.length < 8) return toast(tr("新密码至少 8 位"), "err");
    if (!password && !username) return toast(tr("没有要修改的内容"), "err");
    try {
      const r = await api("/api/password", {
        method: "POST", body: JSON.stringify({ username, password, current_password })
      });
      $("#cfgPwd").value = "";
      if (curInput) curInput.value = "";
      if (password) {
        toast(tr("账号密码已更新，其它设备的登录已失效，请重新登录"), "ok");
        setTimeout(() => location.replace((API_BASE || "") + "/"), 800);
      } else {
        toast(tr("账号已更新：{name}", { name: r.username || username }), "ok");
      }
      MLD.cmd.run("settings.refreshData");
    } catch (e) {
      toast(tr("保存失败：{error}", { error: e.message }), "err");
    }
  });
  const btnLogout = $("#btnLogout");
  if (btnLogout) btnLogout.addEventListener("click", async () => {
    btnLogout.disabled = true;
    try {
      await api("/api/logout", { method: "POST", body: "{}" });
    } catch (e) {
      // 会话已失效也照样回登录页
    }
    location.replace((API_BASE || "") + "/login.html");
  });
  // 行是按注册表动态生成的，绑定走事件委托：平台清单晚到时也不会漏绑。
  ensureCookieRows();
  const ckRows = $("#cookieRows");
  const ckSuffix = el => (el && el.id ? el.id.replace(/^cfgCookie/, "") : "");
  if (ckRows) {
    ckRows.addEventListener("input", e => {
      const sfx = ckSuffix(e.target);
      if (sfx) invalidateCookieState(sfx);
    });
    ckRows.addEventListener("change", e => {
      if (ckSuffix(e.target)) scheduleCookieCheck();
    });
    ckRows.addEventListener("click", e => {
      const btn = e.target.closest ? e.target.closest(".ck-clear") : null;
      if (!btn) return;
      const sfx = (btn.id || "").replace(/^ckClear/, "");
      const key = btn.getAttribute("data-ck-key") || "";
      if (sfx && key) clearCookie(key, sfx, btn);
    });
  }
  $("#btnProbe").addEventListener("click", () => loadSourceHealth(true));
  $("#btnNetprobe").addEventListener("click", runNetprobe);
  const btnCache = $("#btnCacheClear");
  if (btnCache) btnCache.addEventListener("click", clearPlayCache);
  const btnCoverGc = $("#btnCoverGc");
  if (btnCoverGc) btnCoverGc.addEventListener("click", clearCoverCache);
  const btnAliases = $("#btnArtistLookup");
  if (btnAliases) btnAliases.addEventListener("click", lookupArtistAliases);

}

export { bindSettingsEvents as settings };




/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.events = MLD.events || {};
Object.assign(MLD.events, { settings: bindSettingsEvents });
