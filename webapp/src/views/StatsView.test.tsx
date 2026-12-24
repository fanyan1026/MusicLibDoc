// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { t } from "../i18n";
import { useLibrary } from "../stores/library";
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

    fireEvent.click(screen.getByRole("button", { name: t("重试") }));
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(screen.getByText(t("入库统计"))).toBeTruthy();
  });
});
