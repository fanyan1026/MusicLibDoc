import { describe, expect, it } from "vitest";
import { shouldRedirectViewer } from "./App";

describe("只读访客隐藏路由重定向", () => {
  it("首屏权限未探明时不能把管理员踢走", () => {
    expect(shouldRedirectViewer(false, "unknown", "/dirs")).toBe(false);
    expect(shouldRedirectViewer(false, "admin", "/dirs")).toBe(false);
    expect(shouldRedirectViewer(false, "unknown", "/settings")).toBe(false);
  });

  it("管理员访问隐藏入口不重定向", () => {
    expect(shouldRedirectViewer(true, "admin", "/dirs")).toBe(false);
    expect(shouldRedirectViewer(true, "admin", "/settings")).toBe(false);
  });

  it("只读访客访问 /dirs 或 /settings 才重定向到专辑页", () => {
    expect(shouldRedirectViewer(true, "viewer", "/dirs")).toBe(true);
    expect(shouldRedirectViewer(true, "viewer", "/settings")).toBe(true);
    expect(shouldRedirectViewer(true, "viewer", "/albums")).toBe(false);
  });
});