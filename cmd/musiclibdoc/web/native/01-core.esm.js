/* 原生 ES module 构建产物（源：web-src/01-core.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";

/*
 * @export cmd: on=onCmd, run=runCmd
 * @export core: API_BASE, GRID_PAGE_SIZE, NOTICE, STAT_PAGE_SIZE, api, apiUrl, closeNotice, esc, fmtBytes, jobPct, mediaUrl, openNotice, toast
 * @export dom: $, $$
 * @export net: API_BASE, api, apiUrl
 * @export ui: closeNotice, openNotice, toast
 * @import i18n: tr, trApi
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* 乐库医生 MusicLibDoc 前端 */
export const $ = (s, r) => (r || document).querySelector(s);
export const $$ = (s, r) => Array.from((r || document).querySelectorAll(s));

export const GRID_PAGE_SIZE = 24;
export const STAT_PAGE_SIZE = 30;

export function esc(s) {
  return String(s == null ? "" : s).replace(/[&<>"']/g, c => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;"
  }[c]));
}

// 登录态走会话 Cookie（ld_sess），URL 里不需要也不支持 token 参数。
// 反向代理/远程访问前缀：页面可能挂在 /app/MusicLibDoc/ 下面，
// 所有接口都要带上这段前缀，否则请求会打到代理根目录、404。
export const API_BASE = (() => {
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

export function apiUrl(path) {
  return API_BASE + path;
}

export async function api(path, opts) {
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

export function mediaUrl(url) {
  // 媒体地址统一处理：后端返回的是 /api/... 相对路径，走飞牛网关或反代子目录时
  // 必须补上 API_BASE，否则封面请求会打到站点根路径而 404（直连 8899 时才碰巧正常）。
  // audio 处已显式拼过 apiUrl()，这里判断前缀避免重复拼接。
  let u = url == null ? "" : String(url);
  if (API_BASE && u.startsWith("/") && !u.startsWith(API_BASE + "/")) u = API_BASE + u;
  // 所有媒体地址最终都拼进 HTML 属性，统一转义，避免封面/回调地址里的引号造成属性注入。
  return esc(u);
}

export let NOTICE = { msg: "", kind: "ok", time: "" };
export function openNotice(msg, kind, time) {
  NOTICE.msg = String(msg == null ? "" : msg);
  NOTICE.kind = kind || "ok";
  NOTICE.time = time || new Date().toLocaleString();
  const title = MLD.i18n.tr(kind === "err" ? MLD.i18n.tr("错误详情") : kind === "warn" ? MLD.i18n.tr("警告详情") : MLD.i18n.tr("提示详情"));
  $("#noticeTitle").textContent = title;
  $("#noticeTime").textContent = NOTICE.time;
  $("#noticeText").textContent = NOTICE.msg;
  $("#noticeModal").classList.remove("hidden");
}

export function closeNotice() { $("#noticeModal").classList.add("hidden"); }

export function toast(msg, kind) {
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

/* 字节数转人类可读：设置页缓存统计、审计记录都用它，与具体业务无关，放核心层。 */
export function fmtBytes(n) {
  n = Number(n) || 0;
  if (n >= 1024 * 1024 * 1024) return (n / (1024 * 1024 * 1024)).toFixed(2) + " GB";
  if (n >= 1024 * 1024) return (n / (1024 * 1024)).toFixed(1) + " MB";
  if (n >= 1024) return (n / 1024).toFixed(1) + " KB";
  return n + " B";
}

/* 任务进度百分比：纯计算，任务列表/详情/气泡三处共用。
 * 完成的任务一律满格——单曲写入这类没有明确 total 的任务，
 * 只按 progress/total 算会永远停在 0%，看起来像没结束。
 * 从 08-jobs 下沉到这里：任务族三段的渲染都要它，留在业务段会连成环。
 */
export function jobPct(j) {
  if (j.status === "done") return 100;
  return j.total ? Math.min(100, Math.round(j.progress / j.total * 100)) : 0;
}

/* 命令表：跨段「谁需要谁」反转的落点。
 * 渲染/刷新这类入口被动作段广泛调用，直接引用会把两个模块绑成环；
 * 改成 provider 在加载时 `onCmd("ns.name", fn)` 登记、consumer 用
 * `runCmd("ns.name", ...args)` 触发，依赖方向就只剩 provider 一侧的单向登记。
 * 未登记的键返回 undefined（含 Promise 语义：已登记时原样返回 handler 的返回值）。
 */
const commands = Object.create(null);
function onCmd(name, fn) {
  if (typeof name === "string" && typeof fn === "function") commands[name] = fn;
}
function runCmd(name, ...args) {
  const fn = commands[name];
  return typeof fn === "function" ? fn(...args) : undefined;
}

/* 模块入口：DOM 查询、网络请求、提示条。
 * 各业务模块用 `const { $, $$ } = MLD.dom;` 与
 * `const { esc, api, toast } = MLD.core;` 取本地别名，不再依赖全局函数。
 */

export { onCmd as on, runCmd as run };

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.cmd = MLD.cmd || {};
MLD.core = MLD.core || {};
MLD.dom = MLD.dom || {};
MLD.net = MLD.net || {};
MLD.ui = MLD.ui || {};
Object.assign(MLD.cmd, { on: onCmd, run: runCmd });
Object.assign(MLD.core, { API_BASE, GRID_PAGE_SIZE, NOTICE, STAT_PAGE_SIZE, api, apiUrl, closeNotice, esc, fmtBytes, jobPct, mediaUrl, openNotice, toast });
Object.assign(MLD.dom, { $, $$ });
Object.assign(MLD.net, { API_BASE, api, apiUrl });
Object.assign(MLD.ui, { closeNotice, openNotice, toast });
