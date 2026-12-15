/* 原生 ES module 构建产物（源：web-src/05b1-track-action-plan.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./06a-actions-core.esm.js";

/* 单曲动作计划：给定一首曲目与渲染选项，算出「主按钮 / 次按钮 / 更多动作」三组动作及
 * 按钮文案。纯计算，不碰 DOM、不发请求；模板渲染在 05b（加载早于本段）。
 * @export detail: trackActionPlan, trackFixLabel
 * @import actions: hasFixable
 * @import i18n: tr, trId
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr, trId } = MLD.i18n;import { hasFixable } from "./06a-actions-core.esm.js";

const S = MLD.state;

export function trackFixLabel(t) {
  const issue = (t.issues || []).find(i => i.fix && !i.manual && i.fix !== "download_lyric" && i.fix !== "replace_lyric") || {};
  const byAction = {
    rename_lrc: tr("重命名歌词"),
    adopt_named_lrc: tr("改用同名歌词"),
    rename_audio: tr("重命名音频"),
    fix_lrc_meta: tr("补齐抬头"),
    fix_tags: tr("修复标签"),
    merge_bilingual: tr("整理双语"),
    convert_encoding: tr("修复编码"),
    repair_timeline: tr("修复时间轴"),
    adopt_lrc: tr("配对歌词"),
    to_simplified: tr("转简体"),
    to_traditional: tr("转繁体"),
  };
  const byCode = {
    tag_mismatch: tr("修复标签"),
    lrc_no_title: tr("补齐抬头"),
    bilingual_unmerged: tr("整理双语"),
    lyric_duplicated: tr("整理重复行"),
    encoding_bad: tr("修复编码"),
    timeline_invalid: tr("修复时间轴"),
    filename_mismatch: tr("重命名歌词"),
    lrc_orphan: tr("配对歌词"),
    traditional_text: tr("转简体"),
  };
  return byAction[issue.fix] || byCode[issue.code] || tr("修复此问题");
}

export function trackActionPlan(t, opts) {
  const q = opts || {};
  const inst = !!(t.manual && t.manual.instrumental);
  const hasLrc = !!(t.lrc_name || t.lrc_path);
  const hasInline = !!(t.inline_key || (t.issues || []).some(i => i.code === "inline_mismatch" || i.code === "inline_only"));
  const fixable = hasFixable(t);
  const fixIssue = (t.issues || []).find(i => i.fix && !i.manual && i.fix !== "download_lyric" && i.fix !== "replace_lyric") || null;
  const fixCode = fixIssue ? fixIssue.code : "";
  const needsReplace = (t.issues || []).some(i => i.code === "lrc_wrong" || i.fix === "replace_lyric");
  const compareBad = !!(t.compare && ["doubt", "text_wrong", "axis_short"].includes(t.compare.verdict));
  let primary;
  if (!hasLrc && !inst) primary = { act: "cand", label: tr("智能匹配"), title: tr("这首歌没有歌词，先检索候选") };
  else if (needsReplace) primary = { act: "cand", label: tr("智能匹配"), title: tr("当前歌词疑似错配，重新检索候选") };
  else if (fixable) primary = { act: "fix", label: trackFixLabel(t), title: tr("只按这首歌当前的问题做本地修复"), code: fixCode };
  else if (compareBad) primary = { act: "preview", label: tr("预览对比"), title: tr("查看本地歌词与平台差异") };
  else primary = { act: "play", label: tr("试听核对"), title: tr("边听边核对歌词时间轴") };
  let secondary = null;
  if (hasLrc) {
    if (primary.act === "play") secondary = { act: "preview", label: tr("预览"), title: tr("查看当前 .lrc 内容") };
    else secondary = { act: "play", label: tr("试听核对"), title: tr("边听边核对歌词时间轴") };
  }
  const more = [];
  const seen = new Set([primary.act, secondary && secondary.act].filter(Boolean));
  const add = (act, label, title, disabled, code) => {
    if (seen.has(act)) return;
    seen.add(act);
    more.push({ act, label, title, disabled: !!disabled, code: code || "" });
  };
  add("cand", tr("智能匹配"), tr("多源检索并评估歌词"));
  if (fixable) add("fix", tr("修复"), tr("按当前问题做本地修复"), false, fixCode);
  if (hasLrc) add("inwrite", tr("写入内嵌"), tr("把同名 .lrc 写入音频内嵌歌词，会先备份并确认"));
  if (hasInline) add("inexport", tr("导出 lrc"), tr("把音频内嵌歌词导出成同名 .lrc"));
  add("preview", tr("预览"), tr("查看当前 .lrc 内容"));
  add("edit", tr("编辑"), tr("编辑当前 .lrc 并保存"));
  add("play", tr("试听核对"), tr("边听边核对歌词时间轴"));
  add("inst", inst ? tr("取消纯音乐") : tr("标纯音乐"), inst ? tr("取消纯音乐标记") : tr("纯音乐：写占位歌词；若已有错配歌词会先备份再替换为占位，不再按缺歌词处理"));
  add("perf", t.perfect ? tr("取消已处理") : tr("标已处理"), tr("歌词文件不变就不再处理这首歌"));
  if (t.notbilingual || (t.issues || []).some(i => i.code === "bilingual_unmerged")) {
    add(t.notbilingual ? "unnb" : "nb", t.notbilingual ? tr("取消非双语") : tr("不是双语"), tr("这首的中英同行不是译文，标记后不再报双语未整理"));
  }
  if (q.showAlbum && t.album_id) add("album", tr("查看专辑"), tr("打开这首歌所属的专辑"));
  if (S.config.rename_audio_with_lrc && t.tag_title) add("renaudio", tr("重命名音频"), tr("按音频元数据的「音轨号 - 歌名 - 歌手」重命名；文件名已一致时跳过"));
  add("meta", tr("编辑标签"), tr("只改这一首的标题/演唱者/专辑/专辑艺人/轨号；写入前备份，不动其他曲目"));
  add("tag", tr("刮削标签"), tr("用平台专辑元数据写专辑/演唱者，并嵌入封面；不改歌词"));
  add("spectrum", trId("ui.spectrum.action", "频谱"), trId("ui.spectrum.action_hint", "查看这首歌的频谱曲线，判断真假无损；只读，不改文件"));
  return { primary, secondary, more, hasLrc, inst, fixable };
}

/* 曲目动作计划（纯计算）。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.detail = MLD.detail || {};
Object.assign(MLD.detail, { trackActionPlan, trackFixLabel });
