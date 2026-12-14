/* 原生 ES module 构建产物（源：web-src/04c-album-actions.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./06a-actions-core.esm.js";

/*
 * @export main: albumUiState, selectedDownloadTrackIds, selectedIssueCodes, selectedTrackIds
 * @import actions: localActionsFor
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

import { localActionsFor } from "./06a-actions-core.esm.js";

const S = MLD.state;
/* 专辑动作与问题选择：专辑状态、勾选集合、批量修复问题码。
 * 卡片按钮与多张专辑处理计划（视图层）在 04c-album-plan，加载晚于本段。 */
export function selectedTrackIds() {
  return Array.from(S.selTracks);
}

/* 专辑状态统一口径：页面按钮只读这一处，避免卡片、列表、详情各算一套 */
export function albumUiState(al) {
  const st = (al && al.state) || "";
  const stats = (al && al.stats) || {};
  const matched = !(st === "none" || st === "review");
  const missing = Number(stats.missing || 0);
  const issues = Number(stats.issues || 0);
  const tracks = Number(stats.tracks || 0);
  const tracksTotal = Number((al && al.tracks_total) || 0);
  const diff = !!(al && al.manual && tracksTotal > 0 && tracks !== tracksTotal);
  // 曲目明细是打开专辑时才拉的：没拉过时用 -1 表示「还没算」，卡片上改显示问题数，
  // 真正点「修复」时再补拉（见 fixAlbum）。
  const loaded = !!(al && Array.isArray(al.tracks));
  const fixable = loaded ? al.tracks.filter(t => localActionsFor(t).length).length : -1;
  return { matched, missing, issues, tracks, diff, fixable };
}

export function selectedIssueCodes(kind) {
  const ids = selectedTrackIds();
  const out = new Set();
  ids.forEach(id => {
    const t = S.tracks[id];
    if (!t) return;
    (t.issues || []).forEach(i => {
      if (!i.code || i.code === "instrumental") return;
      // 纯提醒（无修复动作）不进批量修复候选，否则后端按 code 兜底会误改歌词抬头
      if (!i.fix || i.manual) return;
      // 缺歌词/无时间轴的修复动作是"下载歌词"，要走选平台+预览确认的下载流程，
      // 不能混进本地批量修复（本地修不了，提交过去只会报"没有对应动作"）。
      if (i.fix === "download_lyric") return;
      if (kind === "high" ? i.level === "high" : i.level !== "high") out.add(i.code);
    });
  });
  return Array.from(out);
}

// 选中曲目里"本地修不了、必须下载歌词"的：缺歌词(lyric_missing) / 有歌词但无时间轴(no_timeline)。
// 与 selectedIssueCodes 分开：那边的 codes 只给本地修复，这些交给下载任务。
export function selectedDownloadTrackIds() {
  const out = new Set();
  selectedTrackIds().forEach(id => {
    const t = S.tracks[id];
    if (!t || t.instrumental) return;
    (t.issues || []).forEach(i => {
      if (i.fix === "download_lyric" && !i.manual) out.add(id);
    });
  });
  return Array.from(out);
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.main。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { albumUiState, selectedDownloadTrackIds, selectedIssueCodes, selectedTrackIds });
