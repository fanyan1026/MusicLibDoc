// @vitest-environment jsdom
import { afterEach, describe, expect, it } from "vitest";
import { currentLang, formatText, initI18n, setLang, t, trApi, trApiParams, trAuditAction, trIssue } from "./index";

afterEach(() => {
  setLang("zh-CN");
  document.documentElement.lang = "";
});

describe("i18n 运行时入口", () => {
  it("中文模式按原样格式化，英文模式按语义 key 翻译并保留前后空白", () => {
    setLang("zh-CN");
    expect(currentLang()).toBe("zh-CN");
    expect(t("ui.pending.tracks_ready_conflicts_confirm", { total: 3, ready: 2, conflicts: 1, uncertain: 0 })).toBe(
      "共 3 首 · 可直接入库 2 · 冲突 1 · 需确认 0",
    );
    expect(t("ui.common.tracks", {})).toBe("{n} 首");
    expect(t("ui.albums.albums_2")).toBe("乐库专辑");
    expect(initI18n()).toBe("zh-CN");
    expect(document.documentElement.lang).toBe("zh-CN");

    setLang("en");
    expect(currentLang()).toBe("en");
    expect(t("ui.albums.albums_2")).toBe("Albums");
    expect(t("ui.pending.tracks_ready_conflicts_confirm", { total: 3, ready: 2, conflicts: 1, uncertain: 0 })).toBe(
      "3 tracks · ready 2 · conflicts 1 · confirm 0",
    );
    expect(t("ui.albums.selected_albums", { n: 5 })).toBe(" · 5 selected");
    expect(t("ui.common.tracks", {})).toBe("{n} tracks");
    expect(initI18n()).toBe("en");
    expect(document.documentElement.lang).toBe("en");
  });

  it("formatText 保留未提供的占位符，并按名称替换全部同名占位符", () => {
    expect(formatText("{a} + {a} = {b}", { a: 1, b: 2 })).toBe("1 + 1 = 2");
    expect(formatText("{a} {b}", { a: "x" })).toBe("x {b}");
    expect(formatText("plain")).toBe("plain");
    expect(formatText("{a}", { a: null })).toBe("{a}");
    expect(formatText("{a}", { a: 0 })).toBe("0");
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

  it("trApiParams 在仅有 detail_code 时也填充模板需要的 detail/detail_text", () => {
    setLang("en");
    const internal = trApiParams({ dir: "Music", detail_code: "internal_error" });
    expect(internal.detail).toBe("The operation failed because of an internal error. Check the server or task log for details.");
    expect(internal.detail_text).toBe(internal.detail);
    expect(trApi({ code: "cue_dir_resolve_failed", params: { dir: "Music", detail_code: "internal_error" } })).toBe(
      `Cannot resolve directory: Music: ${internal.detail}`,
    );
    expect(trApi({ code: "tracks_query_failed", params: { detail_code: "internal_error" } })).toBe(
      `Failed to load the track page: ${internal.detail}`,
    );
    expect(trApi({ code: "intake_ledger_unavailable", params: { detail_code: "internal_error" } })).toBe(
      `The intake ledger is unavailable: ${internal.detail}`,
    );
    expect(trApi({ code: "audio_read_denied_viewer" })).toBe(
      "The app account cannot read this audio file. Ask the administrator to check the app's directory permissions for the music library.",
    );
    expect(trApi({ code: "cue_target_is_source", params: { track: 2, file: "a.flac" } })).toBe(
      "Track 2 would overwrite the source audio file (a.flac). The operation was refused; choose another output directory or rename the track.",
    );
  });
});