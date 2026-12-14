/* 原生 ES module 构建产物（源：web-src/07b3-meta-cover.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./07b2-cover-picker.esm.js";

/*
 * @export ui: metaCoverBlock, wireMetaCover
 * @import core: mediaUrl, toast
 * @import dom: $
 * @import i18n: tr
 * @import ui: pickImageAsJPEG
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $, mediaUrl, toast } from "./01-core.esm.js";
import { pickImageAsJPEG } from "./07b2-cover-picker.esm.js";

/* 单曲标签编辑里的封面块：只对「单首」出现，选图后压 JPEG 只嵌入这一首。
   HTML 生成与选择/恢复的绑定都在这里，保存时由 07b 取 pending 结果。 */
export function metaCoverBlock(oneTrack) {
  if (!oneTrack) return "";
  return `
    <div class="me-cover">
      <img id="meCoverImg" src="${mediaUrl("/api/track/cover?track_id=" + encodeURIComponent(oneTrack.id))}" alt="" onerror="this.classList.add('empty')">
      <div class="me-cover-side">
        <b>${tr("封面")}</b>
        <span class="hint">${tr("当前这首歌的封面。选图后会压成 JPEG，只嵌入这一首，不动同专辑其他曲目。")}</span>
        <div class="me-cover-actions">
          <button class="ghost" id="meCoverPick">${tr("选择图片")}</button>
          <button class="ghost" id="meCoverReset" disabled>${tr("恢复原封面")}</button>
          <span class="muted" id="meCoverState">${tr("未更换")}</span>
        </div>
      </div>
    </div>`;
}

/* 绑定封面交互，返回一个读取器：保存时调用拿到 base64，未更换则为 null。 */
export function wireMetaCover(oneTrack) {
  let pendingCover = null;
  if (!oneTrack) return () => null;
  const coverImg = $("#meCoverImg");
  const coverState = $("#meCoverState");
  const coverReset = $("#meCoverReset");
  const originalCover = coverImg.getAttribute("src");
  $("#meCoverPick").addEventListener("click", async () => {
    try {
      const data = await pickImageAsJPEG();
      if (!data) return;
      pendingCover = data;
      coverImg.src = data;
      coverImg.classList.remove("empty");
      coverState.textContent = tr("已选择新封面，写入后生效");
      coverReset.disabled = false;
    } catch (e) {
      toast(tr("读取图片失败：{error}", { error: e.message }), "err");
    }
  });
  coverReset.addEventListener("click", () => {
    pendingCover = null;
    coverImg.src = originalCover;
    coverImg.classList.remove("empty");
    coverState.textContent = tr("未更换");
    coverReset.disabled = true;
  });
  return () => pendingCover;
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.ui = MLD.ui || {};
Object.assign(MLD.ui, { metaCoverBlock, wireMetaCover });
