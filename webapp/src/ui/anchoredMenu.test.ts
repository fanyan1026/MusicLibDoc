import { describe, expect, it } from "vitest";
import { placeAnchoredMenu } from "./anchoredMenu";

const vp = { w: 1436, h: 900 };

describe("placeAnchoredMenu", () => {
  it("按钮右对齐：菜单右边贴按钮右边", () => {
    const p = placeAnchoredMenu({ top: 15, bottom: 49, left: 1290, right: 1321 }, { w: 240, h: 132 }, vp);
    expect(p.left).toBe(1321 - 240);
    expect(p.top).toBe(49 + 6);
  });

  it("靠右边太近时夹进视口，不越出右边缘", () => {
    const p = placeAnchoredMenu({ top: 15, bottom: 49, left: 1400, right: 1430 }, { w: 240, h: 132 }, vp);
    expect(p.left).toBe(vp.w - 240 - 8);
    expect(p.left + 240).toBeLessThanOrEqual(vp.w);
  });

  it("下方放不下就翻到按钮上方", () => {
    const p = placeAnchoredMenu({ top: 760, bottom: 794, left: 600, right: 640 }, { w: 240, h: 132 }, vp);
    expect(p.top).toBe(760 - 132 - 6);
    expect(p.top).toBeGreaterThanOrEqual(8);
  });

  it("手机宽度下夹到左留白，且整体可见", () => {
    const p = placeAnchoredMenu({ top: 90, bottom: 124, left: 84, right: 116 }, { w: 240, h: 132 }, { w: 390, h: 844 });
    expect(p.left).toBe(8);
    expect(p.top + 132).toBeLessThanOrEqual(844 - 8);
  });
});
