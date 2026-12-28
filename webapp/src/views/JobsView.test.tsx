// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Job } from "../api/types";
import { t } from "../i18n";
import { useAuth } from "../stores/auth";
import { useStatus } from "../stores/status";
import { useUi } from "../stores/ui";
import JobsView from "./JobsView";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const auditItems = [
  {
    time: "2026-12-27 10:00:00",
    action_code: "scan_start",
    action: "扫描音乐库",
    target: "/music",
    status: 200,
    user: "admin",
  },
  {
    time: "2026-12-27 10:01:00",
    action_code: "scan_start",
    action: "扫描音乐库",
    target: "/music/bad",
    status: 500,
    user: "admin",
  },
];

function mockFetch(extra?: (url: string, init?: RequestInit) => Response | null) {
  return vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    const handled = extra?.(url, init);
    if (handled) return handled;
    if (url === "/api/jobs") return jsonResponse(200, { running: [], queued: [], scan_busy: false });
    if (url.startsWith("/api/audit")) return jsonResponse(200, { items: auditItems });
    if (url === "/api/status") return jsonResponse(200, { stats: {}, job: null, running: [], queued: [] });
    if (init?.method === "POST") return jsonResponse(200, { ok: true });
    return jsonResponse(200, {});
  });
}

function job(overrides: Record<string, unknown> = {}): Job {
  return {
    id: "j1",
    kind: "scan",
    title: "扫描音乐库",
    status: "done",
    progress: 10,
    total: 10,
    message: "扫描完成",
    ...overrides,
  } as unknown as Job;
}

beforeEach(() => {
  localStorage.clear();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "admin", viewer: false, loaded: true });
  useStatus.setState({ stats: {}, job: null, running: [], queued: [], online: true });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
  useStatus.setState({ stats: {}, job: null, running: [], queued: [], online: true });
});

describe("JobsView 任务列表", () => {
  it("无任务时显示空状态、排队与扫描状态，并展示操作记录", async () => {
    const fetchMock = mockFetch((url) => {
      if (url === "/api/jobs") {
        return jsonResponse(200, { running: [], queued: [{ id: "q1" }, { id: "q2" }], scan_busy: true });
      }
      return null;
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<JobsView />);
    expect(await screen.findByText(t("ui.common.no_tasks_now"))).toBeTruthy();
    expect(screen.getByText(t("ui.common.queued_scan", { state: "当前没有任务", queued: 2, scan: "进行中" }))).toBeTruthy();
    expect(await screen.findByText("/music")).toBeTruthy();
    expect(screen.getByText(t("ui.common.time"))).toBeTruthy();
    expect(screen.getByText(t("ui.common.success"))).toBeTruthy();
    expect(screen.getByText("500")).toBeTruthy();
    expect(screen.getAllByText("admin").length).toBe(2);
  });

  it("运行中任务展示进度、取消、日志展开，并提交取消请求", async () => {
    const running = job({
      id: "run-1",
      status: "running",
      progress: 5,
      total: 10,
      message: "正在扫描",
      logs: [{ l: "info", m: "开始扫描音乐库" }],
    });
    useStatus.setState({ job: null, running: [running], stats: {}, queued: [], online: true });
    const posts: Array<{ url: string; body: unknown }> = [];
    const fetchMock = mockFetch((url, init) => {
      if (init?.method === "POST" && url === "/api/job/cancel") {
        posts.push({ url, body: JSON.parse(String(init.body)) });
        return jsonResponse(200, { ok: true });
      }
      return null;
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<JobsView />);
    expect(screen.getByText(/有任务在跑 · 排队 0 个 · 扫描进行中/)).toBeTruthy();
    expect(screen.getByText("扫描音乐库")).toBeTruthy();
    expect(screen.getByText(/正在扫描/)).toBeTruthy();
    expect(document.querySelector(".progress .bar")?.getAttribute("style")).toContain("width: 50%");

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.view_log") }));
    expect(screen.getByText("开始扫描音乐库")).toBeTruthy();
    expect(screen.getByRole("button", { name: t("ui.common.hide_log") })).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.cancel") }));
    await waitFor(() => expect(posts.length).toBe(1));
    expect(posts[0]).toEqual({ url: "/api/job/cancel", body: { id: "run-1" } });
    expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text === "已请求取消")).toBe(true);
  });

  it("扫描大量缺失被拦截时需确认后强制应用结果；取消确认不提交", async () => {
    useStatus.setState({
      job: job({ status: "done", summary: { found: 1, previous: 10, drop_blocked: true } }),
      running: [],
      stats: {},
      queued: [],
      online: true,
    });
    const posts: Array<{ url: string; body: unknown }> = [];
    const fetchMock = mockFetch((url, init) => {
      if (init?.method === "POST" && url === "/api/scan") {
        posts.push({ url, body: JSON.parse(String(init.body)) });
        return jsonResponse(200, { id: "new-scan" });
      }
      return null;
    });
    vi.stubGlobal("fetch", fetchMock);
    const confirmSpy = vi.spyOn(window, "confirm").mockReturnValue(false);

    render(<JobsView />);
    expect(screen.getByRole("button", { name: t("ui.common.apply_this_result_anyway") })).toBeTruthy();
    expect(screen.getByText(/本次扫描仅找到 1 首（原有 10 首）/)).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.apply_this_result_anyway") }));
    expect(posts.length).toBe(0);

    confirmSpy.mockReturnValue(true);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.apply_this_result_anyway") }));
    await waitFor(() => expect(posts.length).toBe(1));
    expect(posts[0].body).toEqual({ bi: "std", full: false, force: true });
    expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text.includes("已开始扫描并强制应用结果"))).toBe(true);
  });

  it("完整扫描不完整时展示坏路径清单并允许确认强制恢复", async () => {
    useStatus.setState({
      job: job({
        id: "scan-bad",
        status: "done",
        summary: {
          force_recovery_required: true,
          skipped_dirs: ["/music/unreadable", "/music/offline"],
          skipped_dirs_total: 2,
          bad_roots: ["/music/offline"],
        },
      }),
      running: [],
      stats: {},
      queued: [],
      online: true,
    });
    const posts: Array<{ url: string; body: unknown }> = [];
    const fetchMock = mockFetch((url, init) => {
      if (init?.method === "POST" && url === "/api/scan") {
        posts.push({ url, body: JSON.parse(String(init.body)) });
        return jsonResponse(200, { id: "recover-scan" });
      }
      return null;
    });
    vi.stubGlobal("fetch", fetchMock);
    vi.spyOn(window, "confirm").mockReturnValue(true);

    render(<JobsView />);
    expect(screen.getByText(/完整扫描不完整（跳过\/读取失败目录 2 个）/)).toBeTruthy();
    expect(screen.getByText("/music/unreadable")).toBeTruthy();
    expect(screen.getAllByText("/music/offline").length).toBe(2);
    expect(document.querySelector('a[href*="/api/scan/skipped?job_id=scan-bad"]')).toBeTruthy();
    expect(screen.queryByRole("button", { name: t("ui.common.continue_scanning") })).toBeNull();
    expect(screen.queryByRole("button", { name: t("ui.common.rescan") })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.force_recover_library") }));
    await waitFor(() => expect(posts.length).toBe(1));
    expect(posts[0].body).toEqual({ bi: "std", full: true, force: false, force_recovery: true });
  });

  it("可重试任务按失败总数提供重试；取消后的扫描提供继续入口", async () => {
    const posts: Array<{ url: string; body: unknown }> = [];
    const fetchMock = mockFetch((url, init) => {
      if (init?.method === "POST") {
        posts.push({ url, body: JSON.parse(String(init.body)) });
        return jsonResponse(200, { ok: true });
      }
      return null;
    });
    vi.stubGlobal("fetch", fetchMock);

    useStatus.setState({
      job: job({ id: "fix-1", kind: "fix", title: "批量修复", status: "error", summary: { failed: ["a"], failed_total: 5 } }),
      running: [],
      stats: {},
      queued: [],
      online: true,
    });
    const { unmount } = render(<JobsView />);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.retry_failed_items") }));
    await waitFor(() => expect(posts.length).toBe(1));
    expect(posts[0]).toEqual({ url: "/api/job/retry", body: { id: "fix-1" } });
    unmount();

    posts.length = 0;
    useStatus.setState({
      job: job({ id: "scan-cancelled", kind: "scan", title: "扫描", status: "cancelled" }),
      running: [],
      stats: {},
      queued: [],
      online: true,
    });
    render(<JobsView />);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.continue_scanning") }));
    await waitFor(() => expect(posts.length).toBe(1));
    expect(posts[0]).toEqual({ url: "/api/job/resume", body: { id: "scan-cancelled" } });
  });

  it("扫描、全自动整理等快捷按钮提交正确接口与提示", async () => {
    const posts: Array<{ url: string; body: unknown }> = [];
    const fetchMock = mockFetch((url, init) => {
      if (init?.method === "POST") {
        posts.push({ url, body: JSON.parse(String(init.body)) });
        return jsonResponse(200, { ok: true });
      }
      return null;
    });
    vi.stubGlobal("fetch", fetchMock);
    vi.spyOn(window, "confirm").mockReturnValue(true);
    render(<JobsView />);
    await screen.findByText(t("ui.common.no_tasks_now"));

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.scan") }));
    await waitFor(() => expect(posts.length).toBe(1));
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.full_auto_organize") }));
    await waitFor(() => expect(posts.length).toBe(2));
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.check_new_changed") }));
    await waitFor(() => expect(posts.length).toBe(3));
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.force_rescan") }));
    await waitFor(() => expect(posts.length).toBe(4));
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.verify_lyrics") }));
    await waitFor(() => expect(posts.length).toBe(5));
    expect(posts.map((x) => x.url)).toEqual([
      "/api/scan",
      "/api/auto",
      "/api/auto-scrape",
      "/api/scan",
      "/api/verify",
    ]);
    expect(posts[3].body).toEqual({ bi: "std", full: true });
  });

  it("只读访客隐藏写操作和操作记录，也不请求审计接口", async () => {
    useAuth.setState({ role: "viewer", viewer: true, loaded: true });
    const fetchMock = mockFetch();
    vi.stubGlobal("fetch", fetchMock);

    render(<JobsView />);
    await screen.findByText(t("ui.common.no_tasks_now"));
    expect(screen.queryByRole("button", { name: t("ui.common.scan") })).toBeNull();
    expect(screen.queryByRole("button", { name: t("ui.common.full_auto_organize") })).toBeNull();
    expect(screen.queryByText(t("ui.common.activity_log"))).toBeNull();
    expect(fetchMock.mock.calls.some(([u]) => String(u).startsWith("/api/audit"))).toBe(false);
  });
});