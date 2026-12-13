(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { esc } = MLD.core;
const { tr } = MLD.i18n;

/* ---------------- 数据加载 ---------------- */
async function loadConfig() {
  S.config = await MLD.net.api("/api/config");
}


async function loadStatus() {
  const d = await MLD.net.api("/api/status");
  S.stats = d.stats || {};
  // 状态接口不再返回 config；需要配置时显式读 /api/config（loadConfig）。
  MLD.library.renderStats();
  MLD.jobs.renderJobList(d.running, d.queued);
  // 刷新页面后要从 status 快照里恢复进行中的任务：d.job 只是当前选中项，
  // 真正跑着的任务在 d.running 列表里，漏掉它会导致进度条不再自动跟进。
  // 去重后逐个恢复：刷新时可能有多个任务并发（扫描 + 候选检索等），
  // 以前只跟随一个，其余任务虽在后台正常完成，但进度条和完成提示都看不到。
  const seen = new Set();
  const live = [d.job, ...(d.running || []), ...(d.queued || [])]
    .filter(j => {
      if (!j || !j.id || !["running", "cancelling", "queued"].includes(j.status)) return false;
      if (seen.has(j.id)) return false;   // d.job 可能与 running 里的项重复
      seen.add(j.id);
      return true;
    });
  if (live.length) {
    $("#jobbar").classList.remove("hidden");
    $("#jobbarSlot").classList.remove("hidden");
    // 优先展示正在运行的那个；watchJob 内部用 S.jobWatchers 支持多个并存。
    // 显式算排序权重：正在跑（running/cancelling）排前面，排队任务排后面。
    // 以前用两个布尔表达式相减，结果对但读起来像笔误。
    const rank = j => (["running", "cancelling"].includes(j.status) ? 0 : 1);
    const ordered = [...live].sort((a, b) => rank(a) - rank(b));
    ordered.forEach(j => MLD.jobs.watchJob(j, true));
  }
}

async function loadLibrary() {
  // 首屏只要专辑清单（skeleton=1）：曲目明细等统计页/目录树真正需要时再按需拉一次。
  // 以前这里先 await loadTracks() 再拉骨架，万级曲库首屏等于传两份全量 JSON，
  // skeleton 省下的那部分又在 /api/tracks 上传了一遍。
  const d = await MLD.net.api("/api/library?skeleton=1");
  S.lib = d;
  S.libVersion = (S.libVersion || 0) + 1;
  // 骨架换了 = 库里的数据变了：把曲目全量标记为过期，下一次需要时重新拉。
  // 故意保留 S.tracks 里的旧数据，避免正读它的视图瞬间拿到空表显示“0 首”。
  S.tracksReady = false;
  S.tracksError = "";
  if (S.artistFilter && !(S.lib.artists || []).some(a => a.id === S.artistFilter)) {
    S.artistFilter = "";
  }
  if (S.lastScopeArtist && !(S.lib.artists || []).some(a => a.id === S.lastScopeArtist)) {
    S.lastScopeArtist = "";
  }
  MLD.tree.renderTree();
  MLD.main.renderMain();
}

/* 曲目明细按需补拉。
   首屏的专辑骨架不带 tracks，打开专辑/批量操作时按 id 补这一张；
   已经拉过的直接返回，避免来回请求。 */
async function ensureAlbumTracks(id) {
  const al = (S.lib.albums || []).find(a => a.id === id);
  if (!al) return null;
  if (Array.isArray(al.tracks)) return al;
  try {
    const r = await MLD.net.api("/api/library/album?id=" + encodeURIComponent(id));
    if (r && r.album) {
      al.tracks = r.album.tracks || [];
      if (r.album.stats) al.stats = r.album.stats;
      if (r.album.track_ids) al.track_ids = r.album.track_ids;
    }
  } catch (e) {
    // 不要写成空数组：Array.isArray 为真会让这张专辑永远显示 0 首、不再重试。
    al.tracks = undefined;
    al.tracksError = e && e.message ? e.message : tr("读取曲目失败");
  }
  return al;
}

/* ---------------- 曲目全量（/api/tracks）按需加载 ----------------
   /api/tracks 在万级曲库下是 MB 级响应（每首带 issues/extra/路径）。首屏只拉专辑骨架，
   真正要用的时候再拉：统计/警告列表、目录树、按歌名搜索；专辑详情走 ensureAlbumTracks
   的单张补拉，不需要它。并发调用共用同一次请求，拉完统一通知等着的视图重绘。 */
let _tracksPromise = null;
const _tracksWaiters = [];

function onTracksReady(fn) { _tracksWaiters.push(fn); }

function notifyTracksReady() {
  const waiters = _tracksWaiters.splice(0);
  waiters.forEach(fn => { try { fn(); } catch (e) { console.error(e); } });
}

function ensureTracks() {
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
function tracksPending(el, rerender) {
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

async function loadTracks() {
  // 强制重拉（保留给需要“一定拿到最新”的调用点）
  S.tracksReady = false;
  S.tracksError = "";
  return ensureTracks();
}

/* ---------------- 顶栏 ---------------- */

/* 库数据加载：配置、状态、专辑骨架、曲目全量按需加载与等待队列。 */
MLD.library = MLD.library || {};
Object.assign(MLD.library, {
  loadConfig, loadStatus, loadLibrary, ensureAlbumTracks,
  onTracksReady, notifyTracksReady, ensureTracks, tracksPending, loadTracks,
});
})(window.MLD = window.MLD || {});
