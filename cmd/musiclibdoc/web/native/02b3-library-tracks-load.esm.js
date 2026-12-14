/* 原生 ES module 构建产物（源：web-src/02b3-library-tracks-load.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";

/* ---------------- 曲目全量（/api/tracks）按需加载 ----------------
   /api/tracks 在万级曲库下是 MB 级响应（每首带 issues/extra/路径）。首屏只拉专辑骨架，
   真正要用的时候再拉：统计/警告列表、目录树、按歌名搜索；专辑详情走 ensureAlbumTracks
   的单张补拉，不需要它。并发调用共用同一次请求，拉完统一通知等着的视图重绘。
 * @export library: ensureTracks, loadTracks, notifyTracksReady, onTracksReady, tracksPending
 * @import core: esc
 * @import i18n: tr
 * @import net: api
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { esc } from "./01-core.esm.js";
const { tr } = MLD.i18n;const S = MLD.state;

let _tracksPromise = null;
const _tracksWaiters = [];

export function onTracksReady(fn) { _tracksWaiters.push(fn); }

export function notifyTracksReady() {
  const waiters = _tracksWaiters.splice(0);
  waiters.forEach(fn => { try { fn(); } catch (e) { console.error(e); } });
}

export function ensureTracks() {
  if (S.tracksReady) return Promise.resolve(S.tracks);
  if (_tracksPromise) return _tracksPromise;
  _tracksPromise = MLD.net.api("/api/tracks").then(d => {
    const map = {};
    (d.tracks || []).forEach(t => { map[t.id] = t; });
    // 整表替换而不是先清空：扫描/修复刚结束时页面若正在读 S.tracks，清空窗口会得到“0 首”
    S.tracks = map;
    S.tracksReady = true;
    S.tracksError = "";
    S.tracksVersion = (S.tracksVersion || 0) + 1;   // 目录树等按曲目版本做的缓存据此失效
    return S.tracks;
  }).catch(e => {
    S.tracksError = (e && e.message) || tr("读取曲目失败");
    throw e;
  }).finally(() => {
    _tracksPromise = null;
    notifyTracksReady();
  });
  return _tracksPromise;
}

/* 视图先画好占位再调用；返回 true 表示占位已经接管这块区域，调用方直接 return。 */
export function tracksPending(el, rerender) {
  if (S.tracksReady) return false;
  if (S.tracksError && !_tracksPromise) {
    el.innerHTML = `<div class="empty" style="padding:40px 20px">${tr("读取曲目失败：{why}", { why: esc(S.tracksError) })}<br><button class="btn small ghost" data-tracks-retry>${tr("重试")}</button></div>`;
    el.onclick = e => { if (e.target.closest("[data-tracks-retry]")) { S.tracksError = ""; rerender(); } };
    return true;
  }
  el.innerHTML = `<div class="empty" style="padding:40px 20px">${tr("正在加载曲目数据…")}<br><span class="hint muted" style="font-size:12px">${tr("首屏只加载专辑清单，曲目明细按需加载")}</span></div>`;
  onTracksReady(rerender);
  ensureTracks().catch(() => {});
  return true;
}

export async function loadTracks() {
  // 强制重拉（保留给需要“一定拿到最新”的调用点）
  S.tracksReady = false;
  S.tracksError = "";
  return ensureTracks();
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.library = MLD.library || {};
Object.assign(MLD.library, { ensureTracks, loadTracks, notifyTracksReady, onTracksReady, tracksPending });
