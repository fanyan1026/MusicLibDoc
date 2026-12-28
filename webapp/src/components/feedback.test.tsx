// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Job } from "../api/types";
import { t } from "../i18n";
import { useAuth } from "../stores/auth";
import { useStatus } from "../stores/status";
import { useUi } from "../stores/ui";
import { JobBar } from "./feedback";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const runningJob: Job = {
  id: "job-1",
  title: "扫描曲库",
  kind: "scan",
  status: "running",
  progress: 2,
  total: 4,
  stage: "扫描中",
  message: "正在处理 03.flac",
};

beforeEach(() => {
  localStorage.clear();
  useUi.setState({ toasts: [] });
  useStatus.setState({ job: null, running: [runningJob], queued: [] });
  useAuth.setState({ role: "viewer", viewer: true, loaded: true });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useStatus.setState({ job: null, running: [], queued: [] });
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
  useUi.setState({ toasts: [] });
});

describe("JobBar 只读门控", () => {
  it("只读访客看到任务进度但看不到取消按钮，管理员才显示并可取消", async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => jsonResponse(200, { ok: true }));
    vi.stubGlobal("fetch", fetchMock);

    const { rerender } = render(<JobBar />);
    expect(screen.getByText("扫描曲库")).toBeTruthy();
    expect(screen.getByText("2/4 · 50%")).toBeTruthy();
    expect(screen.queryByRole("button", { name: t("ui.common.cancel") })).toBeNull();

    useAuth.setState({ role: "admin", viewer: false, loaded: true });
    rerender(<JobBar />);
    const cancel = screen.getByRole("button", { name: t("ui.common.cancel") });
    fireEvent.click(cancel);

    await waitFor(() => {
      expect(fetchMock.mock.calls.some(([u]) => String(u) === "/api/job/cancel")).toBe(true);
    });
    const cancelCall = fetchMock.mock.calls.find(([u]) => String(u) === "/api/job/cancel");
    expect(JSON.parse(String(cancelCall?.[1]?.body))).toEqual({ id: "job-1" });
  });
});