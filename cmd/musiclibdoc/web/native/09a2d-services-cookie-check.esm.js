/* 原生 ES module 构建产物（源：web-src/09a2d-services-cookie-check.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./09a2b-cookie-rows.esm.js";

/* Cookie 登录态检测：把 /api/cookie/check 的结果渲染成「有效/失效/受限/未填写」标签，
 * 带序号防抖，避免旧响应覆盖新结果。加载晚于 09a2c，清除 Cookie 时由后者调用 invalidate。
 * @export services: checkCookies, invalidateCookieState, renderCookieState, scheduleCookieCheck
 * @import core: api, esc
 * @import dom: $
 * @import i18n: tr, trApiItem
 * @import services: cookieRows, ensureCookieRows
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { $ } from "./01-core.esm.js";
import { esc, api } from "./01-core.esm.js";
const { tr, trApiItem } = MLD.i18n;import { cookieRows, ensureCookieRows } from "./09a2b-cookie-rows.esm.js";

const COOKIE_STATE = {
  ok: { text: tr("有效"), cls: "ok" },
  bad: { text: tr("失效"), cls: "bad" },
  warn: { text: tr("受限"), cls: "warn" },
  unset: { text: tr("未填写"), cls: "warn" },
  unknown: { text: tr("未检测"), cls: "" },
};

export function renderCookieState(suffix, d) {
  const box = $("#cookieState" + suffix);
  if (!box) return;
  if (!d) {
    box.innerHTML = `<span class="muted">${tr("未检测")}</span>`;
    return;
  }
  const st = COOKIE_STATE[d.state] || COOKIE_STATE.unknown;
  const when = d.ts ? new Date(d.ts * 1000).toLocaleTimeString() : "";
  box.innerHTML = `<span class="src-tag ${st.cls}">${st.text}</span>` +
    `<span class="src-msg">${esc(trApiItem({ code: d.message_code, params: d.message_params, message: d.message }))}</span>` +
    (when ? `<span class="src-time">${esc(when)}</span>` : "");
}

let cookieCheckTimer = 0;
let cookieCheckSeq = 0;

export function invalidateCookieState(suffix) {
  cookieCheckSeq++;
  clearTimeout(cookieCheckTimer);
  renderCookieState(suffix, null);
}

export function scheduleCookieCheck() {
  clearTimeout(cookieCheckTimer);
  cookieCheckTimer = setTimeout(checkCookies, 500);
}

export async function checkCookies() {
  clearTimeout(cookieCheckTimer);
  ensureCookieRows();
  const seq = ++cookieCheckSeq;
  const rows = cookieRows();
  const payload = {};
  // 输入框为空时不要传空串：后端会沿用 config.json 里已保存的 Cookie。
  // 保存后输入框不回显明文，若把空串传过去，检测会误报「未填写」，
  // 让人误以为 Cookie 没保存上。只有粘贴了新值才用它做临时检测。
  rows.forEach(({ key, suffix }) => {
    const el = $("#cfgCookie" + suffix);
    const v = el ? el.value.trim() : "";
    if (v) payload[key] = v;
  });
  rows.forEach(({ suffix }) => {
    const box = $("#cookieState" + suffix);
    if (box) box.innerHTML = `<span class="muted"><span class="spin"></span>${tr("正在检测登录态…")}</span>`;
  });
  try {
    const d = await api("/api/cookie/check", {
      method: "POST", body: JSON.stringify(payload)
    });
    if (seq !== cookieCheckSeq) return;
    rows.forEach(({ key, suffix }) => renderCookieState(suffix, d[key]));
  } catch (e) {
    if (seq !== cookieCheckSeq) return;
    rows.forEach(({ suffix }) => {
      const box = $("#cookieState" + suffix);
      if (box) box.innerHTML = `<span class="src-tag bad">${tr("失败")}</span><span class="src-msg">${esc(e.message)}</span>`;
    });
  }
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.services = MLD.services || {};
Object.assign(MLD.services, { checkCookies, invalidateCookieState, renderCookieState, scheduleCookieCheck });
