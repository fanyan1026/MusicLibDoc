// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { useAuth } from "../../stores/auth";
import { UpdatePanel } from "./Panels";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

beforeEach(() => {
  useAuth.setState({ role: "admin", viewer: false, loaded: true });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
});

function mockUpdate(projectUrl: string) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => jsonResponse(200, { project_url: projectUrl, message: "checked" })),
  );
}

describe("UpdatePanel 外链过滤", () => {
  it("拒绝 javascript: 等非 http(s) 项目地址", async () => {
    mockUpdate("javascript:alert(1)");
    render(<UpdatePanel version="2.3.21" />);
    await screen.findByText("checked");
    expect(document.querySelector('a[href^="javascript:"]')).toBeNull();
    expect(screen.queryByRole("link", { name: t("ui.common.project_url") })).toBeNull();
  });

  it("正常 http(s) 项目地址仍可点击打开", async () => {
    mockUpdate("https://example.com/musiclibdoc");
    render(<UpdatePanel version="2.3.21" />);
    const link = await screen.findByRole("link", { name: t("ui.common.project_url") });
    expect(link.getAttribute("href")).toBe("https://example.com/musiclibdoc");
    await waitFor(() => expect(link).toBeTruthy());
  });
});