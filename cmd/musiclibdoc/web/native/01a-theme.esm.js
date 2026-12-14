/* 原生 ES module 构建产物（源：web-src/01a-theme.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";

/*
 * @export core: THEME_CHOICES, THEME_KEY, applyTheme, currentThemePref, initTheme, markEmbedded, resolveTheme, scheduleThemeTimer, setThemePref, systemIsDark, timeIsDark
 * @import dom: $, $$
 * @import i18n: tr
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { $, $$ } from "./01-core.esm.js";

/* ---------------- 液态玻璃外观：自动 / 跟随系统 / 浅色 / 深色 ---------------- */
export const THEME_KEY = "ld_theme";
export const THEME_CHOICES = { auto: MLD.i18n.tr("自动"), system: MLD.i18n.tr("跟随系统"), light: MLD.i18n.tr("浅色"), dark: MLD.i18n.tr("深色") };
let themeTimer = null;

export function markEmbedded() {
  try {
    if (window.self !== window.top) document.documentElement.classList.add("in-iframe");
  } catch (e) { /* 跨域父页面拿不到 top 时按普通页面处理 */ }
}

export function timeIsDark(now) {
  const h = (now || new Date()).getHours();
  return h < 7 || h >= 19;
}

export function systemIsDark() {
  try {
    return !!(window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches);
  } catch (e) { return false; }
}

export function currentThemePref() {
  try {
    const p = localStorage.getItem(THEME_KEY) || "auto";
    return THEME_CHOICES[p] ? p : "auto";
  } catch (e) { return "auto"; }
}

export function resolveTheme(pref) {
  if (pref === "light") return "light";
  if (pref === "dark") return "dark";
  if (pref === "system") return systemIsDark() ? "dark" : "light";
  return timeIsDark() ? "dark" : "light";
}

export function applyTheme() {
  const pref = currentThemePref();
  const resolved = resolveTheme(pref);
  const root = document.documentElement;
  root.dataset.theme = resolved;
  root.dataset.themePref = pref;
  root.style.colorScheme = resolved;
  const themeName = MLD.i18n.tr(THEME_CHOICES[pref]);
  const label = $("#themeLabel");
  if (label) label.textContent = MLD.i18n.tr("外观 · {theme}", { theme: themeName }) + (pref === "auto" || pref === "system" ? (resolved === "dark" ? MLD.i18n.tr("·夜") : MLD.i18n.tr("·日")) : "");
  const now = $("#themeNow");
  if (now) now.textContent = resolved === "dark" ? MLD.i18n.tr("深色玻璃") : MLD.i18n.tr("浅色玻璃");
  $$("#themeGrid .theme-card").forEach(b => {
    const on = b.getAttribute("data-theme-choice") === pref;
    b.classList.toggle("active", on);
    b.setAttribute("aria-pressed", on ? "true" : "false");
  });
  const btn = $("#btnTheme");
  if (btn) btn.title = MLD.i18n.tr("当前外观：{theme}（{mode}）", {
    theme: themeName,
    mode: resolved === "dark" ? MLD.i18n.tr("深色") : MLD.i18n.tr("浅色"),
  });
  scheduleThemeTimer(pref);
}

export function scheduleThemeTimer(pref) {
  if (themeTimer) { clearInterval(themeTimer); themeTimer = null; }
  // 自动模式按分钟检查，跨过 7:00 / 19:00 会自己切换。
  if (pref === "auto") themeTimer = setInterval(applyTheme, 60 * 1000);
}

export function setThemePref(pref) {
  if (!THEME_CHOICES[pref]) pref = "auto";
  try { localStorage.setItem(THEME_KEY, pref); } catch (e) {}
  applyTheme();
}

export function initTheme() {
  applyTheme();
  $$("#themeGrid .theme-card").forEach(b => {
    b.addEventListener("click", () => setThemePref(b.getAttribute("data-theme-choice")));
  });
  try {
    const mq = window.matchMedia("(prefers-color-scheme: dark)");
    const onChange = () => { if (currentThemePref() === "system") applyTheme(); };
    if (mq.addEventListener) mq.addEventListener("change", onChange);
    else if (mq.addListener) mq.addListener(onChange);
  } catch (e) { /* 老浏览器没有系统深浅色查询，忽略 */ }
}

/* 外观：自动/跟随系统/浅色/深色，按分钟检查跨时段切换。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.core = MLD.core || {};
Object.assign(MLD.core, { THEME_CHOICES, THEME_KEY, applyTheme, currentThemePref, initTheme, markEmbedded, resolveTheme, scheduleThemeTimer, setThemePref, systemIsDark, timeIsDark });
