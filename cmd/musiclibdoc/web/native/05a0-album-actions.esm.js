/* 原生 ES module 构建产物（源：web-src/05a0-album-actions.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./03a-dir-tags.esm.js";
import "./04c-album-actions.esm.js";
import "./06a-actions-core.esm.js";
import "./06a1-inline-lyrics.esm.js";
import "./06b-download-fix.esm.js";
import "./06b2-download-fix-actions.esm.js";
import "./06c-actions-album.esm.js";
import "./06d-actions-auto.esm.js";
import "./06e2-unmatch.esm.js";
import "./07a-candidates.esm.js";
import "./07b-meta-editor.esm.js";
import "./07b1-lyric-editor.esm.js";

/*
 * @export detail: albumDetailPlan, handleDetailAction
 * @import actions: autoMatchAlbum, confirmAlbumSuggestion, downloadAlbumFlow, fixAlbum, fixTrackCode, flagTrack, inlineExport, inlineWrite, renameAudioTrack, scrapeAlbumTags, scrapeTrackTags, trackById, unmatchAlbum, verifyContent
 * @import core: toast
 * @import i18n: tr
 * @import main: albumUiState
 * @import tree: openDirTagsEditor
 * @import ui: openCandidates, openEditor, openTrackMetaEditor, previewTrack
 * @import cmd: run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { toast } from "./01-core.esm.js";
import { openDirTagsEditor } from "./03a-dir-tags.esm.js";
import { albumUiState } from "./04c-album-actions.esm.js";
import { flagTrack, trackById } from "./06a-actions-core.esm.js";
import { inlineExport, inlineWrite } from "./06a1-inline-lyrics.esm.js";
import { autoMatchAlbum, downloadAlbumFlow } from "./06b-download-fix.esm.js";
import { fixAlbum, fixTrackCode, renameAudioTrack } from "./06b2-download-fix-actions.esm.js";
import { verifyContent } from "./06c-actions-album.esm.js";
import { confirmAlbumSuggestion, scrapeAlbumTags, scrapeTrackTags } from "./06d-actions-auto.esm.js";
import { unmatchAlbum } from "./06e2-unmatch.esm.js";
import { openCandidates } from "./07a-candidates.esm.js";
import { openTrackMetaEditor, previewTrack } from "./07b-meta-editor.esm.js";
import { openEditor } from "./07b1-lyric-editor.esm.js";

const S = MLD.state;

/* 专辑详情页的两块逻辑：整张动作计划、按钮点击分派。
   详情页渲染与页脚绑定在 05 里，本段加载在其后。 */

export function albumDetailPlan(al) {
  const ui = albumUiState(al);
  let primary, secondary;
  if (!ui.matched) {
    primary = { act: "autoresolve", label: tr("匹配专辑"), title: tr("只建立平台专辑映射，不下载歌词") };
    // 未匹配也保留下载入口：先选平台专辑（元数据），再进入歌词预览。
    secondary = { act: "dlalbum", label: tr("下载歌词"), title: tr("先选平台专辑（元数据），再进入歌词预览；确认后才写盘") };
  } else {
    primary = {
      act: "dlalbum",
      label: ui.missing ? tr("下载歌词（补缺 {n} 首）", { n: ui.missing }) : tr("下载歌词"),
      title: tr("按整张专辑生成补缺与差异预览；已有且差异不大的歌词默认保留，确认后才写盘"),
    };
    secondary = { act: "verifyalbum", label: tr("核对歌词"), title: tr("只读核对，不改文件") };
  }
  const more = [];
  const seen = new Set([primary.act, secondary && secondary.act].filter(Boolean));
  const add = (act, label, title, disabled) => {
    if (seen.has(act)) return;
    seen.add(act);
    more.push({ act, label, title, disabled: !!disabled });
  };
  add("versions", tr("手动选版本"), tr("从平台候选挑一个版本，只建立映射；要下载再点「下载歌词」"));
  add("tagalbum", tr("刮削标签与封面"), tr("先读取平台结果，逐首确认/修改后再写入；不改歌词"));
  add("editalbumtags", tr("整张改标签"), tr("把这张专辑的所有曲目一起改专辑名、专辑艺人、演唱者与封面；标题和轨号不动"));
  if (ui.fixable) add("fixalbum", tr("修复本专辑（{n} 首）", { n: ui.fixable }), tr("只做本地确定性修复"));
  add("verifyalbum", tr("核对歌词"), tr("只读核对，不改文件"));
  if (ui.matched) add("redownloadalbum", tr("强制重新下载"), tr("覆盖整张专辑的非锁定歌词；先在预览里确认"), false);
  if (ui.matched) add("unmatchalbum", tr("取消匹配"), tr("清除平台匹配，恢复为未匹配；不动音频标签和歌词"));
  return { primary, secondary, more };
}

/* 详情页所有 data-act 的分派；专辑级动作用 al，曲目级动作读按钮上的 data-track。 */
export function handleDetailAction(al, act, btn) {
  if (act === "back") {
    S.view = "albums"; S.currentAlbum = null; S.selTracks.clear(); S.filter = "all"; S.statKind = null;
    MLD.cmd.run("main.render");
  }
  else if (act === "dlalbum") MLD.cmd.run("main.openAlbumPlan", [al.id], false, "download");
  else if (act === "redownloadalbum") downloadAlbumFlow(al.id, { forceAll: true });
  else if (act === "autoresolve") autoMatchAlbum(al);
  else if (act === "confirmalbum") confirmAlbumSuggestion(al);
  else if (act === "versions") MLD.cmd.run("actions.openVersions", al.id, { matchOnly: true });
  else if (act === "unmatchalbum") unmatchAlbum(al);
  else if (act === "fixalbum") fixAlbum(al);
  else if (act === "tagalbum") scrapeAlbumTags([al.id]);
  else if (act === "editalbumtags") {
    // 整张改标签：把这张专辑的曲目直接交给批量编辑器，不改用户当前的勾选。
    const dir = al.dir || al.path || "";
    if (!dir) toast(tr("这张专辑没有目录路径，无法整张改标签"), "err");
    else openDirTagsEditor(dir, (al.tracks || []).map(t => S.tracks[t.id] || t));
  }
  else if (act === "verifyalbum") verifyContent([al.id]);
  else if (act === "cand") openCandidates(btn.getAttribute("data-track"));
  else if (act === "preview") previewTrack(btn.getAttribute("data-track"));
  else if (act === "edit") openEditor(btn.getAttribute("data-track"));
  else if (act === "play") MLD.cmd.run("ui.playTrack", btn.getAttribute("data-track"));
  else if (act === "fix") fixTrackCode(btn.getAttribute("data-track"), btn.getAttribute("data-code"));
  else if (act === "inwrite") inlineWrite(btn.getAttribute("data-track"));
  else if (act === "inexport") inlineExport(btn.getAttribute("data-track"));
  else if (act === "inst" || act === "uninst") {
    const id = btn.getAttribute("data-track"), current = trackById(id);
    flagTrack(id, "instrumental", act === "uninst" ? false : !(current && current.manual && current.manual.instrumental));
  } else if (act === "perf" || act === "unperf") {
    const id = btn.getAttribute("data-track"), current = trackById(id);
    flagTrack(id, "perfect", act === "unperf" ? false : !(current && current.perfect));
  }
  else if (act === "nb") flagTrack(btn.getAttribute("data-track"), "notbilingual", true);
  else if (act === "unnb") flagTrack(btn.getAttribute("data-track"), "notbilingual", false);
  else if (act === "tag") scrapeTrackTags(btn.getAttribute("data-track"));
  else if (act === "renaudio") renameAudioTrack(btn.getAttribute("data-track"));
  else if (act === "meta") openTrackMetaEditor(trackById(btn.getAttribute("data-track")), null);
  else if (act === "spectrum") MLD.cmd.run("detail.openSpectrum", btn.getAttribute("data-track"));
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.detail = MLD.detail || {};
Object.assign(MLD.detail, { albumDetailPlan, handleDetailAction });
