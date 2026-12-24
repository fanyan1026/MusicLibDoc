// @vitest-environment jsdom
import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { isJobActive } from "../api/types";
import { useJob } from "./hooks";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function Probe({ id }: { id: string }) {
  const { job, error } = useJob(id);
  return <div data-testid="state">{job?.status || error || "waiting"}</div>;
}

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("useJob 轮询重试策略", () => {
  it("404 等永久错误直接停住，不再退避重试", async () => {
    vi.useFakeTimers();
    const fetchMock = vi.fn(async () => jsonResponse(404, { error: "任务不存在", code: "job_not_found" }));
    vi.stubGlobal("fetch", fetchMock);

    render(<Probe id="gone" />);
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(screen.getByTestId("state").textContent).toContain("任务不存在");
    expect(fetchMock).toHaveBeenCalledTimes(1);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(6000);
    });
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("5xx 瞬时错误仍按退避重试", async () => {
    vi.useFakeTimers();
    const fetchMock = vi.fn(async () => jsonResponse(500, { error: "服务端异常", code: "server" }));
    vi.stubGlobal("fetch", fetchMock);

    render(<Probe id="busy" />);
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(fetchMock).toHaveBeenCalledTimes(1);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(2000);
    });
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });
});

describe("isJobActive", () => {
  it("运行中、排队与正在停止都算活动任务", () => {
    expect(isJobActive("running")).toBe(true);
    expect(isJobActive("queued")).toBe(true);
    expect(isJobActive("cancelling")).toBe(true);
    expect(isJobActive("done")).toBe(false);
    expect(isJobActive("cancelled")).toBe(false);
    expect(isJobActive(null)).toBe(false);
    expect(isJobActive(undefined)).toBe(false);
  });
});
