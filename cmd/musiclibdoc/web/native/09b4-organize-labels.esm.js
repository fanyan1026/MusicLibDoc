/* 原生 ES module 构建产物（源：web-src/09b4-organize-labels.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";

/*
 * @export organize: orgAlbumKey, orgAlbumLabel, orgBadge, orgCanPlace, orgPreviewMeta
 * @import core: esc
 * @import i18n: tr
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { esc } from "./01-core.esm.js";
const { tr } = MLD.i18n;/* 整理预览的判定徽标：缺标签先于冲突判定，避免「同名已存在」盖掉真实原因。 */
export function orgBadge(it) {
  // 缺标签的路径会落到「未知艺人 / 未知专辑」目录，先于冲突判定：
  // 否则「同名已存在」会盖掉真正的原因，看起来像只是撞了重名文件。
  if (it.blocked) {
    return `<span class="org-badge bad" title="${tr("先点「改标签」补齐缺失项")}">${tr("需先修正 · 不入库")}</span>`;
  }
  if (it.conflict === "exists") {
    if (it.verdict === "replace") return `<span class="org-badge ok">${tr("建议覆盖 · 未开放")}</span>`;
    if (it.verdict === "skip_unknown") return `<span class="org-badge warn">${tr("跳过 · 目标音质未知")}</span>`;
    if (it.verdict === "skip_lower") return `<span class="org-badge warn">${tr("跳过 · 已有更好版本")}</span>`;
    if (it.verdict === "skip") return `<span class="org-badge warn">${tr("跳过 · 不覆盖")}</span>`;
    return `<span class="org-badge warn">${tr("同名已存在")}</span>`;
  }
  if (it.conflict === "dup") return `<span class="org-badge bad">${tr("批内重复")}</span>`;
  if (it.conflict === "unknown") return `<span class="org-badge bad">${tr("需先修正 · 不入库")}</span>`;
  if (it.warn) {
    const why = (it.notes || []).join("；");
    return `<span class="org-badge warn" title="${esc(why)}">${tr("可入库 · 有小瑕疵")}</span>`;
  }
  return `<span class="org-badge ok">${tr("可入库")}</span>`;
}

// 顶部统计文案：单独成函数，手动入库后只换这一行，不用重绘整张表（别的行可能已改过路径）。
export function orgPreviewMeta(d, shown) {
  const s = (d && d.summary) || {};
  const n = s.inbox_total == null ? shown : s.inbox_total;
  return `<div class="hint" id="orgPreviewMeta" style="font-size:12.5px">${tr("待整理目录共 {n} 首音频：可直接入库 {ready}，能入库但有小瑕疵 {warned}，需先修正不入库 {uncertain}，同名冲突 {conflicts}（本次一律跳过）。这是预览，没有改动任何文件。", {
    n,
    ready: s.ready || 0,
    warned: s.warned || 0,
    uncertain: s.uncertain || 0,
    conflicts: s.conflicts || 0,
  })}</div>`;
}

// 待整理按「目标专辑目录」分组：同一张专辑的文件一次入库，不用逐首点。
export function orgAlbumKey(it) {
  const dir = (it.dir || "").replace(/\\/g, "/");
  if (dir) return dir;
  const dst = (it.dst || "").replace(/\\/g, "/");
  const cut = dst.lastIndexOf("/");
  return cut > 0 ? dst.slice(0, cut) : tr("（未识别目录）");
}

export function orgAlbumLabel(it) {
  if (it.album) return it.album;
  const dir = orgAlbumKey(it).replace(/\\/g, "/");
  const name = dir.split("/").filter(Boolean).pop();
  return name || tr("（未识别目录）");
}

// 只自动/批量处理「目标路径可算、不会覆盖同名」的行；缺标签和冲突留给人工。
export function orgCanPlace(it) {
  if (it.blocked || it.conflict === "unknown" || it.conflict === "dup" || it.conflict === "exists") return false;
  return true;
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.organize = MLD.organize || {};
Object.assign(MLD.organize, { orgAlbumKey, orgAlbumLabel, orgBadge, orgCanPlace, orgPreviewMeta });
