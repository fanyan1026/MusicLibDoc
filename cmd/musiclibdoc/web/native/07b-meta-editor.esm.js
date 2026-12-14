/* 原生 ES module 构建产物（源：web-src/07b-meta-editor.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02-library.esm.js";
import "./07-modal.esm.js";
import "./07b1-lyric-editor.esm.js";
import "./07b2-cover-picker.esm.js";
import "./07b3-meta-cover.esm.js";

/*
 * @export ui: openAlbumTagPreview, openMetaEditor, openTrackMetaEditor, previewTrack
 * @import core: api, esc, toast
 * @import dom: $
 * @import i18n: apiErrTexts, tr
 * @import library: loadLibrary

 * @import ui: cssAttr, hideModal, metaCoverBlock, openEditor, showModal, wireMetaCover
 * @import cmd: run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { apiErrTexts, tr } = MLD.i18n;import { $, api, esc, toast } from "./01-core.esm.js";
import { loadLibrary } from "./02-library.esm.js";
import { hideModal, showModal } from "./07-modal.esm.js";
import { openEditor } from "./07b1-lyric-editor.esm.js";
import { cssAttr } from "./07b2-cover-picker.esm.js";
import { metaCoverBlock, wireMetaCover } from "./07b3-meta-cover.esm.js";

const S = MLD.state;

export async function previewTrack(trackId) {
  try {
    const d = await api("/api/preview?track_id=" + encodeURIComponent(trackId));
    showModal(tr("歌词预览"), d.track.name, `<div class="hint">${tr("编码：{enc}{convert}", { enc: esc(d.lrc_info.encoding || tr("无歌词")), convert: d.lrc_info.needs_convert ? tr("（建议转 UTF-8）") : "" })}</div>
      <div class="preview" style="max-height:52vh">${esc(d.lrc || tr("（无歌词文件）"))}</div>
      ${S.viewer ? "" : `<div class="cand-foot"><button class="primary" id="pvEdit">${tr("编辑歌词")}</button></div>`}`);
    const editBtn = $("#pvEdit");
    if (editBtn) editBtn.addEventListener("click", () => openEditor(trackId));
  } catch (e) { toast(e.message, "err"); }
}

/* 标签编辑：只按每一首歌改，不提供“整张专辑一起改” */
export function openTrackMetaEditor(t, preview) {
  if (!t || !t.id) return toast(tr("曲目不存在"), "err");
  const al = (S.lib.albums || []).find(a => a.id === t.album_id ||
    (a.tracks || []).some(x => x.id === t.id)) || {};
  openMetaEditor([t], {
    albumId: al.id || t.album_id,
    sub: t.name || t.title || "",
    preview: preview || null,
  });
}

export function openAlbumTagPreview(al, preview) {
  openMetaEditor(al.tracks || [], {
    albumId: al.id,
    sub: al.dir || al.name || "",
    preview: preview || null,
  });
}

export function openMetaEditor(tracks, opts) {
  const pv = opts.preview || {};
  const pvTracks = {};
  (pv.tracks || []).forEach(x => { pvTracks[x.id] = x; });
  const pAlbum = pv.album || {};
  const rows = tracks.map((t, i) => {
    const p = pvTracks[t.id] || {};
    return `
    <div class="meta-row">
      <span class="meta-idx">${i + 1}</span>
      <input class="me-title" data-tid="${esc(t.id)}" value="${esc(t.title || t.name || "")}" placeholder="${esc(p.suggest_title || tr("标题"))}">
      <input class="me-artist" data-tid="${esc(t.id)}" value="${esc(t.artist || "")}" placeholder="${tr("演唱者，可写 A / B")}">
      <input class="me-album" data-tid="${esc(t.id)}" value="${esc(pAlbum.name || t.album || t.album_name || "")}" placeholder="${tr("专辑名")}">
      <input class="me-album-artist" data-tid="${esc(t.id)}" value="${esc(pAlbum.artist || t.album_artist_tag || "")}" placeholder="${tr("专辑艺人")}">
      <input class="me-track" data-tid="${esc(t.id)}" value="${esc(p.suggest_no || t.track_no || "")}" placeholder="${tr("轨号")}">
    </div>`;
  }).join("");
  const summary = pv.matched
    ? tr("刮削结果：平台专辑「{album}」 / 艺人「{artist}」", { album: esc(pv.album && pv.album.name || ""), artist: esc(pv.album && pv.album.artist || "") })
    : tr("当前专辑还没有匹配平台专辑，下面是本地现有标签");
  const oneTrack = tracks.length === 1 ? tracks[0] : null;
  // 封面块与其交互在 07b3 里，加载晚于本段，运行时取用。
  const coverBlock = metaCoverBlock(oneTrack);
  // sub 由 showModal 用 textContent 写入，这里不能再 esc，否则 & ' 会显示成实体。
  showModal(tracks.length === 1 ? tr("编辑歌曲标签") : tr("确认刮削结果"), opts.sub || "", `
    <div class="ed-meta">
      <span>${summary}</span>
      <span>${tr("每首单独写入，不会整张专辑一起覆盖")}</span>
      <span>${tr("写入前留底、写后校验，不通过自动还原")}</span>
    </div>
    <p class="hint" style="margin:0 0 8px">${tr("只改这一首的标签和封面；专辑名/专辑艺人留空则保持原值。平台建议的曲名会显示在输入框的提示里，不会自动覆盖本地标题。")}</p>
    ${coverBlock}
    <div class="meta-head"><span>#</span><span>${tr("标题")}</span><span>${tr("演唱者")}</span><span>${tr("专辑名")}</span><span>${tr("专辑艺人")}</span><span>${tr("轨号")}</span></div>
    <div class="meta-tracks">${rows}</div>
    <div class="ed-foot">
      <span class="muted">${tr("只写有变化的字段，未改的曲目不会重写")}</span>
      <span style="flex:1"></span>
      <button class="ghost" id="meCancel">${tr("取消")}</button>
      <button class="primary" id="meSave">${tr("写入标签")}</button>
    </div>`);
  const getCover = wireMetaCover(oneTrack);
  $("#meCancel").addEventListener("click", hideModal);
  $("#meSave").addEventListener("click", async () => {
    const payload = {
      album_id: opts.albumId,
      tracks: tracks.map(t => {
        const titleEl = $(`.me-title[data-tid="${cssAttr(t.id)}"]`);
        if (!titleEl) return null;
        return {
          id: t.id,
          title: titleEl.value.trim(),
          artist: $(`.me-artist[data-tid="${cssAttr(t.id)}"]`).value.trim(),
          album: $(`.me-album[data-tid="${cssAttr(t.id)}"]`).value.trim(),
          album_artist: $(`.me-album-artist[data-tid="${cssAttr(t.id)}"]`).value.trim(),
          track_no: $(`.me-track[data-tid="${cssAttr(t.id)}"]`).value.trim(),
          ...(oneTrack && t.id === oneTrack.id && getCover() ? { cover_data: getCover() } : {}),
        };
      }).filter(Boolean),
    };
    const btn = $("#meSave");
    btn.disabled = true;
    btn.textContent = tr("写入中…");
    try {
      const r = await api("/api/album/meta/edit", { method: "POST", body: JSON.stringify(payload) });
      hideModal();
      await loadLibrary();
      MLD.cmd.run("tree.renderTree");
      MLD.cmd.run("main.render");
      const failed = (r.failed || []);
      toast(tr("已写入 {ok} 首{failed}", {
        ok: r.changed || 0,
        failed: failed.length ? tr("，{n} 首失败", { n: failed.length }) : "",
      }), failed.length ? "err" : "ok");
      if (failed.length) {
        MLD.cmd.run("ui.confirmDo", tr("部分曲目写入失败"), apiErrTexts(r, failed.length).map(x => `<div>${esc(x)}</div>`).join(""), tr("知道了"), () => {});
      }
    } catch (e) {
      btn.disabled = false;
      btn.textContent = tr("写入标签");
      toast(tr("写入失败：{error}", { error: e.message }), "err");
    }
  });
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.ui = MLD.ui || {};
Object.assign(MLD.ui, { openAlbumTagPreview, openMetaEditor, openTrackMetaEditor, previewTrack });
