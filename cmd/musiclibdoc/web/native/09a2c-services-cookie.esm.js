/* 原生 ES module 构建产物（源：web-src/09a2c-services-cookie.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./01b-platforms.esm.js";
import "./09a2b-cookie-rows.esm.js";
import "./09a2d-services-cookie-check.esm.js";

/*
 * @export services: clearCookie, renderCookieSaved
 * @import core: api, toast
 * @import dom: $
 * @import i18n: tr
 * @import platforms: platLabel
 * @import services: cookieRows, ensureCookieRows, invalidateCookieState
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $, api, toast } from "./01-core.esm.js";
import { invalidateCookieState } from "./09a2d-services-cookie-check.esm.js";
import { platLabel } from "./01b-platforms.esm.js";
import { cookieRows, ensureCookieRows } from "./09a2b-cookie-rows.esm.js";

const S = MLD.state;

/* Cookie 保存状态：GET 不回显明文，只回传「是否已保存 + 字符数」。
 * 行本身由注册表生成（09a2b），这里只负责往已有的行里填状态。 */
export function renderCookieSaved() {
  ensureCookieRows();
  const c = (S.config || {}).cookies || {};
  const set = c.set || {}, sizes = c.len || {};
  cookieRows().forEach(({ key, suffix, hint }) => {
    const badge = $("#ckSaved" + suffix);
    const input = $("#cfgCookie" + suffix);
    const btn = $("#ckClear" + suffix);
    const on = !!set[key + "_set"];
    const n = Number(sizes[key]) || 0;
    if (badge) {
      badge.className = "ck-saved " + (on ? "on" : "off");
      badge.textContent = on ? tr("✓ 已保存（{n} 字符，明文不回显）", { n }) : tr("未保存");
    }
    if (input) input.placeholder = on ? tr("留空 = 沿用已保存的 Cookie；粘贴新值可覆盖") : (hint || "");
    if (btn) {
      btn.style.display = on ? "" : "none";
      btn.dataset.armed = "";
      btn.classList.remove("armed");
      btn.textContent = tr("清除已保存");
    }
  });
}

/* 失效的 Cookie 需要显式清除：留空保存是「保留」语义，清空输入框并不会删除 */
export async function clearCookie(platform, suffix, btn) {
  if (btn && btn.dataset.armed !== "1") {
    btn.dataset.armed = "1";
    btn.classList.add("armed");
    btn.textContent = tr("再点一次确认清除");
    setTimeout(() => {
      if (!btn.isConnected) return;
      btn.dataset.armed = "";
      btn.classList.remove("armed");
      btn.textContent = tr("清除已保存");
    }, 4000);
    return;
  }
  const label = platLabel(platform);
  try {
    await api("/api/config", { method: "POST", body: JSON.stringify({ cookies: { clear: [platform] } }) });
  } catch (e) {
    toast(tr("清除失败：{error}", { error: e.message || "" }), "err");
    return;
  }
  // 提交已成功，回读失败不能再报「清除失败」——否则用户会以为没清掉而重复操作。
  let readbackErr = null;
  try { S.config = await api("/api/config"); } catch (e) { readbackErr = e; }
  const input = $("#cfgCookie" + suffix);
  if (input) input.value = "";
  renderCookieSaved();
  invalidateCookieState(suffix);
  toast(readbackErr
    ? tr("{label} Cookie 已清除，但回读配置失败，请刷新页面确认", { label })
    : tr("{label} Cookie 已清除，该平台将退回匿名访问", { label }), readbackErr ? "warn" : "ok");
}

/* Cookie 登录态检测在 09a2d（加载晚于本段），清除后走 invalidateCookieState。 */



/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.services = MLD.services || {};
Object.assign(MLD.services, { clearCookie, renderCookieSaved });
