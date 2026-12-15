/* 原生 ES module 构建产物（源：web-src/04d1a-tool-views.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./02a-library-stats.esm.js";
import "./03-dir-tree.esm.js";
import "./03c-dir-tree-bind.esm.js";
import "./04b-main-render.esm.js";

/* 工具动作栏的三类视图：目录模式、统计曲目模式、专辑模式。
 * 只算「该显示哪些按钮」，不读写勾选状态；分发在 04d1-tool-actions（加载早于本段）。
 * @export main: toolActionsAlbumsHtml, toolActionsDirHtml, toolActionsTracksHtml
 * @import i18n: tr, trId
 * @import library: statRows
 * @import main: menuBtn
 * @import tree: selectedTracksInDir, tracksInDir
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr, trId } = MLD.i18n;import { statRows } from "./02a-library-stats.esm.js";
import { selectedTracksInDir } from "./03-dir-tree.esm.js";
import { tracksInDir } from "./03c-dir-tree-bind.esm.js";
import { menuBtn } from "./04b-main-render.esm.js";

const S = MLD.state;

export function toolActionsDirHtml(nT) {
  // 目录模式固定显示目录专属工具，不随专辑模式的 view 变化。
  const rows = S.dirFilter ? tracksInDir(S.dirFilter).length : 0;
  // 快速修改标签只认右侧勾选的曲目，不再默认整夹全选。
  const chosen = S.dirFilter ? selectedTracksInDir(S.dirFilter).length : 0;
  return menuBtn("dir_edittags", tr("快速修改标签{state}", { state: chosen ? tr("（选中 {n} 首）", { n: chosen }) : tr("（先勾选曲目）") }), { primary: true, disabled: !chosen, title: tr("只对右侧勾选的曲目写专辑名 / 专辑艺人 / 演唱者标签，可选统一替换专辑封面；不走专辑匹配分组") })
    + menuBtn("sel_all", tr("全选（{n} 首）", { n: rows }), { disabled: !rows })
    + menuBtn("sel_none", tr("取消全选"), { disabled: !rows || !nT });
}

export function toolActionsTracksHtml(kind, nT) {
  const rows = statRows(kind).length;
  const noneT = nT === 0;
  const tabName = { missing: tr("缺歌词"), bad: tr("严重"), warn: tr("警告"), ok: tr("正常"), info: tr("提醒") }[kind] || tr("曲目");
  const sufT = nT ? tr("（{n} 首）", { n: nT }) : "";
  let html = "";
  if (kind === "missing") {
    html = menuBtn("track_download", tr("下载歌词") + sufT, { primary: true, disabled: noneT, title: tr("按曲目所属专辑分组；未匹配先选平台专辑（元数据），已匹配按整张专辑生成补缺预览") });
  } else if (kind === "bad") {
    html = menuBtn("track_quick_severe", tr("修复所选（仅严重）") + sufT, { primary: true, disabled: noneT, title: tr("本地可修的严重问题（编码乱码等）就地修；缺歌词/无时间轴自动联网补歌词（自动匹配专辑，不弹确认）") });
  } else if (kind === "warn") {
    html = menuBtn("track_quick_warn", tr("修复所选（仅警告）") + sufT, { primary: true, disabled: noneT, title: tr("只修复警告类问题（双语未整理、抬头缺失、标签不符等），不碰严重类") })
      + menuBtn("track_mark", tr("跳过并锁定") + sufT, { disabled: noneT, title: tr("歌词保持不变，之后不再反复处理这些曲目") });
  } else if (kind === "ok" || kind === "info") {
    html = menuBtn("track_verify", tr("核对所选") + sufT, { primary: true, disabled: noneT, title: tr("只读核对：把本地歌词和平台歌词比一遍，不改文件") });
  }
  html += menuBtn("track_tag", tr("刮削标签") + sufT, { disabled: noneT, title: tr("用平台专辑元数据写专辑/演唱者，并嵌入封面；不改歌词") })
    + menuBtn("lossless_scan", trId("ui.lossless.start", "真假无损检测"), { title: trId("ui.lossless.menu_hint", "逐一解码抽段算频谱，判断哪些「无损」其实是有损转码；已有结论的文件会跳过") })
    + menuBtn("lossless_recheck", trId("ui.lossless.recheck", "重新检测真假无损"), { title: trId("ui.lossless.recheck_hint", "忽略已有结论，把全库无损文件重新解码算一遍；换过判据或怀疑结论过期时用") })
    + menuBtn("sel_all", tr("全选{tab}{n}", { tab: tabName, n: rows ? tr("（{n} 首）", { n: rows }) : "" }), { disabled: !rows })
    + menuBtn("sel_none", tr("取消全选"), { disabled: !rows || noneT });
  return html || `<span class="menu-empty">${tr("当前类目没有可用动作")}</span>`;
}

export function toolActionsAlbumsHtml(sub, nA, rowCount) {
  const noneA = nA === 0;
  const sufA = nA ? tr("（{n} 张）", { n: nA }) : "";
  const sufRow = rowCount ? tr("（{n} 张）", { n: rowCount }) : "";
  let html = "";
  if (sub === "none") {
    html += menuBtn("album_match", tr("匹配所选") + sufA, { primary: true, disabled: noneA, title: tr("只建立平台专辑映射，不下载歌词；失败保持未匹配") })
      + menuBtn("album_download", tr("下载歌词") + sufA, { disabled: noneA, title: tr("直接启动后台任务：先匹配平台专辑（元数据），再按整张专辑补歌词/补时间轴") })
      + menuBtn("sel_all", tr("全选未匹配") + sufRow, { disabled: !rowCount })
      + menuBtn("sel_none", tr("取消全选"), { disabled: noneA });
  } else if (sub === "matched") {
    html += menuBtn("album_download", tr("下载歌词") + sufA, { primary: true, disabled: noneA, title: tr("直接启动后台任务：按整张专辑补缺/补时间轴；已有且差异不大的歌词保留") })
      + menuBtn("album_verify", tr("核对歌词") + sufA, { disabled: noneA, title: tr("只读核对，不改歌词") })
      + menuBtn("sel_all", tr("全选已匹配") + sufRow, { disabled: !rowCount })
      + menuBtn("sel_none", tr("取消全选"), { disabled: noneA });
  } else {
    html += menuBtn("album_download", tr("下载歌词") + sufA, { primary: true, disabled: noneA, title: tr("直接启动后台任务：未匹配先匹配平台专辑（元数据），已匹配按整张专辑补缺/补时间轴") })
      + menuBtn("album_plan", tr("整理所选") + sufA, { disabled: noneA, title: tr("直接启动完整自动整理，不再逐张弹计划窗") })
      + menuBtn("album_verify", tr("核对歌词") + sufA, { disabled: noneA, title: tr("只读核对，不改歌词") })
      + menuBtn("sel_all", tr("全选专辑") + sufRow, { disabled: !rowCount })
      + menuBtn("sel_none", tr("取消全选"), { disabled: noneA });
  }
  return html + menuBtn("album_tag", tr("刮削标签") + sufA, { disabled: noneA, title: tr("用平台专辑元数据写专辑/演唱者标签并嵌入封面；不改歌词") })
    + menuBtn("lossless_scan", trId("ui.lossless.start", "真假无损检测"), { title: trId("ui.lossless.menu_hint", "逐一解码抽段算频谱，判断哪些「无损」其实是有损转码；已有结论的文件会跳过") })
    + menuBtn("lossless_recheck", trId("ui.lossless.recheck", "重新检测真假无损"), { title: trId("ui.lossless.recheck_hint", "忽略已有结论，把全库无损文件重新解码算一遍；换过判据或怀疑结论过期时用") });
}

/* 工具动作栏三类视图（纯计算）。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { toolActionsAlbumsHtml, toolActionsDirHtml, toolActionsTracksHtml });
