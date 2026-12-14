/* 原生 ES module 构建产物（源：web-src/09b3a-org-tag-single.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./07-modal.esm.js";
import "./09b-organize.esm.js";

/*
 * @export organize: openOrgTagEditor
 * @import core: api, esc, toast
 * @import dom: $
 * @import i18n: tr
 * @import organize: previewOrganize
 * @import ui: hideModal, showModal
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $, api, esc, toast } from "./01-core.esm.js";
import { hideModal, showModal } from "./07-modal.esm.js";
import { previewOrganize } from "./09b-organize.esm.js";

const S = MLD.state;

/* 待整理目录里的文件还不在库里，走不了库内批量改标签；
 * 这里直接写源文件的标签，保存后自动重新预览，目标路径按新标签重算。 */
export function openOrgTagEditor(src) {
  const it = ((S.orgPreviewData && S.orgPreviewData.items) || []).find(x => x.src === src);
  if (!it) {
    toast(tr("这条预览已经过期，请重新预览后再改"), "warn");
    return;
  }
  const val = (x) => esc(x == null ? "" : String(x));
  const base = it.src.replace(/\\/g, "/").split("/").pop() || it.src;
  showModal(tr("修改标签"), base, `
    <div class="hint">${tr("只改这个文件的标签，不动它当前的位置；保存后会自动重新预览，目标路径按新标签重算。框里的值可能是自动推断出来的（文件名、目录名、专辑艺人），确认无误可直接采用。")}</div>
    <div class="tag-form">
      <label class="vfield wide"><span class="vlabel">${tr("标题")}</span><input id="orgTagTitle" type="text" value="${val(it.title)}"></label>
      <label class="vfield"><span class="vlabel">${tr("演唱者")}</span><input id="orgTagArtist" type="text" value="${val(it.artist)}"></label>
      <label class="vfield"><span class="vlabel">${tr("专辑艺人")}</span><input id="orgTagAlbumArtist" type="text" value="${val(it.album_artist || it.artist)}"></label>
      <label class="vfield wide"><span class="vlabel">${tr("专辑")}</span><input id="orgTagAlbum" type="text" value="${val(it.album)}"></label>
      <label class="vfield"><span class="vlabel">${tr("年份")}</span><input id="orgTagYear" type="text" placeholder="${tr("如 2004，留空清除")}" value="${val(it.year)}"></label>
      <label class="vfield"><span class="vlabel">${tr("音轨号")}</span><input id="orgTagTrack" type="text" placeholder="${tr("如 03，留空清除")}" value="${val(it.track)}"></label>
      <label class="vfield"><span class="vlabel">${tr("碟号")}</span><input id="orgTagDisc" type="text" placeholder="${tr("如 1，留空清除")}" value="${val(it.disc)}"></label>
    </div>`,
  `<button class="btn ghost" id="orgTagCancel">${tr("取消")}</button><button class="btn primary" id="orgTagSave">${tr("保存标签")}</button>`);
  $("#orgTagCancel").addEventListener("click", () => hideModal());
  $("#orgTagSave").addEventListener("click", async () => {
    const btn = $("#orgTagSave");
    btn.disabled = true;
    const body = {
      src: it.src,
      title: $("#orgTagTitle").value.trim(),
      artist: $("#orgTagArtist").value.trim(),
      album_artist: $("#orgTagAlbumArtist").value.trim(),
      album: $("#orgTagAlbum").value.trim(),
      year: $("#orgTagYear").value.trim(),
      track: $("#orgTagTrack").value.trim(),
      disc: $("#orgTagDisc").value.trim(),
    };
    try {
      await api("/api/organize/tags", { method: "POST", body: JSON.stringify(body) });
      hideModal();
      toast(tr("标签已保存，正在按新标签重新预览"));
      previewOrganize();
    } catch (e) {
      btn.disabled = false;
      toast(e.message || tr("保存标签失败"), "err");
    }
  });
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.organize = MLD.organize || {};
Object.assign(MLD.organize, { openOrgTagEditor });
