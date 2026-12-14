/* 原生 ES module 构建产物（源：web-src/03a1-dir-tags-form.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";

/* 「快速修改标签」弹窗的表单模板：说明、曲目预览、三个文本字段、封面选择与底部按钮。
 * 纯模板，不绑事件；打开与提交流程在 03a-dir-tags（加载早于本段）。
 * @export tree: dirTagsFormHtml
 * @import core: esc
 * @import i18n: tr
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { esc } from "./01-core.esm.js";
const { tr } = MLD.i18n;export function dirTagsFormHtml(ctx) {
  const { folderName, guessArtist, tracks, writable, readonly, preview } = ctx;
  return `
    <div class="hint" style="font-size:13px;line-height:1.7;margin-bottom:10px">
      ${tr("已勾选 {n} 首（只改这些，不改整个文件夹），其中 {writable} 首格式支持写标签{readonlyPart}。统一写入专辑名、专辑艺人、演唱者标签，并可选统一修改专辑封面；不改每首歌的标题与音轨号。", {
        n: `<b>${tracks.length}</b>`,
        writable: `<b>${writable.length}</b>`,
        readonlyPart: readonly ? tr("，{n} 首会被跳过", { n: `<b>${readonly}</b>` }) : "",
      })}
    </div>
    <details class="hint" style="font-size:12px;margin-bottom:10px"><summary>${tr("查看将修改的曲目（{n} 首）", { n: tracks.length })}</summary><div style="max-height:160px;overflow:auto;margin-top:6px">${preview}</div></details>
    <label class="vfield" style="display:block;margin-bottom:10px"><span class="vlabel">${tr("专辑名（album）")}</span>
      <input id="dteAlbum" type="text" maxlength="200" style="width:100%" value="${esc(folderName)}"></label>
    <label class="vfield" style="display:block;margin-bottom:10px"><span class="vlabel">${tr("专辑艺人（album artist）")}</span>
      <input id="dteArtist" type="text" maxlength="200" style="width:100%" value="${esc(guessArtist)}" placeholder="${tr("留空则不改动这一项")}"></label>
    <label class="vfield" style="display:block;margin-bottom:10px"><span class="vlabel">${tr("演唱者（artist，逐首写入）")}</span>
      <input id="dtePerformer" type="text" maxlength="200" style="width:100%" value="" placeholder="${tr("留空则不改动这一项；填写后统一写入所有勾选曲目")}">
      <span class="hint muted" style="font-size:11px">${tr("目录里的曲目若没有专辑艺人标签，下次扫描会按演唱者重新投票专辑归属；同时填写「专辑艺人」可锁定分组。")}</span></label>
    <div class="vfield" style="display:block;margin-bottom:10px"><span class="vlabel">${tr("专辑封面（可选）")}</span>
      <div style="display:flex;align-items:center;gap:12px;margin-top:4px">
        <div id="dteCoverBox" style="width:72px;height:72px;border-radius:6px;border:1px solid var(--border,#d0d0d0);display:flex;align-items:center;justify-content:center;overflow:hidden;background:rgba(127,127,127,.08);flex:none">
          <span id="dteCoverEmpty" class="hint muted" style="font-size:11px;text-align:center">${tr("未选择")}</span>
          <img id="dteCoverImg" style="display:none;width:100%;height:100%;object-fit:cover">
        </div>
        <div style="display:flex;flex-direction:column;gap:6px">
          <div style="display:flex;gap:8px">
            <button type="button" class="btn small ghost" id="dteCoverPick">${tr("选择图片…")}</button>
            <button type="button" class="btn small ghost" id="dteCoverClear" style="display:none">${tr("清除")}</button>
          </div>
          <span class="hint muted" style="font-size:11px">${tr("留空则不动封面；选定后写入所有勾选曲目（jpg / png / webp，≤12MB）")}</span>
          <input id="dteCoverFile" type="file" accept="image/jpeg,image/png,image/webp" style="display:none">
        </div>
      </div></div>
    <div class="hint" style="font-size:12px;margin-top:10px">${tr("文本留空且未选封面则不写入。写入采用 staging + 校验，失败不破坏原文件；完成后会记录人工锁定，避免自动刮削再覆盖。")}</div>
    <div class="cand-foot" style="margin-top:14px">
      <button class="btn small ghost" data-dte="no">${tr("取消")}</button>
      <button class="btn small primary" data-dte="yes"${writable.length ? "" : " disabled"}>${tr("确认写入 {n} 首", { n: writable.length })}</button>
    </div>`;
}

/* 「快速修改标签」表单模板（纯模板）。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.tree = MLD.tree || {};
Object.assign(MLD.tree, { dirTagsFormHtml });
