/** 专辑相关弹窗共用的小工具：行对象、安全取值与任务列表提取。 */
import type { Job } from "../../api/types";

export type Row = Record<string, unknown>;

export const s = (v: unknown) => (v == null ? "" : String(v));
export const n = (v: unknown) => (typeof v === "number" ? v : Number(v) || 0);

export function jobBusy(job: Job | null) {
  return !!job && (job.status === "running" || job.status === "queued");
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
