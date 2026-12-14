/* 原生 ES module 构建产物（源：web-src/02-library.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02a-library-stats.esm.js";

/*
 * @export library: ensureAlbumTracks, loadConfig, loadLibrary, loadStatus
 * @import dom: $
 * @import i18n: tr

 * @import library: renderStats
 * @import core: api
 * @import cmd: run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $, api } from "./01-core.esm.js";
import { renderStats } from "./02a-library-stats.esm.js";

const S = MLD.state;

/* ---------------- 数据加载 ---------------- */
export async function loadConfig() {
  S.config = await api("/api/config");
}

export async function loadStatus() {
  const d = await api("/api/status");
  S.stats = d.stats || {};
  // 状态接口不再返回 config；需要配置时显式读 /api/config（loadConfig）。
  renderStats();
  MLD.cmd.run("jobs.renderJobList", d.running, d.queued);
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
    ordered.forEach(j => MLD.cmd.run("jobs.watch", j, true));
  }
}

export async function loadLibrary() {
  // 首屏只要专辑清单（skeleton=1）：曲目明细等统计页/目录树真正需要时再按需拉一次。
  // 以前这里先 await loadTracks() 再拉骨架，万级曲库首屏等于传两份全量 JSON，
  // skeleton 省下的那部分又在 /api/tracks 上传了一遍。
  const d = await api("/api/library?skeleton=1");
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
  MLD.cmd.run("tree.renderTree");
  MLD.cmd.run("main.render");
}

/* 曲目明细按需补拉。
   首屏的专辑骨架不带 tracks，打开专辑/批量操作时按 id 补这一张；
   已经拉过的直接返回，避免来回请求。 */
export async function ensureAlbumTracks(id) {
  const al = (S.lib.albums || []).find(a => a.id === id);
  if (!al) return null;
  if (Array.isArray(al.tracks)) return al;
  try {
    const r = await api("/api/library/album?id=" + encodeURIComponent(id));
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

/* 曲目全量与等待队列在 02b3（加载晚于本段），调用方走 MLD.library.*。 */

/* ---------------- 顶栏 ---------------- */

/* 库数据加载：配置、状态、专辑骨架与单张曲目补拉。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.library = MLD.library || {};
Object.assign(MLD.library, { ensureAlbumTracks, loadConfig, loadLibrary, loadStatus });
