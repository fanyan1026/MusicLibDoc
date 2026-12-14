/* 原生 ES module 构建产物（源：web-src/06b0-download-row.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";

/*
 * @export actions: compareLyricLinesHTML, pvTrackMeta, pvTrackPickable
 * @import core: esc
 * @import i18n: tr
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { esc } from "./01-core.esm.js";
const { tr } = MLD.i18n;/* 下载预览的行级渲染：歌词逐行对比、候选动作标签。 */
export function compareLyricLinesHTML(text, opts) {
  const q = opts || {};
  const raw = String(text || "").split(/\r?\n/).filter(s => s.trim() !== "");
  const timed = raw.some(s => /^\[\d{1,3}:\d{2}/.test(s.trim()));
  const rows = raw.map((line, i) => {
    line = line.trim();
    let time = "";
    let body = line;
    const m = line.match(/^\[(\d{1,3}):(\d{2})(?:[.:](\d{1,3}))?\](.*)$/);
    if (m) {
      const frac = (m[3] || "00").padEnd(3, "0").slice(0, 3);
      time = `${String(m[1]).padStart(2, "0")}:${m[2]}.${frac}`;
      body = m[4].trim();
    }
    if (!timed) time = `#${String(i + 1).padStart(2, "0")}`;
    return `<div class="compare-line"><span class="cl-time${timed ? "" : " no"}">${esc(time)}</span><span class="cl-text">${esc(body)}</span></div>`;
  }).join("");
  return `<div class="compare-lines">${rows || `<div class="compare-line"><span class="cl-text">${esc(q.empty || tr("没有内容"))}</span></div>`}</div>`;
}

export function pvTrackMeta(it) {
  const a = it.action || "";
  if (a === "download") return { label: tr("缺歌词"), cls: "ok" };
  if (a === "cover") {
    if (it.diff && it.diff.upgrade) return { label: tr("补时间轴"), cls: "warn" };
    return { label: tr("差异大"), cls: "bad" };
  }
  if (a === "skip") return { label: tr("差异小"), cls: "skip" };
  if (a === "locked") return { label: tr("锁定"), cls: "locked" };
  if (a === "no_candidate") return { label: tr("无候选"), cls: "none" };
  if (a === "no_slot") return { label: tr("无槽位"), cls: "none" };
  if (a === "instrumental") return { label: tr("纯音乐"), cls: "none" };
  return { label: a || tr("未知"), cls: "none" };
}

export function pvTrackPickable(it) {
  return ["download", "cover", "skip"].includes(it.action);
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { compareLyricLinesHTML, pvTrackMeta, pvTrackPickable });
