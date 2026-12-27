// @vitest-environment jsdom
import { afterEach, describe, expect, it } from "vitest";
import { currentLang, initI18n, t, trApi, trAuditAction, trIssue } from "./index";
import { setLang } from "./legacy";

afterEach(() => {
  setLang("zh-CN");
  document.documentElement.lang = "";
});

describe("i18n 运行时入口", () => {
  it("中文模式按原样格式化，英文模式翻译字符串并保留前后空白", () => {
    setLang("zh-CN");
    expect(currentLang()).toBe("zh-CN");
    expect(t("共 {n} 条", { n: 3 })).toBe("共 3 条");
    expect(t("共 {n} 条", {})).toBe("共 {n} 条");
    expect(t("乐库专辑")).toBe("乐库专辑");
    expect(initI18n()).toBe("zh-CN");
    expect(document.documentElement.lang).toBe("zh-CN");

    setLang("en");
    expect(currentLang()).toBe("en");
    expect(t("乐库专辑")).toBe("Albums");
    expect(t("共 {n} 条", { n: 3 })).toBe("3 total");
    expect(t("  共 {n} 条\n", { n: 5 })).toBe("  5 total\n");
    expect(t("未收录词条")).toBe("未收录词条");
    expect(t("   ")).toBe("   ");
    expect(initI18n()).toBe("en");
    expect(document.documentElement.lang).toBe("en");
  });

  it("非字符串与数组值原样保留，数组内只翻译字符串", () => {
    setLang("en");
    const obj = { a: 1 };
    const node = null;
    expect(t(obj)).toBe(obj);
    expect(t(node)).toBeNull();
    expect(t(42)).toBe(42);
    expect(t(true)).toBe(true);
    expect(t(["乐库专辑", 5, obj, "共 {n} 条"], { n: 2 })).toEqual(["Albums", 5, obj, "2 total"]);
  });

  it("trIssue 依次回退翻译、原文标签与 code", () => {
    setLang("en");
    expect(trIssue(null)).toBe("");
    expect(trIssue(undefined)).toBe("");
    expect(trIssue({ code: "lyric_missing" })).toBe("Missing lyrics");
    expect(trIssue({ code: "unknown_code", label: "原始标签" })).toBe("原始标签");
    expect(trIssue({ code: "unknown_code" })).toBe("unknown_code");
    expect(trIssue({ label: "仅标签" })).toBe("仅标签");
    expect(trIssue({})).toBe("");
  });

  it("trAuditAction 翻译已知动作并支持原文/code 回退", () => {
    setLang("en");
    expect(trAuditAction("config_save")).toBe("Save settings");
    expect(trAuditAction("unknown_action", "未知动作")).toBe("未知动作");
    expect(trAuditAction("unknown_action")).toBe("unknown_action");
    expect(trAuditAction("", "取消动作")).toBe("取消动作");
    expect(trAuditAction()).toBe("");
    expect(trAuditAction(undefined, undefined)).toBe("");
  });

  it("trApi 翻译已知错误码并回退 error/message 原文", () => {
    setLang("en");
    expect(trApi({ code: "job_cancel_requested" })).toBe("Cancellation requested; the current step will finish before stopping.");
    expect(trApi({ code: "unknown_code", error: "原始错误" })).toBe("原始错误");
    expect(trApi({ code: "unknown_code", message: "原始消息" })).toBe("原始消息");
    expect(trApi(null)).toBe("");
    expect(trApi(undefined)).toBe("");
    expect(trApi({})).toBe("");
  });
});