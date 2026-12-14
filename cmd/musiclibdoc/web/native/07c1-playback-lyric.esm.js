/* 原生 ES module 构建产物（源：web-src/07c1-playback-lyric.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./08-jobs.esm.js";

/*
 * @export ui: lyricHtml, lyricRowsHtml, offsetToolsHtml
 * @import core: esc
 * @import i18n: tr, trId
 * @import jobs: fmtTimeCS, offsetLabel
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr, trId } = MLD.i18n;import { esc } from "./01-core.esm.js";
import { fmtTimeCS, offsetLabel } from "./08-jobs.esm.js";

/* 一句歌词可能带译文（后端把同一时间轴的中文/英文合并成一条，用 \n 分隔）
   inter：主句 + 译文小字两行；merge：拼成一行；std：不合并，原样一句一行 */
export function lyricHtml(text, mode) {
  const parts = String(text || "♪").split("\n").map(s => s.trim()).filter(Boolean);
  if (!parts.length) return "♪";
  if (mode === "merge") return esc(parts.join(" / "));
  if (mode === "std") return esc(parts.join(" "));
  return esc(parts[0]) + parts.slice(1).map(s => `<span class="lxt">${esc(s)}</span>`).join("");
}

/* 偏移工具条：只在有带时间轴歌词时出现；保存按钮初始禁用，
   实际可用状态由 07c 的 applyOffset 负责刷新。 */
export function offsetToolsHtml(savedOffset) {
  return '<div class="offset-tools">' +
    "<span>" + tr("整体偏移") + "</span>" +
    '<button class="mini" data-offset="-500">' + tr("-0.5 秒") + "</button>" +
    '<button class="mini" data-offset="-100">' + tr("-0.1 秒") + "</button>" +
    '<output id="plOffsetValue">' + offsetLabel(savedOffset) + "</output>" +
    '<button class="mini" data-offset="100">' + tr("+0.1 秒") + "</button>" +
    '<button class="mini" data-offset="500">' + tr("+0.5 秒") + "</button>" +
    '<button class="mini" id="plOffsetReset">' + tr("归零") + "</button>" +
    '<span style="flex:1"></span>' +
    '<button class="mini primary" id="plOffsetSave" disabled>' + tr("保存偏移") + "</button>" +
    '<span class="offset-hint" id="plOffsetLimit"></span>' +
    '<span class="offset-hint">' + trId("ui.playback.offset.hint", "正数让歌词更晚，负数让歌词更早；保存后偏移直接写入时间戳并清零，不支持 [offset:] 的播放器也能正确显示。") + "</span>" +
  "</div>";
}

/* 歌词行：每行带 data-i / data-t，供点击跳转与 timeupdate 逐句高亮使用。 */
export function lyricRowsHtml(lines, mode) {
  return lines.map((l, i) =>
    '<div class="lyric-line" data-i="' + i + '" data-t="' + l.t + '">' +
      '<span class="lt">' + esc(fmtTimeCS(l.t)) + '</span><span class="lx">' + lyricHtml(l.text, mode) + "</span>" +
    "</div>").join("");
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.ui = MLD.ui || {};
Object.assign(MLD.ui, { lyricHtml, lyricRowsHtml, offsetToolsHtml });
