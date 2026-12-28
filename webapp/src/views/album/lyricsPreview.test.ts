import { describe, expect, it } from "vitest";
import { PV_PICKABLE, pvLines, pvMeta, pvPct } from "./lyricsPreview";

describe("lyricsPreview 歌词对比工具", () => {
  it("百分比按四舍五入换算，异常值回落为 0", () => {
    expect(pvPct(0.856)).toBe("86%");
    expect(pvPct(1)).toBe("100%");
    expect(pvPct(undefined)).toBe("0%");
    expect(pvPct("bad")).toBe("0%");
  });

  it("按 action 与 diff 生成结论标签", () => {
    expect(PV_PICKABLE).toEqual(["download", "cover", "skip"]);
    expect(pvMeta({ id: "a", action: "download" })).toMatchObject({ label: "缺歌词", labelKey: "ui.common.no_lyrics", kind: "ok" });
    expect(pvMeta({ id: "a", action: "cover", diff: { upgrade: true } })).toMatchObject({ label: "补时间轴", labelKey: "ui.album_preview_modal.add_timing", kind: "warn" });
    expect(pvMeta({ id: "a", action: "cover" })).toMatchObject({ label: "差异大", labelKey: "ui.album_preview_modal.big_difference", kind: "bad" });
    expect(pvMeta({ id: "a", action: "skip" })).toMatchObject({ label: "差异小", labelKey: "ui.album_preview_modal.small_difference", kind: "muted" });
    expect(pvMeta({ id: "a", action: "locked" })).toMatchObject({ label: "锁定", labelKey: "ui.album_preview_modal.locked", kind: "warn" });
    expect(pvMeta({ id: "a", action: "instrumental" })).toMatchObject({ label: "纯音乐", labelKey: "ui.common.instrumental", kind: "muted" });
    expect(pvMeta({ id: "a", action: "no_slot" })).toMatchObject({ label: "无槽位", labelKey: "ui.album_preview_modal.no_slot", kind: "muted" });
    expect(pvMeta({ id: "a", action: "no_candidate" })).toMatchObject({ label: "无候选", labelKey: "ui.album_preview_modal.no_candidate", kind: "muted" });
    expect(pvMeta({ id: "a", action: "custom" })).toMatchObject({ label: "custom", kind: "muted" });
    expect(pvMeta({ id: "a", action: "custom" }).labelKey).toBeUndefined();
    expect(pvMeta({ id: "a" })).toMatchObject({ label: "未知", labelKey: "ui.common.unknown", kind: "muted" });
  });

  it("有 LRC 时间轴时解析时间列并补齐毫秒位", () => {
    const lines = pvLines("[01:02.5]第一行\n[1:02:345]第二行\r\n\n[00:10]第三行");
    expect(lines).toEqual([
      { time: "01:02.500", body: "第一行", timed: true },
      { time: "01:02.345", body: "第二行", timed: true },
      { time: "00:10.000", body: "第三行", timed: true },
    ]);
  });

  it("纯文本歌词用行号占位，空文本返回空数组", () => {
    expect(pvLines("第一句\n\n第二句")).toEqual([
      { time: "#01", body: "第一句", timed: false },
      { time: "#02", body: "第二句", timed: false },
    ]);
    expect(pvLines(undefined)).toEqual([]);
    expect(pvLines("  \n ")).toEqual([]);
  });
});