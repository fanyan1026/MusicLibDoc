type Vars = Record<string, unknown>;

// 访问 web/i18n.js 暴露的翻译函数；非 DOM 场景（window.confirm 等）必须显式调用，
// DOM 文本节点由 applyI18nDOM 自动翻译。
export function t(text: string, vars?: Vars): string {
  const w = typeof window !== "undefined"
    ? (window as unknown as { MLD?: { i18n?: { tr?: (s: string, v?: Vars) => string } } })
    : undefined;
  const i18n = w?.MLD?.i18n;
  if (!i18n || typeof i18n.tr !== "function") return text;
  return i18n.tr(text, vars);
}
type IssueLike = { code?: string; label?: string };
type I18nExt = {
  trIssueLabel?: (item: IssueLike) => string;
  trAuditAction?: (code: string, fallback?: string) => string;
};
function ext(): I18nExt | undefined {
  return (window as unknown as { MLD?: { i18n?: I18nExt } }).MLD?.i18n;
}
export function trIssue(item: IssueLike | null | undefined): string {
  if (!item) return "";
  return ext()?.trIssueLabel?.(item) || item.label || item.code || "";
}
export function trAuditAction(code?: string, fallback?: string): string {
  return ext()?.trAuditAction?.(code || "", fallback || "") || fallback || code || "";
}
