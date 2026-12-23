import { afterEach, describe, expect, it, vi } from "vitest";
import { get } from "./client";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("GET retry policy", () => {
  it("超时不自动重试，避免一次 45 秒超时被放大成约 90 秒", async () => {
    const fetchMock = vi.fn((_url: string, init?: RequestInit) => {
      return new Promise<Response>((_resolve, reject) => {
        const signal = init?.signal;
        if (signal?.aborted) {
          reject(new DOMException("Aborted", "AbortError"));
          return;
        }
        signal?.addEventListener("abort", () => reject(new DOMException("Aborted", "AbortError")));
      });
    });
    vi.stubGlobal("fetch", fetchMock);

    await expect(get("/api/slow", undefined, 20)).rejects.toMatchObject({ status: 0, code: "timeout" });
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("网络错误仍自动重试一次", async () => {
    const fetchMock = vi.fn().mockRejectedValue(new TypeError("fetch failed"));
    vi.stubGlobal("fetch", fetchMock);

    await expect(get("/api/tracks")).rejects.toMatchObject({ status: 0, code: "network" });
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it("网关 502 仍自动重试一次并返回第二次结果", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse(502, { error: "bad gateway" }))
      .mockResolvedValueOnce(jsonResponse(200, { ok: true }));
    vi.stubGlobal("fetch", fetchMock);

    await expect(get<{ ok: boolean }>("/api/tracks")).resolves.toEqual({ ok: true });
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });
});