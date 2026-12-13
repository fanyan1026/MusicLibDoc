/*
 * @export core: THEME_CHOICES, THEME_KEY, applyTheme, currentThemePref, initTheme, markEmbedded, resolveTheme, scheduleThemeTimer, setThemePref, systemIsDark, timeIsDark
 * @import dom: $, $$
 * @import i18n: tr
 */
(function (MLD) {
const { $, $$ } = MLD.dom;

/* ---------------- 液态玻璃外观：自动 / 跟随系统 / 浅色 / 深色 ---------------- */
const THEME_KEY = "ld_theme";
const THEME_CHOICES = { auto: MLD.i18n.tr("自动"), system: MLD.i18n.tr("跟随系统"), light: MLD.i18n.tr("浅色"), dark: MLD.i18n.tr("深色") };
let themeTimer = null;

function markEmbedded() {
  try {
    if (window.self !== window.top) document.documentElement.classList.add("in-iframe");
  } catch (e) { /* 跨域父页面拿不到 top 时按普通页面处理 */ }
}

function timeIsDark(now) {
  const h = (now || new Date()).getHours();
  return h < 7 || h >= 19;
}

function systemIsDark() {
  try {
    return !!(window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches);
  } catch (e) { return false; }
}

function currentThemePref() {
  try {
    const p = localStorage.getItem(THEME_KEY) || "auto";
    return THEME_CHOICES[p] ? p : "auto";
  } catch (e) { return "auto"; }
}

function resolveTheme(pref) {
  if (pref === "light") return "light";
  if (pref === "dark") return "dark";
  if (pref === "system") return systemIsDark() ? "dark" : "light";
  return timeIsDark() ? "dark" : "light";
}

function applyTheme() {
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

function scheduleThemeTimer(pref) {
  if (themeTimer) { clearInterval(themeTimer); themeTimer = null; }
  // 自动模式按分钟检查，跨过 7:00 / 19:00 会自己切换。
  if (pref === "auto") themeTimer = setInterval(applyTheme, 60 * 1000);
}

function setThemePref(pref) {
  if (!THEME_CHOICES[pref]) pref = "auto";
  try { localStorage.setItem(THEME_KEY, pref); } catch (e) {}
  applyTheme();
}

function initTheme() {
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
Object.assign(MLD.core, {
  THEME_KEY, THEME_CHOICES, currentThemePref, resolveTheme, applyTheme,
  scheduleThemeTimer, setThemePref, initTheme, markEmbedded, timeIsDark, systemIsDark,
});
})(window.MLD = window.MLD || {});
