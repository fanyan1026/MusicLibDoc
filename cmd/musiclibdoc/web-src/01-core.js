(function (MLD) {
/* 乐库医生 MusicLibDoc 前端 */
const $ = (s, r) => (r || document).querySelector(s);
const $$ = (s, r) => Array.from((r || document).querySelectorAll(s));

const GRID_PAGE_SIZE = 24;
const STAT_PAGE_SIZE = 30;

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


function esc(s) {
  return String(s == null ? "" : s).replace(/[&<>"']/g, c => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;"
  }[c]));
}

// 登录态走会话 Cookie（ld_sess），URL 里不需要也不支持 token 参数。
// 反向代理/远程访问前缀：页面可能挂在 /app/MusicLibDoc/ 下面，
// 所有接口都要带上这段前缀，否则请求会打到代理根目录、404。
const API_BASE = (() => {
  try {
    // 显式覆盖优先：反代把应用挂在没有扩展名的路径下（如 /app/MusicLibDoc/index）时，
    // 自动推断分不清「目录前缀」和「文件名」。部署方可以写
    // <meta name="ld-api-base" content="/app/MusicLibDoc"> 或 window.LD_API_BASE 指定。
    const forced = (typeof window !== "undefined" && window.LD_API_BASE) ||
      (typeof document !== "undefined" && document.querySelector &&
        (document.querySelector('meta[name="ld-api-base"]') || {}).content);
    if (forced) return String(forced).replace(/\/+$/, "");
    let p = location.pathname || "/";
    // 挂在反代子目录：/app/MusicLibDoc/ 或 /MusicLibDoc/
    if (p.endsWith("/")) return p.replace(/\/+$/, "");
    // 只有真正的静态文件名才剥掉最后一段，避免把应用前缀误当文件路径。
    if (!/\.(?:html?|css|js|mjs|json|txt|png|jpg|jpeg|webp|gif|svg|ico)$/i.test(p)) return p.replace(/\/+$/, "");
    return p.replace(/[^/]*$/, "").replace(/\/+$/, "");
  } catch (e) { return ""; }
})();

function apiUrl(path) {
  return API_BASE + path;
}

async function api(path, opts) {
  const headers = { "Content-Type": "application/json" };
  const url = apiUrl(path);
  let res;
  try {
    res = await fetch(url, Object.assign({ headers }, opts || {}));
  } catch (e) {
    throw new Error(MLD.i18n.tr("连不上服务：{url}\n当前页面：{page}\n常见原因：①端口没放行/没映射；②协议不对（页面是 https 而服务是 http，或反过来）；③经过反向代理时没转发子路径；④域名没解析到这台 NAS / 主机。\n原始错误：{error}", {
      url: url, page: location.href, error: e.message,
    }), { cause: e });
  }
  let data;
  try { data = await res.json(); } catch (e) { data = { error: MLD.i18n.tr("响应解析失败（HTTP {status}）", { status: res.status }) }; }
  if (res.status === 401) {
    // 会话过期 / 改了密码：直接回登录页（前缀与 API_BASE 一致，反代下也能命中）
    location.replace((API_BASE || "") + "/login.html");
    const err401 = new Error(MLD.i18n.trApi(data) || MLD.i18n.tr("未登录"));
    err401.code = data.code || "";
    err401.params = data.params || {};
    throw err401;
  }
  if (!res.ok || data.error) {
    const err = new Error(MLD.i18n.trApi(data) || ("HTTP " + res.status));
    // 调用方需要区分“文件已经移动但账本状态变了”(409) 和其它失败：
    // 前者不能显示成“移动失败”，否则用户会以为没搬而重复操作。
    err.status = res.status;
    // 稳定错误码：调用方按 code 判断业务分支，不再匹配中文文案。
    err.code = data.code || "";
    err.params = data.params || {};
    throw err;
  }
  return data;
}

function mediaUrl(url) {
  // 媒体地址统一处理：后端返回的是 /api/... 相对路径，走飞牛网关或反代子目录时
  // 必须补上 API_BASE，否则封面请求会打到站点根路径而 404（直连 8899 时才碰巧正常）。
  // audio 处已显式拼过 apiUrl()，这里判断前缀避免重复拼接。
  let u = url == null ? "" : String(url);
  if (API_BASE && u.startsWith("/") && !u.startsWith(API_BASE + "/")) u = API_BASE + u;
  // 所有媒体地址最终都拼进 HTML 属性，统一转义，避免封面/回调地址里的引号造成属性注入。
  return esc(u);
}

let NOTICE = { msg: "", kind: "ok", time: "" };
function openNotice(msg, kind, time) {
  NOTICE.msg = String(msg == null ? "" : msg);
  NOTICE.kind = kind || "ok";
  NOTICE.time = time || new Date().toLocaleString();
  const title = MLD.i18n.tr(kind === "err" ? MLD.i18n.tr("错误详情") : kind === "warn" ? MLD.i18n.tr("警告详情") : MLD.i18n.tr("提示详情"));
  $("#noticeTitle").textContent = title;
  $("#noticeTime").textContent = NOTICE.time;
  $("#noticeText").textContent = NOTICE.msg;
  $("#noticeModal").classList.remove("hidden");
}

function closeNotice() { $("#noticeModal").classList.add("hidden"); }

function toast(msg, kind) {
  kind = kind || "ok";
  const box = $("#toasts");
  if (!box) return;
  const item = document.createElement("div");
  item.className = "toast" + (kind === "err" ? " err" : kind === "warn" ? " warn" : "");
  const label = MLD.i18n.tr(kind === "err" ? MLD.i18n.tr("错误") : kind === "warn" ? MLD.i18n.tr("警告") : MLD.i18n.tr("提示"));
  const when = new Date().toLocaleTimeString();
  const long = String(msg || "").length > 52;
  item.innerHTML = `<div class="toast-head"><span>${label}</span><span class="t">${when}</span></div>` +
    `<div class="toast-body">${esc(msg)}</div>` +
    (long ? `<div class="toast-more">${MLD.i18n.tr("内容较长，点击查看全文 ›")}</div>` : "");
  const dismiss = () => item.remove();
  item.addEventListener("click", () => { openNotice(msg, kind, when); dismiss(); });
  box.appendChild(item);
  while (box.children.length > 4) box.firstElementChild.remove();
  let timer = setTimeout(dismiss, kind === "err" ? 9000 : kind === "warn" ? 7000 : 3600);
  item.addEventListener("mouseenter", () => clearTimeout(timer));
  item.addEventListener("mouseleave", () => { timer = setTimeout(dismiss, 2000); });
}

/* 模块入口：DOM 查询、网络请求、提示条。
 * 各业务模块用 `const { $, $$ } = MLD.dom;` 与
 * `const { esc, api, toast } = MLD.core;` 取本地别名，不再依赖全局函数。
 */
window.MLD = window.MLD || {};
MLD.dom = { $, $$ };
MLD.net = { API_BASE, apiUrl, api };
MLD.ui = MLD.ui || {};
MLD.ui.toast = toast;
MLD.ui.openNotice = openNotice;
MLD.ui.closeNotice = closeNotice;
MLD.core = { esc, mediaUrl, API_BASE, apiUrl, api, GRID_PAGE_SIZE, STAT_PAGE_SIZE, THEME_KEY, THEME_CHOICES, currentThemePref, resolveTheme, applyTheme, scheduleThemeTimer, setThemePref, initTheme, markEmbedded, timeIsDark, systemIsDark, NOTICE, openNotice, closeNotice, toast };
})(window.MLD = window.MLD || {});
