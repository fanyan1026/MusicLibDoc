// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Track } from "../api/types";
import { t } from "../i18n";
import { useAuth } from "../stores/auth";
import { useLibrary } from "../stores/library";
import { useUi } from "../stores/ui";
import LosslessView from "./LosslessView";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function pageBody(overrides: Record<string, unknown> = {}) {
  const tracks = [
    {
      id: "t1",
      title: "真无损曲目",
      artist: "歌手甲",
      album_name: "专辑甲",
      path: "/music/a.flac",
      lossless: { level: "ok", cutoff_hz: 22050, eff_bits: 16 },
    },
    {
      id: "t2",
      title: "假无损曲目",
      artist: "歌手乙",
      album_name: "专辑乙",
      path: "/music/b.flac",
      issues: [{ code: "fake_lossless", level: "high" }],
    },
    {
      id: "t3",
      title: "未检测曲目",
      artist: "",
      album_name: "",
      path: "/music/c.flac",
    },
  ] as unknown as Track[];
  return {
    tracks,
    total: 3,
    skipped: 2,
    lossless_counts: { total: 5, real: 2, suspect: 1, fake: 1, unchecked: 1 },
    ...overrides,
  };
}

beforeEach(() => {
  localStorage.clear();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "admin", viewer: false, loaded: true });
  useLibrary.setState({ revision: 0 });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
  useLibrary.setState({ revision: 0 });
});

describe("LosslessView 无损检测", () => {
  it("加载曲目、汇总计数并展示损坏记录与各结论徽标", async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL) => jsonResponse(200, pageBody()));
    vi.stubGlobal("fetch", fetchMock);

    render(<LosslessView />);
    expect(await screen.findByText("真无损曲目")).toBeTruthy();
    expect(screen.getByText("假无损曲目")).toBeTruthy();
    expect(screen.getByText("未检测曲目")).toBeTruthy();
    expect(screen.getByText("5 首 · 无损 2 · 可疑 1 · 假无损 1 · 未检测 1")).toBeTruthy();
    expect(screen.getByText(t("ui.common.corrupted_records_were_skipped", { n: 2 }))).toBeTruthy();
    expect(screen.getByText(t("ui.common.lossless"))).toBeTruthy();
    expect(screen.getAllByText(t("ui.common.fake_lossless")).length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText(t("ui.common.not_checked"))).toBeTruthy();
    expect(screen.getByText("截止 22050 Hz")).toBeTruthy();
    expect(screen.getByText("有效 16 bit")).toBeTruthy();

    const url = String(fetchMock.mock.calls[0][0]);
    expect(url).toContain("/api/tracks/page?");
    expect(url).toContain("page=1");
    expect(url).toContain("page_size=100");
    expect(url).toContain("lossless=all");
    expect(url).toContain("with=lossless");
  });

  it("切换筛选与翻页会带对应参数重新请求", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("lossless=fake")) {
        return jsonResponse(200, pageBody({ tracks: [pageBody().tracks[1]], total: 100, lossless_counts: pageBody().lossless_counts }));
      }
      if (url.includes("page=2")) {
        return jsonResponse(200, pageBody({ tracks: [pageBody().tracks[2]], total: 101 }));
      }
      return jsonResponse(200, pageBody());
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<LosslessView />);
    await screen.findByText("真无损曲目");
    fireEvent.click(screen.getByRole("button", { name: "假无损 1" }));
    await waitFor(() => expect(fetchMock.mock.calls.some(([u]) => String(u).includes("lossless=fake"))).toBe(true));

    fireEvent.click(screen.getByRole("button", { name: "全部 5" }));
    await waitFor(() => expect(fetchMock.mock.calls.filter(([u]) => String(u).includes("lossless=all")).length).toBeGreaterThanOrEqual(2));
    // 第二次 all 请求返回 total=3 只有一页，重置筛选后改测分页前先返回 101 首的数据。
    expect(screen.queryByRole("button", { name: t("ui.common.next") })).toBeNull();
  });

  it("超过 100 首时显示分页并加载下一页", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("page=2")) {
        return jsonResponse(200, pageBody({ tracks: [{ ...pageBody().tracks[2], id: "p2", title: "第二页曲目" }], total: 101 }));
      }
      return jsonResponse(200, pageBody({ total: 101 }));
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<LosslessView />);
    expect(await screen.findByText("真无损曲目")).toBeTruthy();
    expect(screen.getByText("第 1 / 2 页")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.next") }));
    expect(await screen.findByText("第二页曲目")).toBeTruthy();
    expect(fetchMock.mock.calls.some(([u]) => String(u).includes("page=2"))).toBe(true);
  });

  it("刷新后总页数缩小时自动回到有效页，不再停在空结果页", async () => {
    let page2Requested = false;
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("page=2")) {
        page2Requested = true;
        return jsonResponse(200, pageBody({ tracks: [], total: 1 }));
      }
      if (page2Requested && url.includes("page=1")) {
        return jsonResponse(200, pageBody({ tracks: [pageBody().tracks[0]], total: 1 }));
      }
      return jsonResponse(200, pageBody({ total: 101 }));
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<LosslessView />);
    expect(await screen.findByText("真无损曲目")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.next") }));
    await waitFor(() => {
      const page1Calls = fetchMock.mock.calls.filter(([u]) => String(u).includes("page=1") && String(u).includes("lossless=all"));
      expect(page1Calls.length).toBeGreaterThanOrEqual(2);
    });
    expect(await screen.findByText("真无损曲目")).toBeTruthy();
    expect(screen.queryByText(t("ui.common.no_matching_tracks"))).toBeNull();
  });

  it("加载失败显示错误与重试入口，不会误报为空列表", async () => {
    let calls = 0;
    const fetchMock = vi.fn(async () => {
      calls += 1;
      if (calls === 1) return jsonResponse(500, { error: "曲库索引暂时不可用", code: "server" });
      return jsonResponse(200, pageBody());
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<LosslessView />);
    expect(await screen.findByRole("button", { name: t("ui.common.retry_query") })).toBeTruthy();
    expect(screen.queryByText(t("ui.common.no_matching_tracks"))).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.retry_query") }));
    expect(await screen.findByText("真无损曲目")).toBeTruthy();
    expect(calls).toBe(2);
  });

  it("重新检测提交 force 请求并显示结果提示；只读访客隐藏写操作", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/lossless" && init?.method === "POST") return jsonResponse(200, { ok: true });
      return jsonResponse(200, pageBody());
    });
    vi.stubGlobal("fetch", fetchMock);

    const { rerender } = render(<LosslessView />);
    await screen.findByText("真无损曲目");
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.re_check") }));
    await waitFor(() => {
      expect(fetchMock.mock.calls.some(([u]) => String(u) === "/api/lossless")).toBe(true);
    });
    const postCall = fetchMock.mock.calls.find(([u]) => String(u) === "/api/lossless");
    expect(JSON.parse(String(postCall?.[1]?.body))).toEqual({ force: true });
    await waitFor(() => {
      expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text.includes("已开始无损检测"))).toBe(true);
    });

    useAuth.setState({ role: "viewer", viewer: true, loaded: true });
    rerender(<LosslessView />);
    expect(screen.queryByRole("button", { name: t("ui.common.re_check") })).toBeNull();
    expect(screen.queryByRole("button", { name: t("ui.common.view_spectrum") })).toBeNull();
  });
});