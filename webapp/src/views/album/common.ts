/** 专辑相关弹窗共用的小工具：行对象、安全取值与任务列表提取。 */
import { isJobActive, type Job } from "../../api/types";

export type Row = Record<string, unknown>;

export const s = (v: unknown) => (v == null ? "" : String(v));
export const n = (v: unknown) => (typeof v === "number" ? v : Number(v) || 0);

export function jobBusy(job: Job | null) {
  return !!job && isJobActive(job.status);
}

/** 从任务 summary 里取数组：不同任务字段名不同，小范围兼容一下。 */
export function pickList(summary: Record<string, unknown> | undefined, keys: string[]): Row[] {
  if (!summary) return [];
  for (const k of keys) {
    const v = summary[k];
    if (Array.isArray(v)) return v as Row[];
  }
  return [];
}

/**
 * 标签写入超时返回 partial 时的统一提示：实际已写数量 + 失败明细。
 * 返回中文原文，渲染时由 __t 统一翻译，避免在 state 里预翻译造成双重 __t。
 */
export function partialTagMessage(changed: number, failed: string[]): string {
  const detail = failed.length ? `；失败：${failed.join("；")}` : "";
  if (changed > 0) {
    return `已写入 ${changed} 首，但写入排队超时，曲库索引未同步，请重新预检或扫描${detail}`;
  }
  return `写入排队超时，曲库索引未同步，请重新预检或扫描${detail}`;
}
