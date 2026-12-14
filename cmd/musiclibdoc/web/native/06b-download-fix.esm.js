/* 原生 ES module 构建产物（源：web-src/06b-download-fix.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./01b-platforms.esm.js";
import "./06a-actions-core.esm.js";
import "./06b1-download-preview.esm.js";
import "./07-modal.esm.js";

/*
 * @export actions: albumById, albumIsMatched, albumPlatformLabel, applyLiveAlbumMatch, applyLiveResolveItems, autoMatchAlbum, downloadAlbumFlow, previewAlbumDownload, renderMainKeepScroll, showPreviewError
 * @import actions: renderDownloadPreview, runQueryJob
 * @import core: api, esc, toast
 * @import dom: $
 * @import i18n: tr
 * @import platforms: platLabel
 * @import ui: isCurrentModalRequest, showModal
 * @import cmd: run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { platLabel } from "./01b-platforms.esm.js";
import { $, api, esc, toast } from "./01-core.esm.js";
import { runQueryJob } from "./06a-actions-core.esm.js";
import { renderDownloadPreview } from "./06b1-download-preview.esm.js";
import { isCurrentModalRequest, showModal } from "./07-modal.esm.js";

const S = MLD.state;

export function albumById(id) {
  return (S.lib.albums || []).find(a => a.id === id) || null;
}

export function albumIsMatched(al) {
  if (!al) return false;
  const st = al.state || "";
  return st === "auto" || st === "auto_version";
}

export function albumPlatformLabel(al) {
  const s = (al && (al.name_source || al.source)) || "";
  // 标签来自后端注册表（netease / qq / kuwo…），这里不再抄一份平台名。
  return (s && platLabel(s)) || tr("平台");
}

// 自动匹配专辑是长任务：后端每到一张专辑就往任务快照里追加 live_items，
// 这里把命中的专辑就地补到本地曲库并重绘当前列表。全程不弹 toast，
// 也不整库重新拉取，避免打断滚动、勾选和正在编辑的输入。
export function applyLiveAlbumMatch(it) {
  const al = albumById(it && it.album_id);
  if (!al) return false;
  if (it.name) al.name = it.name;
  al.state = it.state || "auto";
  al.suggest = "";
  al.name_source = it.source || "";
  al.platform_id = it.platform_id || "";
  al.manual = !!it.manual;
  al.ambiguous = !!it.ambiguous;
  al.year = Number(it.year) || 0;
  al.tracks_total = Number(it.tracks_total) || 0;
  al.songs_total = Number(it.songs_total) || 0;
  al.version_count = Number(it.version_count) || 0;
  al.version_diff = Number(it.version_diff) || 0;
  return true;
}

export function applyLiveResolveItems(j, w) {
  if (!j || !Array.isArray(j.live_items) || !j.live_items.length) return false;
  let changed = false;
  j.live_items.forEach(it => {
    const id = it && it.album_id;
    if (!id || w.liveSeen.has(id)) return;
    w.liveSeen.add(id);
    if (applyLiveAlbumMatch(it)) changed = true;
  });
  return changed;
}

export function renderMainKeepScroll() {
  const view = $("#mainView");
  const top = view ? view.scrollTop : 0;
  MLD.cmd.run("main.render");
  if (view) view.scrollTop = top;
}

export function autoMatchAlbum(al) {
  if (!al) return toast(tr("专辑不在当前曲库"), "err");
  if (albumIsMatched(al)) {
    return toast(tr("已匹配{platform} · {name}{songs}", {
      platform: albumPlatformLabel(al), name: al.name || "",
      songs: al.songs_total ? tr(" · 平台 {n} 首", { n: al.songs_total }) : "",
    }));
  }
  MLD.cmd.run("actions.resolveAlbums", [al.id], true);
}

export function downloadAlbumFlow(albumId, opts) {
  const q = opts || {};
  const al = albumById(albumId);
  if (!al) return toast(tr("专辑不在当前曲库"), "err");
  // 未匹配：直接进版本列表，选完后直接进下载对比，不再多弹一层确认。
  if (!albumIsMatched(al)) return MLD.cmd.run("actions.openVersions", albumId, {});
  return previewAlbumDownload(albumId, q);
}

// 预览失败不能只剩一句错误：保留重试和改选版本，用户不用关掉弹窗重走一遍。
export function showPreviewError(title, albumId, q, msg) {
  showModal(title, tr("预览失败"), `<div class="empty">${esc(msg)}</div>
    <div class="cand-foot">
      <button class="btn small primary" id="pvRetry">${tr("重试预览")}</button>
      <button class="btn small ghost" id="pvVersions">${tr("改选专辑版本")}</button>
    </div>`);
  const retry = $("#pvRetry");
  if (retry) retry.addEventListener("click", () => previewAlbumDownload(albumId, q));
  const vers = $("#pvVersions");
  if (vers) vers.addEventListener("click", () => MLD.cmd.run("actions.openVersions", albumId, {}));
}

export async function previewAlbumDownload(albumId, opts) {
  const q = opts || {};
  const title = q.forceAll ? tr("重新下载整张专辑歌词") : tr("下载整张专辑歌词");
  const request = showModal(title, tr("正在比对本地歌词和平台候选…"),
            `<div class="empty"><span class="spin"></span>${tr("检索平台歌词，逐首生成差异，不会写盘…")}</div>`);
  try {
    // 整张预览改为后台任务，避免网关 504；结果从 job.summary 取回。
    const d = await runQueryJob(api("/api/album/download/preview", {
      method: "POST",
      body: JSON.stringify({ album_id: albumId, force_all: !!q.forceAll }),
    }), tr("生成整张专辑预览"), request);
    if (!isCurrentModalRequest(request)) return;
    if (d.__error__) {
      showPreviewError(title, albumId, q, d.__error__);
      return;
    }
    if (!d.matched) return MLD.cmd.run("actions.openVersions", albumId, {});
    renderDownloadPreview(d, q);
  } catch (e) {
    if (!isCurrentModalRequest(request)) return;
    showPreviewError(title, albumId, q, e.message);
  }
}

/* 专辑下载入口：匹配判定、直播结果回填、预览请求与失败重试。 */




/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { albumById, albumIsMatched, albumPlatformLabel, applyLiveAlbumMatch, applyLiveResolveItems, autoMatchAlbum, downloadAlbumFlow, previewAlbumDownload, renderMainKeepScroll, showPreviewError });
