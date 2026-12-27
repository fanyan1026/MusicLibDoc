// @vitest-environment jsdom
import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.hoisted(() => ({ get: vi.fn() }));
vi.mock("../api/client", () => ({ get: api.get }));

import { useAuth, useCanWrite } from "./auth";

type Resolver = (value: unknown) => void;

function deferred() {
  let resolve: Resolver = () => undefined;
  let reject: (err: Error) => void = () => undefined;
  const promise = new Promise((res, rej) => {
    resolve = res as Resolver;
    reject = rej;
  });
  return { promise, resolve, reject };
}

beforeEach(() => {
  vi.clearAllMocks();
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("useAuth 只读访客身份探测", () => {
  it("初始按只读处理，健康探测返回管理员或访客时正确切换写权限", async () => {
    expect(useAuth.getState().role).toBe("unknown");
    expect(useAuth.getState().viewer).toBe(true);
    expect(useAuth.getState().canWrite()).toBe(false);
    const { result } = renderHook(() => useCanWrite());
    expect(result.current).toBe(false);

    api.get.mockResolvedValueOnce({ viewer: false });
    await act(async () => {
      await useAuth.getState().loadViewer();
    });
    expect(api.get).toHaveBeenCalledWith("/api/health");
    expect(useAuth.getState().role).toBe("admin");
    expect(useAuth.getState().viewer).toBe(false);
    expect(useAuth.getState().loaded).toBe(true);
    expect(useAuth.getState().canWrite()).toBe(true);
    expect(result.current).toBe(true);

    api.get.mockResolvedValueOnce({ viewer: true });
    await act(async () => {
      await useAuth.getState().loadViewer();
    });
    expect(useAuth.getState().role).toBe("viewer");
    expect(useAuth.getState().viewer).toBe(true);
    expect(useAuth.getState().loaded).toBe(true);
    expect(useAuth.getState().canWrite()).toBe(false);
    expect(result.current).toBe(false);

    api.get.mockResolvedValueOnce({});
    await act(async () => {
      await useAuth.getState().loadViewer();
    });
    expect(useAuth.getState().role).toBe("admin");
  });

  it("并发探测复用同一个在途请求", async () => {
    const pending = deferred();
    api.get.mockReturnValueOnce(pending.promise);
    const p1 = useAuth.getState().loadViewer();
    const p2 = useAuth.getState().loadViewer();
    expect(p1).toBe(p2);
    expect(api.get).toHaveBeenCalledTimes(1);
    pending.resolve({ viewer: false });
    await Promise.all([p1, p2]);
    expect(useAuth.getState().role).toBe("admin");
  });

  it("探测失败保持只读并按指数退避重试，成功后清空定时器", async () => {
    vi.useFakeTimers();
    api.get.mockRejectedValueOnce(new Error("网络不可达"));
    await useAuth.getState().loadViewer();
    expect(useAuth.getState().role).toBe("unknown");
    expect(useAuth.getState().viewer).toBe(true);
    expect(useAuth.getState().loaded).toBe(false);
    expect(api.get).toHaveBeenCalledTimes(1);

    // 连续失败时第一次 1 秒后重试，第二次失败后延迟翻倍到 2 秒。
    api.get.mockRejectedValueOnce(new Error("仍然不可达"));
    await vi.advanceTimersByTimeAsync(1000);
    expect(api.get).toHaveBeenCalledTimes(2);
    expect(useAuth.getState().role).toBe("unknown");

    api.get.mockResolvedValueOnce({ viewer: false });
    await vi.advanceTimersByTimeAsync(1999);
    expect(api.get).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(1);
    expect(api.get).toHaveBeenCalledTimes(3);
    expect(useAuth.getState().role).toBe("admin");
    expect(vi.getTimerCount()).toBe(0);

    await vi.advanceTimersByTimeAsync(60000);
    expect(api.get).toHaveBeenCalledTimes(3);

    // 成功后重试间隔恢复为 1 秒，再次失败会重新排程并成功收尾。
    api.get.mockRejectedValueOnce(new Error("再次失败"));
    await useAuth.getState().loadViewer();
    expect(useAuth.getState().role).toBe("unknown");
    api.get.mockResolvedValueOnce({ viewer: true });
    await vi.advanceTimersByTimeAsync(1000);
    expect(api.get).toHaveBeenCalledTimes(5);
    expect(useAuth.getState().role).toBe("viewer");
    expect(vi.getTimerCount()).toBe(0);
  });
});