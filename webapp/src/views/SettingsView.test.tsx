// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Config } from "../api/types";
import { t } from "../i18n";
import { useAuth } from "../stores/auth";
import { useLibrary } from "../stores/library";
import { useUi } from "../stores/ui";
import SettingsView from "./SettingsView";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const baseConfig = {
  music_dirs: ["/old/music"],
  exclude_dirs: [],
  skip_hidden: true,
  organize: {},
  providers: {},
  notify: {},
  net: {},
  auto_scrape: {},
  watch: {},
  lrclib: {},
} as Config;

beforeEach(() => {
  localStorage.clear();
  useAuth.setState({ role: "admin", viewer: false, loaded: true });
  useLibrary.setState({ config: baseConfig });
  useUi.setState({ toasts: [] });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
  useLibrary.setState({ config: null });
  useUi.setState({ toasts: [] });
});

describe("SettingsView 交互", () => {
  it("修改音乐库目录后保存本段，POST 载荷只包含本段字段", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method || "GET").toUpperCase();
      if (url === "/api/health") return jsonResponse(200, { version: "2.3.21", viewer: false });
      if (url === "/api/organize/style") return jsonResponse(200, { presets: [], detected: null });
      if (url === "/api/config" && method === "GET") return jsonResponse(200, baseConfig);
      if (url === "/api/config" && method === "POST") return jsonResponse(200, { ok: true });
      if (url === "/api/sources") return jsonResponse(200, { list: [] });
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<SettingsView />);
    await screen.findByText(t("ui.common.settings"));
    const dirs = screen.getAllByLabelText(/音乐库目录/).find((el) => el.tagName === "TEXTAREA") as HTMLTextAreaElement | undefined;
    expect(dirs).toBeTruthy();
    fireEvent.change(dirs as HTMLTextAreaElement, { target: { value: "/music/a\n\n /music/b " } });

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.save_music_library") }));
    await waitFor(() => {
      expect(fetchMock.mock.calls.some(([u, i]) => String(u) === "/api/config" && i?.method === "POST")).toBe(true);
    });
    const postCall = fetchMock.mock.calls.find(([u, i]) => String(u) === "/api/config" && i?.method === "POST");
    expect(JSON.parse(String(postCall?.[1]?.body))).toEqual({
      music_dirs: ["/music/a", "/music/b"],
      allowed_symlink_dirs: [],
      exclude_dirs: [],
      skip_hidden: true,
    });
  });

  it("只读访客不渲染设置页任何表单", async () => {
    useAuth.setState({ role: "viewer", viewer: true, loaded: true });
    vi.stubGlobal("fetch", vi.fn(async () => jsonResponse(200, { version: "2.3.21" })));

    render(<SettingsView />);
    expect(screen.queryByText(t("ui.common.settings"))).toBeNull();
    expect(screen.queryByRole("button", { name: t("ui.common.save_all") })).toBeNull();
    expect(screen.queryByRole("button", { name: t("ui.common.save_music_library") })).toBeNull();
  });
});