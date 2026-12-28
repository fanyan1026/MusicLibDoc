// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { t } from "../i18n";
import { useLibrary } from "../stores/library";
import { useAuth } from "../stores/auth";
import StatsView from "./StatsView";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useLibrary.setState({ albums: [], stats: {}, revision: 0 });
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
});

describe("StatsView 加载失败", () => {
  it("显示错误提示，点重试后重新请求并恢复统计", async () => {
    let calls = 0;
    const fetchMock = vi.fn(async () => {
      calls += 1;
      if (calls === 1) return jsonResponse(500, { error: "统计服务暂时不可用", code: "stats_failed" });
      return jsonResponse(200, {
        total: 3,
        categories: [{ label: "pop", n: 1 }],
        by_status: { ok: 2 },
        issues: [],
        artists: [{ label: "歌手", n: 1 }],
        formats: [{ label: "FLAC", n: 1 }],
        duration: 120,
      });
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<StatsView />);
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("统计服务暂时不可用");
    expect(fetchMock).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.retry") }));
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(screen.getByText(t("ui.common.library_stats"))).toBeTruthy();
  });

  it("批量修复提交中重复点击只发一次请求", async () => {
    useAuth.setState({ role: "admin", viewer: false, loaded: true });
    const posts: string[] = [];
    let release: () => void = () => {};
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method || "GET").toUpperCase();
      if (url.includes("/api/library/stats")) {
        return jsonResponse(200, {
          total: 1,
          issues: [{ code: "missing_lyric", label: "缺歌词", level: "major", n: 1 }],
          by_status: { ok: 1 },
        });
      }
      if (url === "/api/fix/quick" && method === "POST") {
        posts.push(url);
        await gate;
        return jsonResponse(200, { ok: true });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);
    vi.spyOn(window, "confirm").mockReturnValue(true);

    render(<StatsView />);
    const btn = (await screen.findByRole("button", { name: t("ui.common.fix_all_by_issue_type") })) as HTMLButtonElement;
    fireEvent.click(btn);
    fireEvent.click(btn);
    await waitFor(() => expect(posts.length).toBe(1));
    expect(btn.disabled).toBe(true);
    release();
    await waitFor(() => expect(btn.disabled).toBe(false));
    expect(posts.length).toBe(1);
  });
});
