/*
 * @export services: cookieRows, ensureCookieRows
 * @import core: esc
 * @import dom: $
 * @import i18n: tr
 * @import platforms: cookiePlatforms, platLabel
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { $, esc } from "./01-core.esm.js";
import { tr } from "./00-i18n.js";
import { cookiePlatforms, platLabel } from "./01b-platforms.esm.js";

/*
 * 「Cookie 登录态」面板的行由注册表生成：哪个平台声明了 cookie_key 就有一行，
 * 没声明（如酷我）就不出这一行。
 *
 * 行内 id 沿用老规则（cfgCookie / ckSaved / cookieState / ckClear + cookie_key 首
 * 字母大写），所以网易云 → cfgCookieNetease、QQ → cfgCookieQq，老的引用和用户
 * 习惯都不变；以后加一个需要 Cookie 的平台，只要在平台文件里写 CookieKey（和
 * CookieHint 占位示例），这里就自动多一行，不用再改 UI。
 */
function rowHtml(r) {
  const lbl = esc(platLabel(r.label));
  return `
    <label class="field">
      <span>${lbl} Cookie<span class="ck-saved" id="ckSaved${esc(r.suffix)}"></span></span>
      <input type="text" id="cfgCookie${esc(r.suffix)}" data-ck-key="${esc(r.key)}" placeholder="${esc(r.hint || "")}">
    </label>
    <div class="cookie-row">
      <div class="cookie-state" id="cookieState${esc(r.suffix)}"><span class="muted">${tr("未检测")}</span></div>
      <button type="button" class="ck-clear" id="ckClear${esc(r.suffix)}" data-ck-key="${esc(r.key)}">${tr("清除已保存")}</button>
    </div>`;
}

export function cookieRows() {
  return cookiePlatforms();
}

/* 幂等：平台清单一次运行内不变，已经渲染过就直接返回（重复调用不会丢输入）。 */
export function ensureCookieRows() {
  const box = $("#cookieRows");
  if (!box) return;
  const rows = cookiePlatforms();
  const sig = rows.map(r => r.key).join(",");
  if (box.getAttribute("data-rows") === sig && box.children.length) return;
  box.innerHTML = rows.map(rowHtml).join("");
  box.setAttribute("data-rows", sig);
}


