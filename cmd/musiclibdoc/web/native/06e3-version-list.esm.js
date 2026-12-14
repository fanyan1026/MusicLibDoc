/* 原生 ES module 构建产物（源：web-src/06e3-version-list.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";

/* 平台专辑候选列表渲染：版本卡片、本地多出/平台多出提示、歌手其它专辑。
 * 纯模板拼装，不发请求；查询与选版流程在 06e3-version-picker（加载晚于本段）。
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 * @export actions: versionListHtml
 * @import core: esc
 * @import i18n: tr, trApi
 */
import { esc } from "./01-core.esm.js";
const { tr, trApi } = MLD.i18n;export function versionListHtml(d, q2, al) {
  const src = d || {};
  // 后端在专辑已不在曲库时会返回 versions=null；直接读 .length 会抛
  // “Cannot read properties of null (reading 'length')”，这里统一兜成空数组。
  const versions = Array.isArray(src.versions) ? src.versions : [];
  const artistAlbums = Array.isArray(src.artist_albums) ? src.artist_albums : [];
  const localCount = Number(src.local_count || 0);
  const cur = src.current && src.current.name || "";

  let html = "";
  if (src.error) html += `<div class="empty">${esc(trApi(src))}</div>`;
  if (!versions.length) {
    html += `<div class="empty">${tr("没找到名字对得上的专辑，上面可以手动改名字再查一次；也可以不走专辑匹配，直接按这张专辑的曲目逐首查询并下载歌词。")}
      <div style="margin-top:10px"><button class="btn small primary" id="vTrackFallback">${tr("按单曲逐首匹配歌词")}</button></div></div>`;
  }
  html += versions.map((v, i) => {
    const hitLine = v.has_detail
      ? tr("本地命中 {hits}/{local} 首 · 平台共 {total} 首", { hits: v.title_hits, local: localCount, total: v.tracks_total })
      : tr("平台未提供曲目列表（仅按名字与曲目数估算，平台 {total} 首）", { total: v.tracks_total });
    const diff = (v.songs_only_local || []).length
      ? `<div class="hint">${tr("本地多出（平台这张没有）：{names}", { names: esc(v.songs_only_local.join("、")) })}</div>` : "";
    const miss = (v.songs_only_remote || []).length
      ? `<div class="hint muted">${tr("平台多出（本地缺）：{names}", { names: esc(v.songs_only_remote.join("、")) })}</div>` : "";
    const isCur = cur && cur === v.name;
    return `<div class="cand ${i === 0 ? "rec" : ""}">
      <div class="cand-head">
        <span class="src">${esc((v.sources && v.sources.length > 1 ? v.sources : [v.source]).join(" + "))}</span>
        ${i === 0 ? `<span class="rec-tag">${tr("推荐")}</span>` : ""}
        ${v.match_by === "tracks" ? `<span class="tag ok">${tr("按曲目表识别")}</span>` : ""}
        ${isCur ? `<span class="tag ok">${tr("当前")}</span>` : ""}
        <h4>${esc(v.name)}</h4>
        <span class="muted">${esc(v.artist)}${v.year ? " · " + v.year : ""}</span>
        <span class="score">${tr("匹配 {score} · 曲目 {n}", { score: `<b>${v.score}</b>`, n: v.tracks_total })}</span>
      </div>
      <div class="reasons"><span class="reason">${esc(hitLine)}</span></div>
      ${diff}${miss}
      <div class="preview">${esc((v.songs_sample || []).join(" / "))}</div>
      <div class="cand-foot">
        <button class="btn small primary" data-pick="${i}">${isCur ? tr("仍用这张") : (q2 && q2.matchOnly ? tr("用这张匹配") : tr("选这张并预览"))}</button>
      </div>
    </div>`;
  }).join("");
  const others = artistAlbums.filter(a => !versions.some(
    v => String(v.id) === String(a.id) && v.source === a.source));
  if (others.length) {
    html += `<h4 class="modal-sec">${tr("该歌手的其它专辑（点「指定」直接拿来匹配本专辑）")}</h4>`
      + others.map((a, i) => `<div class="cand compact">
          <div class="cand-head"><span class="src">${esc(a.source)}</span>
            <h4>${esc(a.name)}</h4>
            <span class="muted">${esc(a.artist || "")}${a.year ? " · " + a.year : ""}${a.size ? tr(" · {n} 首", { n: a.size }) : ""}</span>
          </div>
          <div class="cand-foot"><button class="btn small ghost" data-manual="${i}">${tr("指定")}</button></div>
        </div>`).join("");
  }
  html += `<div class="hint">${tr("同一张专辑的白金版/豪华版/再版曲目数不同，按上面「本地命中」挑最贴合的即可。")}${q2 && q2.matchOnly ? tr("选定后只记住平台专辑和曲目表，不下载歌词；需要歌词再点「预览补缺 / 整张预览」。") : tr("选定后进入下载预览，确认后才写盘。")}</div>`;
  return { html, versions, others, al };
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { versionListHtml });
