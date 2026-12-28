// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.hoisted(() => ({ get: vi.fn() }));
const library = vi.hoisted(() => ({ refresh: vi.fn() }));
const tools = vi.hoisted(() => ({
  intake: null as unknown,
  pending: null as unknown,
  loadPending: vi.fn(),
  loadIntake: vi.fn(),
}));
vi.mock("../api/client", () => ({ get: api.get }));
vi.mock("./library", () => ({ useLibrary: { getState: () => library } }));
vi.mock("./tools", () => ({ useTools: { getState: () => tools } }));

import type { Job } from "../api/types";
import { isScanJob, jobPercent, liveJob, useStatus } from "./status";

type Resolver = (value: unknown) => void;

function deferred() {
  let resolve: Resolver = () => undefined;
  const promise = new Promise((res) => {
    resolve = res as Resolver;
  });
  return { promise, resolve };
}

function job(id: string, status: string, kind = "scan", extra: Record<string, unknown> = {}) {
  return { id, status, kind, ...extra } as unknown as Job;
}

beforeEach(() => {
  vi.clearAllMocks();
  tools.intake = null;
  tools.pending = { items: [] };
  library.refresh.mockResolvedValue(undefined);
  tools.loadPending.mockResolvedValue(undefined);
  tools.loadIntake.mockResolvedValue(undefined);
  useStatus.getState().stop();
  useStatus.setState({ stats: {}, job: null, running: [], queued: [], online: true });
});

afterEach(() => {
  useStatus.getState().stop();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("状态选择器与进度计算", () => {
  it("liveJob 优先最后一个运行中/取消中的任务，否则回落到最近完成快照", () => {
    const done = job("done", "done");
    expect(liveJob({ job: null, running: [] })).toBeNull();
    expect(liveJob({ job: done, running: [] })).toBe(done);
    const r1 = job("r1", "running");
    const q1 = job("q1", "queued");
    const c1 = job("c1", "cancelling");
    expect(liveJob({ job: done, running: [r1, q1, c1] })).toBe(c1);
    expect(liveJob({ job: done, running: [q1] })).toBe(done);
  });

  it("isScanJob 只识别扫描、全自动与监听扫描", () => {
    expect(isScanJob(null)).toBe(false);
    expect(isScanJob(undefined)).toBe(false);
    expect(isScanJob(job("a", "running", "scan"))).toBe(true);
    expect(isScanJob(job("b", "running", "auto"))).toBe(true);
    expect(isScanJob(job("c", "running", "watchscan"))).toBe(true);
    expect(isScanJob(job("d", "running", "organize"))).toBe(false);
    expect(isScanJob({ id: "e", status: "running" } as unknown as Job)).toBe(false);
  });

  it("jobPercent 处理完成、缺总数、取整与越界裁剪", () => {
    expect(jobPercent(null)).toBe(0);
    expect(jobPercent(undefined)).toBe(0);
    expect(jobPercent(job("a", "done", "scan", { total: 10, progress: 2 }))).toBe(100);
    expect(jobPercent(job("b", "running", "scan", { total: 0, progress: 10 }))).toBe(0);
    expect(jobPercent(job("c", "running", "scan", { total: 3, progress: 2 }))).toBe(67);
    expect(jobPercent(job("d", "running", "scan", { total: 10, progress: 146 }))).toBe(100);
    expect(jobPercent(job("e", "running", "scan", { total: 10, progress: -5 }))).toBe(0);
  });
});

describe("useStatus 轮询刷新与失效", () => {
  it("刷新成功更新状态与在线标记，任务结束时按需刷新曲库和工具数据", async () => {
    api.get.mockResolvedValueOnce({
      stats: { tracks: 10 },
      job: job("j1", "done"),
      running: [job("r1", "running", "organize")],
      queued: [job("q1", "queued", "organize")],
    });
    await useStatus.getState().refresh();
    expect(api.get).toHaveBeenCalledWith("/api/status");
    expect(useStatus.getState().online).toBe(true);
    expect(useStatus.getState().stats).toEqual({ tracks: 10 });
    expect(useStatus.getState().running).toHaveLength(1);
    expect(useStatus.getState().queued).toHaveLength(1);
    expect(library.refresh).toHaveBeenCalledTimes(1);
    expect(library.refresh).toHaveBeenCalledWith({ tracks: 10 });
    expect(tools.loadPending).toHaveBeenCalledTimes(1);
    expect(tools.loadIntake).not.toHaveBeenCalled();

    // 同一个结束任务不重复触发失效；新的运行中任务只记录 id。
    tools.pending = null;
    api.get.mockResolvedValueOnce({ stats: { tracks: 10 }, job: job("j1", "done"), running: [], queued: [] });
    await useStatus.getState().refresh();
    expect(library.refresh).toHaveBeenCalledTimes(1);
    api.get.mockResolvedValueOnce({ stats: {}, job: job("j2", "running"), running: null, queued: null });
    await useStatus.getState().refresh();
    expect(useStatus.getState().running).toEqual([]);
    expect(library.refresh).toHaveBeenCalledTimes(1);

    tools.intake = { loaded: true };
    api.get.mockResolvedValueOnce({ stats: {}, job: job("j3", "failed") });
    await useStatus.getState().refresh();
    expect(library.refresh).toHaveBeenCalledTimes(2);
    expect(library.refresh).toHaveBeenLastCalledWith({});
    expect(tools.loadPending).toHaveBeenCalledTimes(1);
    expect(tools.loadIntake).toHaveBeenCalledTimes(1);

    // 缺省字段回落，状态接口异常仅标记离线。
    api.get.mockResolvedValueOnce({});
    await useStatus.getState().refresh();
    expect(useStatus.getState().stats).toEqual({});
    expect(useStatus.getState().job).toBeNull();
    api.get.mockRejectedValueOnce(new Error("网络错误"));
    await useStatus.getState().refresh();
    expect(useStatus.getState().online).toBe(false);
  });

  it("快照内容完全相同时不重复写 state，进度或在线状态变化才更新", async () => {
    const stats = { tracks: 3 };
    const runningJob = job("r1", "running", "scan", { progress: 1, total: 10, event_seq: 1 });
    api.get.mockResolvedValue({
      stats,
      job: job("d1", "done"),
      running: [runningJob],
      queued: [],
    });
    await useStatus.getState().refresh();
    const firstStats = useStatus.getState().stats;
    const firstJob = useStatus.getState().job;
    const firstRunning = useStatus.getState().running;
    const sub = vi.fn();
    const unsub = useStatus.subscribe(sub);

    // 同样内容的下一拍不应触发任何订阅更新，引用保持稳定。
    await useStatus.getState().refresh();
    expect(sub).not.toHaveBeenCalled();
    expect(useStatus.getState().stats).toBe(firstStats);
    expect(useStatus.getState().job).toBe(firstJob);
    expect(useStatus.getState().running).toBe(firstRunning);

    // 运行中任务进度变化必须更新。
    const progressed = job("r1", "running", "scan", { progress: 2, total: 10, event_seq: 2 });
    api.get.mockResolvedValueOnce({ stats, job: job("d1", "done"), running: [progressed], queued: [] });
    await useStatus.getState().refresh();
    expect(sub).toHaveBeenCalledTimes(1);
    expect(useStatus.getState().running[0].progress).toBe(2);

    // 进度/事件序号不变但日志追加：log_seq 变化必须更新，日志面板才能看到新行。
    const logged = job("r1", "running", "scan", {
      progress: 2,
      total: 10,
      event_seq: 2,
      log_seq: 2,
      logs: [{ m: "new log" }],
    });
    api.get.mockResolvedValueOnce({ stats, job: job("d1", "done"), running: [logged], queued: [] });
    await useStatus.getState().refresh();
    expect(sub).toHaveBeenCalledTimes(2);
    expect(useStatus.getState().running[0].logs).toEqual([{ m: "new log" }]);
    unsub();

    // 离线时即使数据相同，恢复也要把 online 改回 true。
    useStatus.setState({ online: false });
    const sub2 = vi.fn();
    const unsub2 = useStatus.subscribe(sub2);
    api.get.mockResolvedValueOnce({ stats, job: job("d1", "done"), running: [progressed], queued: [] });
    await useStatus.getState().refresh();
    expect(sub2).toHaveBeenCalledTimes(1);
    expect(useStatus.getState().online).toBe(true);
    unsub2();
  });

  it("并发刷新只接受最新响应，旧响应不覆盖在线状态和数据", async () => {
    const first = deferred();
    const second = deferred();
    api.get.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    const p1 = useStatus.getState().refresh();
    const p2 = useStatus.getState().refresh();
    second.resolve({ stats: { tracks: 2 }, running: [], queued: [] });
    await p2;
    first.resolve({ stats: { tracks: 1 }, running: [], queued: [] });
    await p1;
    expect(useStatus.getState().stats).toEqual({ tracks: 2 });
    expect(useStatus.getState().online).toBe(true);
  });

  it("start/stop 管理轮询定时器与页面可见性变化", async () => {
    vi.useFakeTimers();
    api.get.mockResolvedValue({ stats: {}, job: null, running: [job("r1", "running", "organize")], queued: [] });
    useStatus.setState({ online: false });
    useStatus.getState().start();
    await vi.advanceTimersByTimeAsync(0);
    expect(api.get).toHaveBeenCalledTimes(1);
    expect(vi.getTimerCount()).toBe(1);

    // 重复 start 不重复注册；活动状态 2 秒轮询一次。
    useStatus.getState().start();
    await vi.advanceTimersByTimeAsync(2000);
    expect(api.get.mock.calls.length).toBeGreaterThanOrEqual(2);

    // 页面隐藏时不轮询；恢复可见立即刷新并重新排程。
    Object.defineProperty(document, "hidden", { configurable: true, value: true });
    document.dispatchEvent(new Event("visibilitychange"));
    expect(vi.getTimerCount()).toBe(0);
    const calls = api.get.mock.calls.length;
    await vi.advanceTimersByTimeAsync(3000);
    expect(api.get.mock.calls.length).toBe(calls);
    Object.defineProperty(document, "hidden", { configurable: true, value: false });
    document.dispatchEvent(new Event("visibilitychange"));
    await vi.advanceTimersByTimeAsync(0);
    expect(api.get.mock.calls.length).toBe(calls + 1);
    expect(vi.getTimerCount()).toBe(1);

    // 无活动任务时进入空闲 6 秒轮询。
    api.get.mockResolvedValue({ stats: {}, job: null, running: [], queued: [] });
    await vi.advanceTimersByTimeAsync(2000);
    await vi.advanceTimersByTimeAsync(0);
    const idleStart = api.get.mock.calls.length;
    await vi.advanceTimersByTimeAsync(5999);
    expect(api.get.mock.calls.length).toBe(idleStart);
    await vi.advanceTimersByTimeAsync(1);
    expect(api.get.mock.calls.length).toBe(idleStart + 1);

    useStatus.getState().stop();
    expect(vi.getTimerCount()).toBe(0);
    document.dispatchEvent(new Event("visibilitychange"));
    await vi.advanceTimersByTimeAsync(10000);
    expect(vi.getTimerCount()).toBe(0);
  });
});