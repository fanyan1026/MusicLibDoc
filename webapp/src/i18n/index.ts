/**
 * 前端 i18n 入口。
 *
 * - UI 文案：t("ui.<模块>...", vars) 只接受静态/联合语义 key（类型由 zh-CN/ui.ts 约束）。
 * - 服务端 code + params：trApi / trJobMessage / trJobLog 等适配层在 server.ts。
 * - 旧接口原始中文兼容翻译：trText / trServer（边界层，新代码不要直接使用）。
 */
import { zhUI } from "./messages/zh-CN/ui";
import type { MessageKey } from "./messages/zh-CN/ui";
import { enUI } from "./messages/en/ui";
import {
  currentLang as runtimeCurrentLang,
  formatText,
  initI18n as runtimeInitI18n,
  normalizeLang,
  setLang,
} from "./runtime";
import type { I18nVars, Locale } from "./runtime";
import {
  trApi as serverTrApi,
  trAuditAction as serverTrAuditAction,
  trIssueLabel,
} from "./server";

export type { MessageKey, I18nVars, Locale };

/** 翻译一条 UI 文案；key 必须存在于中文词典（en 由类型约束保持同 key）。 */
export function t(key: MessageKey, vars?: I18nVars): string {
  const raw = runtimeCurrentLang() === "en" ? enUI[key] : zhUI[key];
  return formatText(raw != null ? raw : zhUI[key] != null ? zhUI[key] : key, vars);
}

export function currentLang(): Locale {
  return runtimeCurrentLang() === "en" ? "en" : "zh-CN";
}

export function initI18n(): Locale {
  return runtimeInitI18n();
}

type IssueLike = { code?: string; label?: string };
export function trIssue(item: IssueLike | null | undefined): string {
  if (!item) return "";
  return trIssueLabel(item) || item.label || item.code || "";
}

export function trAuditAction(code?: string, fallback?: string): string {
  return serverTrAuditAction(code || "", fallback || "") || fallback || code || "";
}

export function trApi(api: unknown): string {
  return String(serverTrApi(api as Record<string, unknown> | undefined) || "");
}

export { normalizeLang, formatText, setLang };
export {
  trServer,
  trText,
  trFixDetails,
  trApiParams,
  trJobResult,
  trIssueLabel,
  trLyricReview,
  trOrganizeNote,
  trResponseWarning,
  trApiItem,
  apiErrTexts,
  trScope,
  trJobTitle,
  trAutoScrapeSummary,
  trJobMessage,
  trAction,
  trJobLog,
} from "./server";