/** i18n 运行时基础：语言状态、参数插值与持久化。 */

export type I18nVars = Record<string, unknown>;
export type Locale = "zh-CN" | "en";

const I18N_LANG_KEY = "ld_lang";
const I18N_LANGS: Record<string, string> = { "zh-CN": "简体中文", en: "English" };

let i18nLang: string | null = null;

export function normalizeLang(lang: unknown): string {
  const key = String(lang);
  return I18N_LANGS[key] ? key : "zh-CN";
}

export function currentLang(): string {
  if (i18nLang && I18N_LANGS[i18nLang]) return i18nLang;
  try {
    i18nLang = normalizeLang(localStorage.getItem(I18N_LANG_KEY) || "zh-CN");
  } catch (e) {
    i18nLang = "zh-CN";
  }
  return i18nLang;
}

export function formatText(text: unknown, vars?: I18nVars): string {
  if (!vars) return String(text);
  return String(text).replace(/\{(\w+)\}/g, (m, k) => (vars[k] == null ? m : String(vars[k])));
}

export function setLang(lang: unknown): void {
  const next = normalizeLang(lang);
  try {
    localStorage.setItem(I18N_LANG_KEY, next);
  } catch (e) {}
  i18nLang = next;
  if (typeof document !== "undefined" && document.documentElement) document.documentElement.lang = next;
}

export function initI18n(): Locale {
  const lang = currentLang();
  if (typeof document !== "undefined" && document.documentElement) {
    document.documentElement.lang = lang;
  }
  return lang === "en" ? "en" : "zh-CN";
}