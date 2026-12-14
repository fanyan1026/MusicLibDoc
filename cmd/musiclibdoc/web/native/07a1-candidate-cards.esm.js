/* 原生 ES module 构建产物（源：web-src/07a1-candidate-cards.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";

/*
 * @export ui: candidateCardsHtml, candidateSearchBar
 * @import core: esc
 * @import i18n: tr
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { esc } from "./01-core.esm.js";
const { tr } = MLD.i18n;// 候选弹窗的手动查询条：检索失败时也要保留，否则只能关掉弹窗从头再来。
export function candidateSearchBar(t, q2, hint) {
  const text = hint || tr("歌名/标签不对？手动写个名字再搜一次（留空 = 用本地标签，回车即查）。");
  return `<div class="vsearch">
    <div class="hint">${esc(text)}</div>
    <div class="vsearch-row">
      <label class="vfield"><span class="vlabel">${tr("歌曲名")}</span><input id="mCName" type="text" placeholder="${tr("歌名，如 海阔天空")}" value="${esc((q2 && q2.title) || (t && t.title) || "")}"></label>
      <label class="vfield"><span class="vlabel">${tr("歌手")}</span><input id="mCArtist" type="text" placeholder="${tr("歌手，如 BEYOND")}" value="${esc((q2 && q2.artist) || (t && t.artist) || "")}"></label>
      <label class="vfield"><span class="vlabel">${tr("专辑名")}</span><input id="mCAlbum" type="text" placeholder="${tr("专辑（可空）")}" value="${esc((q2 && q2.album) || (t && t.album) || "")}"></label>
      <button class="btn small primary" id="mCGo">${tr("手动查询")}</button>
    </div>
  </div>`;
}

/* 候选卡片列表：来源、推荐标记、综合分/元数据分、命中原因与前 12 行预览。
 * 按钮不带行为，展开/纯音乐/使用 的分派由 07a 绑定。 */
export function candidateCardsHtml(list) {
  return list.map((c, i) => `
      <div class="cand ${c.recommended ? "rec" : ""}">
        <div class="cand-head">
          <span class="src">${esc(c.source)}</span>
          ${c.recommended ? '<span class="rec-tag">' + tr("推荐") + "</span>" : ""}
          <h4>${esc(c.title)}</h4>
          <span class="muted">${esc(c.artist)}${c.duration ? " · " + c.duration.toFixed(0) + "s" : ""}</span>
          <span class="score">${tr("综合 {score} / 元数据 {meta}", { score: "<b>" + c.final_score + "</b>", meta: c.metadata_score })}</span>
        </div>
        <div class="reasons">${(c.reasons || []).map(r => '<span class="reason">' + esc(r) + "</span>").join("")}</div>
        <div class="preview">${esc((c.preview || "").split("\n").slice(0, 12).join("\n"))}</div>
        <div class="cand-foot">
          <button class="btn small ghost" data-toggle="${i}">${tr("展开全文")}</button>
          <button class="btn small ghost" data-inst="${i}" title="${tr("这首歌没有真人声/平台只给了说明文字：标记纯音乐并写占位歌词，之后不再报缺歌词")}">${tr("这是纯音乐")}</button>
          <button class="btn small primary" data-use="${i}">${i === 0 ? tr("使用这份歌词") : tr("改用这份")}</button>
        </div>
      </div>`).join("");
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.ui = MLD.ui || {};
Object.assign(MLD.ui, { candidateCardsHtml, candidateSearchBar });
