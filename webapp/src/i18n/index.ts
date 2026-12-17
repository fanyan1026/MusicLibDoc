/**
 * 前端唯一 i18n 入口：词典与运行时全部由 Vite 打包，不再依赖全局脚本或 DOM 扫描。
 * 组件在渲染时显式调用 t()，语言切换由 React 状态驱动重渲染。
 */
import * as legacy from "./legacy";

export type Vars = Record<string, unknown>;
export type Locale = "zh-CN" | "en";

/**
 * 翻译任意渲染值：字符串按当前语言查词条，非字符串（React 节点、数组、
 * 布尔值、null 等）原样返回，便于在 JSX 表达式外层统一包一层。
 */
export function t<T>(text: T, vars?: Vars): T extends string ? string : T {
  // 数组里的字符串渲染值同样翻译；React 元素/对象原样保留。
  if (Array.isArray(text)) {
    return text.map((item) => (typeof item === "string" ? t(item, vars) : item)) as T extends string ? string : T;
  }
  if (typeof text !== "string") return text as T extends string ? string : T;
  const raw = text;
  if (legacy.currentLang() === "zh-CN") {
    return legacy.formatText(raw, vars) as T extends string ? string : T;
  }
  // JSX 相邻文本可能带前后空白：查表用 trim 后的正文，输出把空白加回去。
  const m = /^(\s*)([\s\S]*?)(\s*)$/.exec(raw);
  const lead = m ? m[1] : "";
  const core = m ? m[2] : raw;
  const trail = m ? m[3] : "";
  if (!core) return raw as T extends string ? string : T;
  const out = legacy.tr(core, vars);
  return (lead + out + trail) as T extends string ? string : T;
}

export function currentLang(): Locale {
  return legacy.currentLang() === "en" ? "en" : "zh-CN";
}

export function setLang(lang: string): void {
  legacy.setLang(lang);
}

export function initI18n(): Locale {
  const lang = currentLang();
  if (typeof document !== "undefined" && document.documentElement) {
    document.documentElement.lang = lang;
  }
  return lang;
}

type IssueLike = { code?: string; label?: string };
export function trIssue(item: IssueLike | null | undefined): string {
  if (!item) return "";
  return legacy.trIssueLabel(item) || item.label || item.code || "";
}

export function trAuditAction(code?: string, fallback?: string): string {
  return legacy.trAuditAction(code || "", fallback || "") || fallback || code || "";
}

export function trApi(api: unknown): string {
  return String(legacy.trApi(api) || "");
}

export {
  normalizeLang,
  formatText,
  trId,
  trServer,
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
} from "./legacy";