/* 原生 ES module 构建产物（源：web-src/06b1a-download-compare.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./06b0-download-row.esm.js";

/*
 * @export actions: pvCompareRows, pvTrackRows
 * @import actions: compareLyricLinesHTML, pvTrackMeta, pvTrackPickable
 * @import core: esc
 * @import i18n: tr
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { esc } from "./01-core.esm.js";
const { tr } = MLD.i18n;import { compareLyricLinesHTML, pvTrackMeta, pvTrackPickable } from "./06b0-download-row.esm.js";

/* 下载预览的两块 HTML：右侧逐行对比、左侧整张曲目勾选。
   两者只生成字符串，勾选联动与提交在 06b1 里。 */
const pct = v => `${Math.round((Number(v) || 0) * 100)}%`;

export function pvCompareRows(items, opts) {
  const q = opts || {};
  // 只把真正要写盘的曲目列出来：缺歌词、差异大待确认；差异不大/锁定/无候选不占列表。
  const actionable = items.filter(it => it.action === "download" || it.action === "cover");
  return actionable.map((it, i) => {
    const local = it.local || {};
    const cand = it.candidate || null;
    const diff = it.diff || null;
    const checked = it.action === "download" || (q.forceAll && it.action === "cover");
    const cb = `<input type="checkbox" data-pv-id="${esc(it.id)}"${checked ? " checked" : ""} aria-label="${tr("下载 {name}", { name: esc(it.name || "") })}">`;
    const isCover = it.action === "cover";
    const upgradeAxis = isCover && diff && diff.upgrade;
    const badge = isCover ? (upgradeAxis ? tr("补时间轴") : tr("差异大")) : tr("缺歌词");
    const badgeCls = isCover ? (upgradeAxis ? "warn" : "bad") : "ok";
    const localMeta = it.status === "missing"
      ? tr("本地暂无 .lrc")
      : tr("本地 {n} 行{cover}{untimed}", {
          n: local.lines || 0,
          cover: local.coverage != null ? tr(" · 覆盖 {pct}", { pct: pct(local.coverage) }) : "",
          untimed: Number(local.coverage || 0) <= 0.01 ? tr(" · 无时间轴") : "",
        });
    const candMeta = cand
      ? tr("{source} · {score} 分 · {lines} 行 · 覆盖 {pct}", {
          source: esc(cand.source || tr("平台")), score: Number(cand.score || 0).toFixed(1),
          lines: cand.lines || 0, pct: pct(cand.coverage),
        })
      : tr("平台没有可用候选");
    let diffText = esc(it.reason || "");
    if (diff) {
      const sign = diff.line_delta > 0 ? "+" : "";
      diffText = tr("相似度 {sim} · 行数差 {delta} · 时间轴覆盖 {before} → {after}", {
        sim: pct(diff.sim), delta: sign + diff.line_delta,
        before: pct(diff.coverage_before), after: pct(diff.coverage_after),
      });
      if (diff.upgrade) diffText += tr(" · 正文基本一致，候选可补时间轴");
    }
    return `<div class="preview-row" data-pv-row="${i}">
      <div class="preview-row-head">
        <div class="sr-check">${cb}</div>
        <div class="preview-head-main">
          <div class="preview-name">${esc(it.name || "")}</div>
          <div class="preview-path">${esc(it.path || "")}</div>
        </div>
        <span class="pv-badge ${badgeCls}">${badge}</span>
      </div>
      <div class="pv-diff ${badgeCls}">${diffText}</div>
      <div class="preview-compare">
        <section class="compare-side local">
          <div class="compare-head"><span class="compare-label">${tr("本地歌词")}</span><span class="compare-meta">${localMeta}</span></div>
          ${compareLyricLinesHTML(local.text, { empty: tr("本地没有 .lrc，将直接下载平台歌词") })}
        </section>
        <div class="compare-vs">VS</div>
        <section class="compare-side remote${isCover ? " diff" : ""}">
          <div class="compare-head"><span class="compare-label">${tr("平台候选")}</span><span class="compare-meta">${candMeta}</span></div>
          ${compareLyricLinesHTML((cand && cand.text) || it.reason, { empty: tr("没有可用候选") })}
        </section>
      </div>
    </div>`;
  }).join("");
}

export function pvTrackRows(items, opts) {
  const q = opts || {};
  return items.map((it, i) => {
    const meta = pvTrackMeta(it);
    const pickable = pvTrackPickable(it);
    const checked = pickable && (it.action === "download" || (q.forceAll && it.action === "cover"));
    return `<label class="track-pick${pickable ? "" : " disabled"}${checked ? " on" : ""}" data-track-row="${esc(it.id)}">
      <input type="checkbox" data-pv-track="${esc(it.id)}"${checked ? " checked" : ""}${pickable ? "" : " disabled"} aria-label="${esc(it.name || "")}">
      <span class="tp-index">${String(i + 1).padStart(2, "0")}</span>
      <span class="tp-name" title="${esc(it.name || "")}">${esc(it.name || "")}</span>
      <span class="tp-badge ${meta.cls}">${meta.label}</span>
    </label>`;
  }).join("");
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { pvCompareRows, pvTrackRows });
