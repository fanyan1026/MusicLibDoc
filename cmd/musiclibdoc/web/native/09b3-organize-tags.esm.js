/* 原生 ES module 构建产物（源：web-src/09b3-organize-tags.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./07-modal.esm.js";
import "./09b-organize.esm.js";
import "./09b4-organize-labels.esm.js";

/*
 * @export organize: openOrgAlbumTagEditor
 * @import core: api, esc, toast
 * @import dom: $
 * @import i18n: apiErrTexts, tr
 * @import organize: orgAlbumKey, previewOrganize
 * @import ui: hideModal, showModal
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { apiErrTexts, tr } = MLD.i18n;import { $, api, esc, toast } from "./01-core.esm.js";
import { hideModal, showModal } from "./07-modal.esm.js";
import { previewOrganize } from "./09b-organize.esm.js";
import { orgAlbumKey } from "./09b4-organize-labels.esm.js";

const S = MLD.state;
// 分组 key 在 09b4 里，加载晚于本段，运行时再取。
// 单行改标签在 09b3a 里，加载晚于本段，运行时再取。

/* 同一张专辑批量改公共标签：专辑名、专辑艺人、年份、碟号等一次写进整组。
 * 标题和音轨号是每首独立的，不在这里批量覆盖；需要时仍用行内「改标签」。
 * 留空的字段表示不改，避免把合辑里不同的演唱者强行统一。 */
export function openOrgAlbumTagEditor(key, label) {
  const all = ((S.orgPreviewData && S.orgPreviewData.items) || []).filter(it => orgAlbumKey(it) === key);
  if (!all.length) {
    toast(tr("这组预览已经过期，请重新预览后再改"), "warn");
    return;
  }
  const first = all[0] || {};
  const val = (x) => esc(x == null ? "" : String(x));
  let coverData = "";
  showModal(tr("批量修改标签"), tr("{label} · {n} 首", { label, n: all.length }), `
    <div class="hint">${tr("下面填了值的字段会写入这组全部 {n} 首；留空表示保持每首原样。同一张专辑的艺术家、专辑艺术家、专辑名和图片通常一致，可以在这里一次改好；标题和音轨号仍按每首保留。", { n: all.length })}</div>
    <div class="tag-form">
      <label class="vfield"><span class="vlabel">${tr("艺术家")}</span><input id="orgBatchArtist" type="text" placeholder="${val(first.artist)}"></label>
      <label class="vfield"><span class="vlabel">${tr("专辑艺术家")}</span><input id="orgBatchAlbumArtist" type="text" placeholder="${val(first.album_artist || first.artist)}"></label>
      <label class="vfield wide"><span class="vlabel">${tr("专辑名")}</span><input id="orgBatchAlbum" type="text" placeholder="${val(first.album)}"></label>
      <label class="vfield"><span class="vlabel">${tr("年份")}</span><input id="orgBatchYear" type="text" placeholder="${tr("如 {year}，留空不改", { year: val(first.year || 2024) })}"></label>
      <label class="vfield"><span class="vlabel">${tr("碟号")}</span><input id="orgBatchDisc" type="text" placeholder="${tr("如 {disc}，留空不改", { disc: val(first.disc || 1) })}"></label>
      <label class="vfield"><span class="vlabel">${tr("流派")}</span><input id="orgBatchGenre" type="text" placeholder="${tr("留空不改")}"></label>
      <label class="vfield wide"><span class="vlabel">${tr("专辑图片")}</span><input id="orgBatchCover" type="file" accept="image/*"><span id="orgBatchCoverName" class="hint" style="font-size:12px"></span></label>
    </div>
    <img id="orgBatchCoverPreview" alt="${tr("新封面预览")}" style="display:none;max-width:140px;max-height:140px;margin-top:8px;border-radius:6px">
    <div class="hint" style="margin-top:8px">${tr("保存后会直接改写这些源文件的标签和封面，然后自动重新预览；目标路径按新标签重算。不选封面就保持每首原封面。")}</div>`,
  `<button class="btn ghost" id="orgBatchTagCancel">${tr("取消")}</button><button class="btn primary" id="orgBatchTagSave">${tr("保存到整组")}</button>`);
  $("#orgBatchTagCancel").addEventListener("click", () => hideModal());
  $("#orgBatchCover").addEventListener("change", () => {
    const f = $("#orgBatchCover").files[0];
    const p = $("#orgBatchCoverPreview");
    const name = $("#orgBatchCoverName");
    coverData = "";
    if (p) { p.style.display = "none"; p.removeAttribute("src"); }
    if (name) name.textContent = "";
    if (!f) return;
    if (!f.type || !f.type.startsWith("image/")) {
      toast(tr("请选择图片文件"), "warn");
      $("#orgBatchCover").value = "";
      return;
    }
    if (f.size > 12 * 1024 * 1024) {
      toast(tr("封面原图不能超过 12 MB"), "warn");
      $("#orgBatchCover").value = "";
      return;
    }
    const fr = new FileReader();
    fr.onload = () => {
      coverData = String(fr.result || "");
      if (p) { p.src = coverData; p.style.display = "block"; }
      if (name) name.textContent = f.name;
    };
    fr.onerror = () => toast(tr("读取封面图片失败"), "err");
    fr.readAsDataURL(f);
  });
  $("#orgBatchTagSave").addEventListener("click", async () => {
    const btn = $("#orgBatchTagSave");
    const fields = {
      artist: $("#orgBatchArtist").value.trim(),
      album_artist: $("#orgBatchAlbumArtist").value.trim(),
      album: $("#orgBatchAlbum").value.trim(),
      year: $("#orgBatchYear").value.trim(),
      disc: $("#orgBatchDisc").value.trim(),
      genre: $("#orgBatchGenre").value.trim(),
    };
    const body = { srcs: all.map(it => it.src) };
    let n = 0;
    for (const [k, v] of Object.entries(fields)) {
      if (v) { body[k] = v; n++; }
    }
    if (!n) {
      if (!coverData) {
        toast(tr("所有字段都是空的：至少填一项标签或选一张封面"), "warn");
        return;
      }
    }
    if (coverData) body.cover_data = coverData;
    btn.disabled = true;
    try {
      const d = await api("/api/organize/tags/batch", { method: "POST", body: JSON.stringify(body) });
      const updated = (d && d.updated) || 0;
      const failed = (d && d.failed) || 0;
      if (!updated) {
        const why = apiErrTexts(d, 3).join("；") || tr("没有文件写入成功");
        toast(tr("批量改标签失败：{why}", { why }), "err");
        btn.disabled = false;
        return;
      }
      hideModal();
      if (failed) toast(tr("已更新 {updated} 首，{failed} 首失败：{why}", {
        updated, failed, why: apiErrTexts(d, 2).join("；"),
      }), "warn");
      else toast(tr("已更新 {n} 首的标签/封面，正在按新标签重新预览", { n: updated }));
      previewOrganize();
    } catch (e) {
      btn.disabled = false;
      toast(e.message || tr("批量保存标签失败"), "err");
    }
  });
}

/* 待整理源文件改标签：整组批量写入（单行编辑见 09b3a）。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.organize = MLD.organize || {};
Object.assign(MLD.organize, { openOrgAlbumTagEditor });
