/* 原生 ES module 构建产物（源：web-src/09c3-intake-tags.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./07-modal.esm.js";
import "./09c0-intake-model.esm.js";
import "./09c2-intake-actions.esm.js";

/*
 * @export intake: openIntakeTagEditor
 * @import core: api, esc, toast
 * @import dom: $
 * @import i18n: tr
 * @import cmd: run
 * @import intake: intakeTitleOf, triggerIntakeScan
 * @import ui: hideModal, showModal
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $, api, esc, toast } from "./01-core.esm.js";
import { hideModal, showModal } from "./07-modal.esm.js";
import { intakeTitleOf } from "./09c0-intake-model.esm.js";
import { triggerIntakeScan } from "./09c2-intake-actions.esm.js";

// 保存成功后要重扫曲库；触发函数在动作分段里先加载。

export function openIntakeTagEditor(it) {
  const val = (x) => esc(x == null ? "" : String(x));
  showModal(tr("修改标签"), intakeTitleOf(it), `
    <div class="hint">${tr("直接写进这个音频文件的标签；保存后会自动重新扫描曲库。想换位置请用「保存新路径」，改标签不会移动文件。")}<b>${tr("留空或没改的字段不会写入")}</b>${tr("，所以不会误清掉文件里原有的年份、音轨号。框里的值来自曲库索引，可能与文件里的旧标签有出入，确认后再保存。")}</div>
    <div class="tag-form">
      <label class="vfield wide"><span class="vlabel">${tr("标题")}</span><input id="intakeTagTitle" type="text" value="${val(it.tag_title || it.title)}"></label>
      <label class="vfield"><span class="vlabel">${tr("演唱者")}</span><input id="intakeTagArtist" type="text" value="${val(it.tag_artist || it.artist)}"></label>
      <label class="vfield"><span class="vlabel">${tr("专辑艺人")}</span><input id="intakeTagAlbumArtist" type="text" value="${val(it.album_artist_tag || it.artist)}"></label>
      <label class="vfield wide"><span class="vlabel">${tr("专辑")}</span><input id="intakeTagAlbum" type="text" value="${val(it.tag_album || it.album)}"></label>
      <label class="vfield"><span class="vlabel">${tr("音轨号")}</span><input id="intakeTagTrack" type="text" value="${val(it.track_no)}"></label>
      <label class="vfield"><span class="vlabel">${tr("碟号")}</span><input id="intakeTagDisc" type="text" value="${val(it.disc)}"></label>
    </div>`,
  `<button class="btn ghost" id="intakeTagCancel">${tr("取消")}</button><button class="btn primary" id="intakeTagSave">${tr("保存标签")}</button>`);
  $("#intakeTagCancel").addEventListener("click", () => hideModal());
  $("#intakeTagSave").addEventListener("click", async () => {
    const btn = $("#intakeTagSave");
    // 只发改过的非空字段：留空/没动的一律不传，避免把文件里原有标签（如年份、音轨号）清掉。
    const cur = {
      title: it.tag_title || it.title || "",
      artist: it.tag_artist || it.artist || "",
      album_artist: it.album_artist_tag || it.artist || "",
      album: it.tag_album || it.album || "",
      track: it.track_no || "",
      disc: it.disc || "",
    };
    const form = {
      title: $("#intakeTagTitle").value.trim(),
      artist: $("#intakeTagArtist").value.trim(),
      album_artist: $("#intakeTagAlbumArtist").value.trim(),
      album: $("#intakeTagAlbum").value.trim(),
      track: $("#intakeTagTrack").value.trim(),
      disc: $("#intakeTagDisc").value.trim(),
    };
    const body = { src: it.dst };
    for (const k of Object.keys(form)) {
      if (form[k] && form[k] !== cur[k]) body[k] = form[k];
    }
    if (Object.keys(body).length === 1) {
      toast(tr("没有改动，标签未写入"), "warn");
      return;
    }
    btn.disabled = true;
    try {
      await api("/api/organize/tags", { method: "POST", body: JSON.stringify(body) });
      hideModal();
      toast(tr("标签已保存，正在重新扫描曲库"));
      MLD.cmd.run("intake.loadQueue");
      triggerIntakeScan();
    } catch (e) {
      btn.disabled = false;
      toast(e.message || tr("保存标签失败"), "err");
    }
  });
}

/* 最近入库改标签：只写有变化的非空字段。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.intake = MLD.intake || {};
Object.assign(MLD.intake, { openIntakeTagEditor });
