/**
 * 界面状态层：主题、提示条、弹窗、左栏列表的展开项。
 *
 * 布局相关的状态只在这里：左栏选中哪一项、列表是否展开、当前筛选词。
 * 视图组件不自己记这些，避免旧版「两个模块同时改 hidden」的问题。
 */
import { create } from "zustand";

export type Theme = "auto" | "light" | "dark";

export type Toast = { id: number; text: string; kind: "ok" | "err" | "warn" };

type UiState = {
  theme: Theme;
  /** 主题色（任意 #rrggbb）；默认跟随主色。 */
  accent: string;
  /** 面板不透明度 0.3–1：小于 1 时启用半透明毛玻璃（Apple 风格）。 */
  opacity: number;
  lang: "zh-CN" | "en";
  setLang: (lang: "zh-CN" | "en") => void;
  toasts: Toast[];
  setTheme: (t: Theme) => void;
  setAccent: (accent: string) => void;
  setOpacity: (opacity: number) => void;
  resetSkin: () => void;
  toastOk: (text: string) => void;
  toastErr: (text: string) => void;
  toastWarn: (text: string) => void;
  dismiss: (id: number) => void;
};

export type SkinPreset = { key: string; label: string; color: string };

/** 内置主题色预设：点一下即换全局主色（够用又不至于让用户去记色号）。 */
export const ACCENT_PRESETS: SkinPreset[] = [
  { key: "blue", label: "科技蓝", color: "#2f6fed" },
  { key: "green", label: "森林绿", color: "#1f8f5f" },
  { key: "purple", label: "葡萄紫", color: "#7c5cff" },
  { key: "orange", label: "暖阳橙", color: "#d97706" },
  { key: "rose", label: "玫瑰粉", color: "#db2777" },
];

const HEX_RE = /^#[0-9a-f]{6}$/i;

let nextId = 1;

function readAccent(): string {
  try {
    const v = localStorage.getItem("mld.accent");
    if (v && HEX_RE.test(v)) return v;
  } catch {
    /* ignore */
  }
  return "#2f6fed";
}

function readOpacity(): number {
  try {
    const raw = localStorage.getItem("mld.opacity");
    // Number(null) === 0：没有存过值时要回落到 100%，不能当成全透明。
    if (raw == null || raw === "") return 1;
    const v = Number(raw);
    if (Number.isFinite(v) && v >= 0.3 && v <= 1) return v;
  } catch {
    /* ignore */
  }
  return 1;
}

/** 把主题色与透明度写进 CSS 变量；透明度 < 1 时打开 html[data-glass] 走毛玻璃样式。 */
function applySkin(theme: Theme, accent: string, opacity: number) {
  const el = document.documentElement;
  const dark =
    theme === "dark" || (theme === "auto" && window.matchMedia("(prefers-color-scheme: dark)").matches);
  el.style.setProperty("--accent", accent);
  el.style.setProperty(
    "--accent-weak",
    `color-mix(in srgb, ${accent} 15%, ${dark ? "#1d2024" : "#ffffff"})`,
  );
  const panel = dark ? "29,32,36" : "255,255,255";
  const panel2 = dark ? "35,38,43" : "251,251,252";
  const a = Math.min(1, Math.max(0.3, opacity));
  el.style.setProperty("--panel", `rgba(${panel}, ${a})`);
  el.style.setProperty("--panel-2", `rgba(${panel2}, ${a})`);
  if (a < 0.995) el.dataset.glass = "1";
  else delete el.dataset.glass;
}

function applyTheme(theme: Theme) {
  const el = document.documentElement;
  const dark =
    theme === "dark" || (theme === "auto" && window.matchMedia("(prefers-color-scheme: dark)").matches);
  el.dataset.theme = dark ? "dark" : "light";
  applySkin(theme, readAccent(), readOpacity());
  try {
    localStorage.setItem("mld.theme", theme);
  } catch {
    /* 隐私模式下写不了 localStorage，忽略即可 */
  }
}

const initialTheme: Theme = (() => {
  try {
    const saved = localStorage.getItem("mld.theme");
    if (saved === "light" || saved === "dark" || saved === "auto") return saved;
  } catch {
    /* ignore */
  }
  return "auto";
})();

/** 语言字典仍在 web/i18n.js（登录页与旧页共用），这里只做委托，不复制一份。 */
type LegacyI18n = { setLang?: (lang: string) => void; applyI18nDOM?: (root: HTMLElement | Document) => void };
function legacyI18n(): LegacyI18n | null {
  const w = window as unknown as { MLD?: { i18n?: LegacyI18n } };
  return w.MLD?.i18n || null;
}

function initialLang(): "zh-CN" | "en" {
  try {
    return localStorage.getItem("ld_lang") === "en" ? "en" : "zh-CN";
  } catch {
    return "zh-CN";
  }
}

/** 英文界面下把新渲染出来的节点再翻一遍（字典没有的词保持中文）。 */
export function reapplyLang() {
  if (initialLang() !== "en") return;
  legacyI18n()?.applyI18nDOM?.(document.body);
}

export const useUi = create<UiState>((set, get) => {
  const push = (text: string, kind: Toast["kind"]) => {
    const id = nextId++;
    set((s) => ({ toasts: [...s.toasts, { id, text, kind }] }));
    window.setTimeout(() => {
      set((s) => ({ toasts: s.toasts.filter((t) => t.id !== id) }));
    }, kind === "err" ? 6000 : 3500);
  };
  return {
    theme: initialTheme,
    accent: readAccent(),
    opacity: readOpacity(),
    lang: initialLang(),
    setLang: (lang) => {
      legacyI18n()?.setLang?.(lang);
      set({ lang });
    },
    toasts: [],
    setTheme: (t) => {
      applyTheme(t);
      set({ theme: t });
    },
    setAccent: (accent) => {
      const a = HEX_RE.test(accent) ? accent : "#2f6fed";
      try {
        localStorage.setItem("mld.accent", a);
      } catch {
        /* ignore */
      }
      applySkin(get().theme, a, get().opacity);
      set({ accent: a });
    },
    setOpacity: (opacity) => {
      const v = Math.min(1, Math.max(0.3, Number.isFinite(opacity) ? opacity : 1));
      try {
        localStorage.setItem("mld.opacity", String(v));
      } catch {
        /* ignore */
      }
      applySkin(get().theme, get().accent, v);
      set({ opacity: v });
    },
    resetSkin: () => {
      try {
        localStorage.removeItem("mld.accent");
        localStorage.removeItem("mld.opacity");
      } catch {
        /* ignore */
      }
      applySkin(get().theme, "#2f6fed", 1);
      set({ accent: "#2f6fed", opacity: 1 });
    },
    toastOk: (text) => push(text, "ok"),
    toastErr: (text) => push(text, "err"),
    toastWarn: (text) => push(text, "warn"),
    dismiss: (id) => set((s) => ({ toasts: s.toasts.filter((t) => t.id !== id) })),
  };
});

export function initTheme() {
  applyTheme(useUi.getState().theme);
  window.matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => {
    if (useUi.getState().theme === "auto") applyTheme("auto");
  });
}
