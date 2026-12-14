/* 原生 ES module 构建产物（源：web-src/06e3-version-picker.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./06a-actions-core.esm.js";
import "./06c-actions-album.esm.js";
import "./06e1-version-search.esm.js";
import "./06e3-version-list.esm.js";
import "./06e4-version-pick.esm.js";
import "./07-modal.esm.js";

/*
 * @export actions: openVersions
 * @import actions: bindVersionSearch, fallbackAlbumTracks, pickAlbumVersion, runQueryJob, versionListHtml, versionSearchHtml
 * @import core: api, esc
 * @import dom: $, $$
 * @import i18n: tr
 * @import ui: hideModal, isCurrentModalRequest, showModal
 * @import cmd: on
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $, $$, api, esc } from "./01-core.esm.js";
import { runQueryJob } from "./06a-actions-core.esm.js";
import { fallbackAlbumTracks } from "./06c-actions-album.esm.js";
import { bindVersionSearch, versionSearchHtml } from "./06e1-version-search.esm.js";
import { versionListHtml } from "./06e3-version-list.esm.js";
import { pickAlbumVersion } from "./06e4-version-pick.esm.js";
import { hideModal, isCurrentModalRequest, showModal } from "./07-modal.esm.js";

const S = MLD.state;
/* 专辑版本候选查询与选版流程；候选列表模板在 06e3-version-list（加载早于本段）。
 * 06e3 排在该段之前，用段首解构安全。 */

export async function openVersions(albumId, opts) {
  const al = (S.lib.albums || []).find(a => a.id === albumId) || {};
  const q2 = opts || {};
  const sub = tr("本地 {n} 首 · 文件夹「{dir}」 · {mode}", {
    n: al.stats ? al.stats.tracks : "", dir: al.dir_name || "",
    mode: q2.matchOnly ? tr("选定后只建立平台映射") : tr("先选平台专辑（元数据），再进入歌词预览"),
  });
  const request = showModal(q2.matchOnly ? tr("手动匹配专辑") : tr("选择平台专辑并下载歌词"), sub,
            `<div class="empty"><span class="spin"></span>${tr("正在查平台上的各个版本并比对曲目…")}</div>`);
  const qs = ["album_id=" + encodeURIComponent(albumId)];
  if (q2.album_name) qs.push("album_name=" + encodeURIComponent(q2.album_name));
  if (q2.artist) qs.push("artist=" + encodeURIComponent(q2.artist));
  if (q2.platforms) qs.push("platforms=" + encodeURIComponent(q2.platforms));
  try {
    // 专辑版本查询改为后台任务，避免网关 504；结果从 job.summary 取回。
    const d = (await runQueryJob(api("/api/album/versions?" + qs.join("&")), tr("查询专辑版本"), request)) || {};
    if (!isCurrentModalRequest(request)) return;
    const searchBar = versionSearchHtml({
      name: q2.album_name || (d && (d.query || d.hint)) || al.name || "",
      artist: q2.artist || (d && d.artist) || al.artist || "",
      platforms: q2.platforms || "all",
    });
    if (d.__error__) {
      $("#modalBody").innerHTML = searchBar + `<div class="empty">${tr("版本查询失败：{error}", { error: esc(d.__error__) })}</div>`;
      bindVersionSearch(albumId, q2);
      return;
    }
    const { html: listHtml, versions, others } = versionListHtml(d, q2, al);
    $("#modalBody").innerHTML = searchBar + listHtml;
    bindVersionSearch(albumId, q2);
    const fbBtn = $("#vTrackFallback");
    if (fbBtn) fbBtn.addEventListener("click", () => {
      hideModal();
      fallbackAlbumTracks([albumId]);
    });
    $$("#modalBody [data-pick]").forEach(b => b.addEventListener("click", () =>
      pickAlbumVersion(albumId, versions[Number(b.getAttribute("data-pick"))] || {}, q2, request)));
    $$("#modalBody [data-manual]").forEach(b => b.addEventListener("click", () => {
      const a = others[Number(b.getAttribute("data-manual"))];
      pickAlbumVersion(albumId, { name: a.name, artist: a.artist, year: a.year, source: a.source,
                    id: a.id, tracks_total: a.size || 0, score: 0, title_rate: 0 }, q2, request);
    }));
  } catch (e) {
    if (!isCurrentModalRequest(request)) return;
    $("#modalBody").innerHTML = versionSearchHtml({
      name: q2.album_name || al.name || "",
      artist: q2.artist || al.artist || "",
      platforms: q2.platforms || "all",
    }) + `<div class="empty">${tr("版本查询失败：{error}", { error: esc(e.message) })}</div>`;
    bindVersionSearch(albumId, q2);
  }
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.actions。 */

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("actions.openVersions", openVersions);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { openVersions });
