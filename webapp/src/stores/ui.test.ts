// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

async function freshUi() {
  vi.resetModules();
  return import("./ui");
}

beforeEach(() => {
  localStorage.clear();
  document.documentElement.removeAttribute("data-theme");
  document.documentElement.removeAttribute("data-glass");
  document.documentElement.removeAttribute("style");
  document.documentElement.lang = "";
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("useUi 主题、皮肤与语言", () => {
  it("初始化读取本地主题/主色/透明度，initTheme 应用 CSS 变量并响应系统深浅色变化", async () => {
    localStorage.setItem("mld.theme", "dark");
    localStorage.setItem("mld.accent", "#123456");
    localStorage.setItem("mld.opacity", "0.5");
    let dark = true;
    const listeners: Array<() => void> = [];
    const media = {
      get matches() {
        return dark;
      },
      media: "(prefers-color-scheme: dark)",
      addEventListener: vi.fn((_name: string, cb: () => void) => listeners.push(cb)),
      removeEventListener: vi.fn(),
    };
    vi.stubGlobal("matchMedia", vi.fn(() => media));

    const mod = await freshUi();
    const { useUi, ACCENT_PRESETS } = mod;
    expect(ACCENT_PRESETS).toHaveLength(5);
    expect(useUi.getState().theme).toBe("dark");
    expect(useUi.getState().accent).toBe("#123456");
    expect(useUi.getState().opacity).toBe(0.5);

    mod.initTheme();
    const root = document.documentElement;
    expect(root.dataset.theme).toBe("dark");
    expect(root.style.getPropertyValue("--accent")).toBe("#123456");
    expect(root.style.getPropertyValue("--accent-weak")).toContain("#1d2024");
    expect(root.style.getPropertyValue("--panel")).toBe("rgba(29,32,36, 0.5)");
    expect(root.style.getPropertyValue("--panel-2")).toBe("rgba(35,38,43, 0.5)");
    expect(root.dataset.glass).toBe("1");
    expect(listeners).toHaveLength(1);

    // auto 模式下系统切换为浅色会重新应用主题。
    useUi.setState({ theme: "auto" });
    dark = false;
    listeners[0]();
    expect(root.dataset.theme).toBe("light");
    expect(root.style.getPropertyValue("--accent-weak")).toContain("#ffffff");
    expect(root.style.getPropertyValue("--panel")).toBe("rgba(255,255,255, 0.5)");

    // 非 auto 模式忽略系统主题变化；setTheme 会写 localStorage。
    useUi.getState().setTheme("light");
    expect(localStorage.getItem("mld.theme")).toBe("light");
    dark = true;
    listeners[0]();
    expect(root.dataset.theme).toBe("light");
  });

  it("非法主色/透明度回落默认值，setAccent/setOpacity/resetSkin 同步本地存储与样式", async () => {
    localStorage.setItem("mld.accent", "red");
    localStorage.setItem("mld.opacity", "0");
    localStorage.setItem("mld.theme", "neon");
    vi.stubGlobal("matchMedia", vi.fn(() => ({
      matches: false,
      media: "",
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    })));
    const mod = await freshUi();
    const { useUi } = mod;
    const root = document.documentElement;
    expect(useUi.getState().theme).toBe("auto");
    expect(useUi.getState().accent).toBe("#2f6fed");
    expect(useUi.getState().opacity).toBe(1);

    useUi.getState().setAccent("不是色号");
    expect(useUi.getState().accent).toBe("#2f6fed");
    expect(localStorage.getItem("mld.accent")).toBe("#2f6fed");

    useUi.getState().setAccent("#AbCdEf");
    expect(useUi.getState().accent).toBe("#AbCdEf");
    expect(localStorage.getItem("mld.accent")).toBe("#AbCdEf");
    expect(root.style.getPropertyValue("--accent")).toBe("#AbCdEf");

    useUi.getState().setOpacity(0.1);
    expect(useUi.getState().opacity).toBe(0.3);
    expect(localStorage.getItem("mld.opacity")).toBe("0.3");
    expect(root.style.getPropertyValue("--panel")).toBe("rgba(255,255,255, 0.3)");
    expect(root.dataset.glass).toBe("1");

    useUi.getState().setOpacity(5);
    expect(useUi.getState().opacity).toBe(1);
    expect(root.dataset.glass).toBeUndefined();

    useUi.getState().setOpacity(Number.NaN);
    expect(useUi.getState().opacity).toBe(1);

    useUi.getState().setOpacity(0.8);
    useUi.getState().resetSkin();
    expect(useUi.getState().accent).toBe("#2f6fed");
    expect(useUi.getState().opacity).toBe(1);
    expect(localStorage.getItem("mld.accent")).toBeNull();
    expect(localStorage.getItem("mld.opacity")).toBeNull();
    expect(root.style.getPropertyValue("--panel")).toBe("rgba(255,255,255, 1)");
    expect(root.dataset.glass).toBeUndefined();
  });

  it("setLang 切换界面语言并同步 html lang；无本地偏好时默认中文", async () => {
    vi.stubGlobal("matchMedia", vi.fn(() => ({
      matches: false,
      media: "",
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    })));
    const mod = await freshUi();
    const { useUi } = mod;
    expect(useUi.getState().lang).toBe("zh-CN");
    useUi.getState().setLang("en");
    expect(useUi.getState().lang).toBe("en");
    expect(document.documentElement.lang).toBe("en");
    useUi.getState().setLang("zh-CN");
    expect(useUi.getState().lang).toBe("zh-CN");
    expect(document.documentElement.lang).toBe("zh-CN");
  });
});

describe("useUi 提示条生命周期", () => {
  it("三类提示条独立入队、按 id 关闭，并分别在 3.5 秒与 6 秒后自动消失", async () => {
    vi.stubGlobal("matchMedia", vi.fn(() => ({
      matches: false,
      media: "",
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    })));
    const { useUi } = await freshUi();
    vi.useFakeTimers();
    useUi.setState({ toasts: [] });
    useUi.getState().toastOk("成功");
    useUi.getState().toastErr("错误");
    useUi.getState().toastWarn("提醒");
    const list = useUi.getState().toasts;
    expect(list.map((x) => x.kind)).toEqual(["ok", "err", "warn"]);
    expect(new Set(list.map((x) => x.id)).size).toBe(3);

    useUi.getState().dismiss(list[0].id);
    expect(useUi.getState().toasts.map((x) => x.text)).toEqual(["错误", "提醒"]);

    vi.advanceTimersByTime(3499);
    expect(useUi.getState().toasts).toHaveLength(2);
    vi.advanceTimersByTime(1);
    expect(useUi.getState().toasts.map((x) => x.text)).toEqual(["错误"]);
    vi.advanceTimersByTime(2499);
    expect(useUi.getState().toasts).toHaveLength(1);
    vi.advanceTimersByTime(1);
    expect(useUi.getState().toasts).toEqual([]);
  });
});