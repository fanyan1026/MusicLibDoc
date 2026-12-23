import { describe, expect, it } from "vitest";
import { shouldRedirectDirs } from "./App";

describe("/dirs 路由权限重定向", () => {
  it("首屏权限未探明时不能把管理员踢走", () => {
    expect(shouldRedirectDirs(false, "unknown", "/dirs")).toBe(false);
    expect(shouldRedirectDirs(false, "admin", "/dirs")).toBe(false);
  });

  it("管理员访问 /dirs 不重定向", () => {
    expect(shouldRedirectDirs(true, "admin", "/dirs")).toBe(false);
  });

  it("只读访客访问 /dirs 才重定向到专辑页", () => {
    expect(shouldRedirectDirs(true, "viewer", "/dirs")).toBe(true);
    expect(shouldRedirectDirs(true, "viewer", "/albums")).toBe(false);
  });
});