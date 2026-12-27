import { afterEach, describe, expect, it, vi } from "vitest";
import { setLang } from "../i18n/legacy";
import { errorKind, get, post, waitJob } from "./client";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

afterEach(() => {
  setLang("zh-CN");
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

describe("API error localization", () => {
  it("waitJob 在途请求被取消时立即返回 null", async () => {
    const controller = new AbortController();
    let started = false;
    vi.stubGlobal(
      "fetch",
      vi.fn((_url: string, init?: RequestInit) => {
        started = true;
        return new Promise<Response>((_resolve, reject) => {
          init?.signal?.addEventListener("abort", () => reject(new DOMException("Aborted", "AbortError")), {
            once: true,
          });
        });
      }),
    );
    const pending = waitJob("job-1", 5000, controller.signal);
    await vi.waitFor(() => expect(started).toBe(true));
    controller.abort();
    await expect(pending).resolves.toBeNull();
  });
  it("业务错误按 code + detail_code 映射到英文明细，不透出后端中文", async () => {
    setLang("en");
    const fetchMock = vi.fn(async () => jsonResponse(400, {
      error: "歌词文件写入校验失败",
      code: "lyrics_write_failed",
      params: { detail: "校验失败", detail_code: "lrc_write_verify_failed", written: 12, read: 34 },
    }));
    vi.stubGlobal("fetch", fetchMock);

    await expect(post("/api/lrc/save", {})).rejects.toMatchObject({
      status: 400,
      code: "lyrics_write_failed",
      message: "The lyrics file did not match after writing (wrote 12 bytes, read back 34).",
    });
  });
  it("部分撤销 I/O 失败英文提示不回落成通用内部错误句", async () => {
    setLang("en");
    const fetchMock = vi.fn(async () => jsonResponse(500, {
      error: "撤销失败：撤销部分完成，但核对文件状态失败：open song.flac: permission denied",
      code: "intake_revert_partial_io",
      params: { detail: "撤销部分完成，但核对文件状态失败：open song.flac: permission denied", detail_code: "internal_error", retryable: true },
    }));
    vi.stubGlobal("fetch", fetchMock);

    const err = await post("/api/intake/revert", {}).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(Error);
    const message = (err as Error).message;
    expect(message).toContain("No files were deleted");
    expect(message).toContain("retry undo");
    expect(message).not.toContain("internal error");
  });
});

describe("错误处理分类 kind", () => {
  it("服务端给的 kind 挂在 ApiError 上，errorKind 可读", async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(409, { error: "整理任务忙", code: "organize_busy", kind: "transient" }),
    );
    vi.stubGlobal("fetch", fetchMock);

    const err = await post("/api/intake/move", {}).catch((e: unknown) => e);
    expect(err).toMatchObject({ status: 409, code: "organize_busy", kind: "transient" });
    expect(errorKind(err)).toBe("transient");
  });

  it("未登记分类或非法值时 kind 为 undefined，保持旧行为", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse(400, { error: "目标不在库内", code: "organize_target_outside_root" }))
      .mockResolvedValueOnce(jsonResponse(400, { error: "目标不在库内", code: "organize_target_outside_root", kind: "weird" }));
    vi.stubGlobal("fetch", fetchMock);

    const first = await post("/api/intake/move", {}).catch((e: unknown) => e);
    const second = await post("/api/intake/move", {}).catch((e: unknown) => e);
    expect(errorKind(first)).toBeUndefined();
    expect(errorKind(second)).toBeUndefined();
    expect(errorKind(new Error("boom"))).toBeUndefined();
  });
});
