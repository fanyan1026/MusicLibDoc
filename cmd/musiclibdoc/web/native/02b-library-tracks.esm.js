/* 原生 ES module 构建产物（源：web-src/02b-library-tracks.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02a-library-stats.esm.js";
import "./05b-track-card.esm.js";
import "./06a-actions-core.esm.js";
import "./06a1-inline-lyrics.esm.js";
import "./06b2-download-fix-actions.esm.js";
import "./06d-actions-auto.esm.js";
import "./07a-candidates.esm.js";
import "./07b-meta-editor.esm.js";
import "./07b1-lyric-editor.esm.js";

/*
 * @export library: handleTrackTool, statRowHtml
 * @import actions: fixTrackCode, flagTrack, inlineExport, inlineWrite, renameAudioTrack, scrapeTrackTags, trackById
 * @import core: esc
 * @import detail: trackActionButtons

 * @import i18n: tr
 * @import library: hasInfoIssue
 * @import ui: openCandidates, openEditor, openTrackMetaEditor, previewTrack
 * @import cmd: run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { esc } from "./01-core.esm.js";
import { hasInfoIssue } from "./02a-library-stats.esm.js";
import { trackActionButtons } from "./05b-track-card.esm.js";
import { flagTrack, trackById } from "./06a-actions-core.esm.js";
import { inlineExport, inlineWrite } from "./06a1-inline-lyrics.esm.js";
import { fixTrackCode, renameAudioTrack } from "./06b2-download-fix-actions.esm.js";
import { scrapeTrackTags } from "./06d-actions-auto.esm.js";
import { openCandidates } from "./07a-candidates.esm.js";
import { openTrackMetaEditor, previewTrack } from "./07b-meta-editor.esm.js";
import { openEditor } from "./07b1-lyric-editor.esm.js";

const S = MLD.state;

export function statRowHtml(t, al, opts) {
  // 没归入专辑的曲目名做成普通文本：以前是 data-open="" 的空链接，点了没反应像坏链接。
  // 目录模式下也一律不可点（跳到专辑要切浏览模式，容易把用户甩出当前视图）。
  const linkable = !(opts && opts.link === false) && !!(al && al.id);
  const st = ({ bad: tr("严重问题"), warn: tr("警告"), ok: hasInfoIssue(t) ? tr("提醒") : tr("正常") })[t.status] || (t.status || "");
  const iss = (t.issues || []).filter((i, idx, arr) => {
    const key = (i.label || i.code || "");
    return arr.findIndex(x => (x.label || x.code || "") === key) === idx;
  });
  return `<div class="stat-row">
    <div class="sr-check"><input type="checkbox" data-tk="${esc(t.id)}" ${S.selTracks.has(t.id) ? "checked" : ""} aria-label="${tr("选择 {name}", { name: esc(t.name) })}"></div>
    <div class="sr-main">
      ${linkable ? `<a href="javascript:void(0)" data-open="${esc(al.id)}" class="sr-name">${esc(t.name)}</a>`
        : `<span class="sr-name">${esc(t.name)}</span>`}
      <div class="sr-sub">${t.duration ? Number(t.duration).toFixed(0) + "s · " : ""}${esc(t.title || "")}</div>
      <div class="sr-sub">${al ? esc(al.name) + " · " + esc(al.artist || "") : tr("未归入专辑")}${t.perfect ? ` · <span style="color:var(--lime)">${tr("已处理")}</span>` : ""}${t.instrumental ? tr(" · 纯音乐") : ""}${t.lyric_review ? ` · <span style="color:var(--amber)" title="${esc(t.lyric_review)}">${tr("待确认")}</span>` : ""}</div>
    </div>
    <div class="sr-mid">
      <span class="sr-status"><span class="status-dot ${esc(t.status)}"></span>${esc(st)}</span>
      <div class="sr-issues">${iss.length ? iss.map(i =>
        `<span class="issue sr-issue ${i.level === "high" ? "bad" : ""}" title="${esc(i.detail)}">${esc(i.label || i.code)}</span>`).join("") :
        '<span class="muted" style="font-size:12px">—</span>'}</div>
    </div>
    <div class="sr-tools" data-tools-for="${esc(t.id)}">${trackToolsHtml(t)}</div>
  </div>`;
}

function trackToolsHtml(t) {
  return trackActionButtons(t, "data-ttool", { showAlbum: true });
}

/* 曲目行的动作按钮分发：统计页和目录页共用一份。
   以前两处各写一遍 14 个分支，新增动作只改一处就会在另一个视图里静默失效。 */
export function handleTrackTool(act, id, el) {
  const t = S.tracks[id];
  if (act === "cand") return openCandidates(id);
  if (act === "fix") return fixTrackCode(id, el.getAttribute("data-code"));
  if (act === "renaudio") return renameAudioTrack(id);
  if (act === "inst") return flagTrack(id, "instrumental", !(t && t.manual && t.manual.instrumental));
  if (act === "perf") return flagTrack(id, "perfect", !(t && t.perfect));
  if (act === "tag") return scrapeTrackTags(id);
  if (act === "meta") return openTrackMetaEditor(t || trackById(id), null);
  if (act === "nb") return flagTrack(id, "notbilingual", true);
  if (act === "unnb") return flagTrack(id, "notbilingual", false);
  if (act === "inwrite") return inlineWrite(id);
  if (act === "inexport") return inlineExport(id);
  if (act === "preview") return previewTrack(id);
  if (act === "edit") return openEditor(id);
  if (act === "play") return MLD.cmd.run("ui.playTrack", id);
  if (act === "spectrum") return MLD.cmd.run("detail.openSpectrum", id);
  if (act === "album" && t && t.album_id) return MLD.cmd.run("detail.openAlbum", t.album_id);
  return undefined;
}

/* 曲目行 HTML 与行内动作分发：统计页、目录页共用。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.library = MLD.library || {};
Object.assign(MLD.library, { handleTrackTool, statRowHtml });
