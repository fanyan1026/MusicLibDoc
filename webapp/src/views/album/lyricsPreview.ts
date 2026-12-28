/** 歌词对比 / 目录页「下载歌词」共用的逐首预览数据结构与展示工具。 */
import type { MessageKey } from "../../i18n";

export type Row = Record<string, unknown>;
export const s = (v: unknown) => (v == null ? "" : String(v));
export const n = (v: unknown) => (typeof v === "number" ? v : Number(v) || 0);

export type PVLocal = { text?: string; lines?: number; coverage?: number; sync?: number };
export type PVCand = { source?: string; title?: string; score?: number; lines?: number; coverage?: number; text?: string };
export type PVDiff = {
  sim?: number;
  line_delta?: number;
  coverage_before?: number;
  coverage_after?: number;
  upgrade?: boolean;
  close?: boolean;
  no_timeline?: boolean;
  identical?: boolean;
};
export type PVItem = {
  id: string;
  name?: string;
  path?: string;
  status?: string;
  action?: string;
  reason?: string;
  local?: PVLocal;
  candidate?: PVCand;
  diff?: PVDiff;
};

export const pvPct = (v: unknown) => `${Math.round((Number(v) || 0) * 100)}%`;
export const PV_PICKABLE = ["download", "cover", "skip"];

/** 每首曲目的结论标签：缺歌词 / 差异大 / 补时间轴 / 差异小 / 锁定 / 无候选 / 纯音乐。 */
export function pvMeta(it: PVItem): { label: string; labelKey?: MessageKey; kind: "ok" | "warn" | "bad" | "info" | "muted" } {
  const a = it.action || "";
  if (a === "download") return { label: "缺歌词", labelKey: "ui.common.no_lyrics", kind: "ok" };
  if (a === "cover") {
    return it.diff?.upgrade
      ? { label: "补时间轴", labelKey: "ui.album_preview_modal.add_timing", kind: "warn" }
      : { label: "差异大", labelKey: "ui.album_preview_modal.big_difference", kind: "bad" };
  }
  if (a === "skip") return { label: "差异小", labelKey: "ui.album_preview_modal.small_difference", kind: "muted" };
  if (a === "locked") return { label: "锁定", labelKey: "ui.album_preview_modal.locked", kind: "warn" };
  if (a === "instrumental") return { label: "纯音乐", labelKey: "ui.common.instrumental", kind: "muted" };
  if (a === "no_slot") return { label: "无槽位", labelKey: "ui.album_preview_modal.no_slot", kind: "muted" };
  if (a === "no_candidate") return { label: "无候选", labelKey: "ui.album_preview_modal.no_candidate", kind: "muted" };
  return { label: a || "未知", labelKey: a ? undefined : "ui.common.unknown", kind: "muted" };
}

/** 把 .lrc 拆成「时间 + 正文」两列；纯文本没有时间轴时用行号占位。 */
export function pvLines(text?: string) {
  const rows = String(text || "")
    .split(/\r?\n/)
    .filter((l) => l.trim() !== "");
  const timed = rows.some((l) => /^\[\d{1,3}:\d{2}/.test(l.trim()));
  return rows.map((line, i) => {
    const t = line.trim();
    const m = t.match(/^\[(\d{1,3}):(\d{2})(?:[.:](\d{1,3}))?\](.*)$/);
    if (m) {
      const frac = (m[3] || "00").padEnd(3, "0").slice(0, 3);
      return { time: `${m[1].padStart(2, "0")}:${m[2]}.${frac}`, body: m[4].trim(), timed: true };
    }
    return { time: timed ? "" : `#${String(i + 1).padStart(2, "0")}`, body: t, timed };
  });
}
