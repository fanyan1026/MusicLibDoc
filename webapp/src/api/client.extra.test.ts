// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { setLang } from "../i18n";
import { api, apiUrl, errorKind, get, getText, jobVerdict, mediaUrl, post, waitJob } from "./client";

function jsonResponse(status: number, body: unknown, contentType = "application/json"): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": contentType },
  });
}

afterEach(() => {
  setLang("zh-CN");
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("请求层基础封装与 URL", () => {
  it("apiUrl/mediaUrl 处理空值、站内路径与外链", () => {
    expect(apiUrl("/api/x")).toBe("/api/x");
    expect(mediaUrl(undefined)).toBe("");
    expect(mediaUrl(null)).toBe("");
    expect(mediaUrl("/cover/1.jpg")).toBe("/cover/1.jpg");
    expect(mediaUrl("https://example.com/a.jpg")).toBe("https://example.com/a.jpg");
  });

  it("post 默认发送空对象 body，api 支持 GET/DELETE 与自定义方法", async () => {
    const fetchMock = vi.fn(async () => jsonResponse(200, { ok: true }));
    vi.stubGlobal("fetch", fetchMock);

    await post("/api/a", undefined);
    expect(fetchMock).toHaveBeenLastCalledWith(
      "/api/a",
      expect.objectContaining({ method: "POST", body: "{}" }),
    );
    await post("/api/b", { x: 1 });
    expect(fetchMock).toHaveBeenLastCalledWith(
      "/api/b",
      expect.objectContaining({ method: "POST", body: JSON.stringify({ x: 1 }) }),
    );
    await get("/api/c");
    expect(fetchMock).toHaveBeenLastCalledWith(
      "/api/c",
      expect.objectContaining({ method: "GET" }),
    );
    await api("/api/d", { method: "DELETE" });
    const deleteCall = fetchMock.mock.calls[fetchMock.mock.calls.length - 1] as unknown[];
    expect(deleteCall[1]).toMatchObject({ method: "DELETE" });
    expect((deleteCall[1] as RequestInit).body).toBeUndefined();
  });

  it("200 但返回 HTML 非 JSON 时拒绝，不把网关错误页当成成功对象", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response("<html>login</html>", { status: 200, headers: { "Content-Type": "text/html" } })),
    );
    await expect(get("/api/tracks")).rejects.toMatchObject({
      status: 200,
      code: "bad_response",
      message: "服务返回了非 JSON 响应（HTTP 200）：/api/tracks",
    });
  });

  it("JSON 正文解析失败且状态非 2xx 时按状态给出兜底错误", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response("not-json", { status: 500, headers: { "Content-Type": "application/json" } })),
    );
    await expect(get("/api/tracks")).rejects.toMatchObject({
      status: 500,
      code: "server",
      message: "服务端出错（HTTP 500）：/api/tracks",
    });
  });

  it("500 无 error 字段给出通用文案；有 error 无 code 时透传服务端文案", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse(500, {}))
      .mockResolvedValueOnce(jsonResponse(500, { error: "数据库连接失败" }));
    vi.stubGlobal("fetch", fetchMock);
    await expect(post("/api/a", {})).rejects.toMatchObject({
      status: 500,
      code: "server",
      message: "服务端出错（HTTP 500）：/api/a",
    });
    await expect(post("/api/b", {})).rejects.toMatchObject({
      status: 500,
      message: "数据库连接失败",
    });
  });

  it("4xx 非字符串 error 兜底为 HTTP 状态码，且 401 会跳登录并抛未登录错误", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse(400, { error: 123 }))
      .mockResolvedValueOnce(jsonResponse(401, {}));
    vi.stubGlobal("fetch", fetchMock);
    await expect(post("/api/a", {})).rejects.toMatchObject({ status: 400, code: "" });
    await expect(post("/api/auth", {})).rejects.toMatchObject({
      status: 401,
      code: "unauthorized",
      message: "未登录或登录已过期",
    });
  });

  it("调用方 signal 已取消时直接返回 aborted，不自动重试", async () => {
    const ac = new AbortController();
    ac.abort();
    const fetchMock = vi.fn((_url: string, init?: RequestInit) => {
      return new Promise<Response>((_resolve, reject) => {
        if (init?.signal?.aborted) reject(new DOMException("Aborted", "AbortError"));
        else init?.signal?.addEventListener("abort", () => reject(new DOMException("Aborted", "AbortError")));
      });
    });
    vi.stubGlobal("fetch", fetchMock);
    await expect(get("/api/slow", ac.signal)).rejects.toMatchObject({
      status: 0,
      code: "aborted",
      message: "请求已取消",
    });
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("显示允许超时重试时，第一次超时后等 500ms 再请求一次", async () => {
    vi.useFakeTimers();
    let calls = 0;
    const fetchMock = vi.fn((_url: string, init?: RequestInit) => {
      calls += 1;
      return new Promise<Response>((_resolve, reject) => {
        const signal = init?.signal;
        const onAbort = () => reject(new DOMException("Aborted", "AbortError"));
        if (signal?.aborted) onAbort();
        else signal?.addEventListener("abort", onAbort, { once: true });
      });
    });
    vi.stubGlobal("fetch", fetchMock);
    const pending = get("/api/slow", undefined, 20, true).catch((e: unknown) => e);
    await vi.advanceTimersByTimeAsync(20);
    expect(calls).toBe(1);
    await vi.advanceTimersByTimeAsync(500);
    expect(calls).toBe(2);
    await vi.advanceTimersByTimeAsync(20);
    await expect(pending).resolves.toMatchObject({ status: 0, code: "timeout" });
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it("超时重试等待期间调用方取消，则不再发第二次请求并返回 aborted", async () => {
    vi.useFakeTimers();
    const ac = new AbortController();
    const fetchMock = vi.fn((_url: string, init?: RequestInit) => {
      return new Promise<Response>((_resolve, reject) => {
        const signal = init?.signal;
        const onAbort = () => reject(new DOMException("Aborted", "AbortError"));
        if (signal?.aborted) onAbort();
        else signal?.addEventListener("abort", onAbort, { once: true });
      });
    });
    vi.stubGlobal("fetch", fetchMock);
    const pending = get("/api/slow", ac.signal, 20, true).catch((e: unknown) => e);
    await vi.advanceTimersByTimeAsync(20);
    ac.abort();
    await vi.advanceTimersByTimeAsync(500);
    await expect(pending).resolves.toMatchObject({ status: 0, code: "aborted" });
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("503 响应携带 kind 时可直接读取处理分类", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => jsonResponse(503, { error: "忙碌", code: "busy", kind: "manual" })),
    );
    const err = await post("/api/x", {}).catch((e: unknown) => e);
    expect(errorKind(err)).toBe("manual");
  });
});

describe("getText 纯文本接口", () => {
  it("成功返回正文；非 2xx 给出 text 分类错误", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(new Response("tracks=10", { status: 200, headers: { "Content-Type": "text/plain" } }))
      .mockResolvedValueOnce(new Response("denied", { status: 500 }));
    vi.stubGlobal("fetch", fetchMock);
    await expect(getText("/api/diag/cover")).resolves.toBe("tracks=10");
    await expect(getText("/api/diag/cover")).rejects.toMatchObject({
      status: 500,
      code: "text",
      message: "服务端出错（HTTP 500）：/api/diag/cover",
    });
  });

  it("非 2xx JSON 错误体解析错误码、参数、kind 并按当前语言本地化", async () => {
    setLang("en");
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        jsonResponse(400, {
          error: "歌词文件写入校验失败",
          code: "lyrics_write_failed",
          params: { detail: "校验失败", detail_code: "lrc_write_verify_failed", written: 12, read: 34 },
          kind: "manual",
        }),
      ),
    );
    await expect(getText("/api/diag/cover")).rejects.toMatchObject({
      status: 400,
      code: "lyrics_write_failed",
      message: "The lyrics file did not match after writing (wrote 12 bytes, read back 34).",
      kind: "manual",
    });
  });

  it("401 拒绝；读取正文抛错归类为网络错误；读取正文超时归类为 timeout", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse(401, {}))
      .mockResolvedValueOnce({
        ok: true,
        status: 200,
        text: async () => {
          throw new Error("read fail");
        },
      })
      .mockResolvedValueOnce({
        ok: true,
        status: 200,
        text: async () => {
          throw new Error("late");
        },
      });
    vi.stubGlobal("fetch", fetchMock);
    await expect(getText("/api/x")).rejects.toMatchObject({ status: 401, code: "unauthorized" });
    await expect(getText("/api/x")).rejects.toMatchObject({
      status: 0,
      code: "network",
      message: "连不上服务：/api/x（read fail）",
    });

    // 慢响应体读取触发超时：正文卡住时由 45 秒保护中断。
    vi.useFakeTimers();
    const slowFetch = vi.fn(async (_url: string, init?: RequestInit) => ({
      ok: true,
      status: 200,
      text: () =>
        new Promise<string>((_resolve, reject) => {
          init?.signal?.addEventListener("abort", () => reject(new DOMException("Aborted", "AbortError")));
        }),
    }));
    vi.stubGlobal("fetch", slowFetch);
    const pending = getText("/api/slow").catch((e: unknown) => e);
    await vi.advanceTimersByTimeAsync(45000);
    await expect(pending).resolves.toMatchObject({ status: 0, code: "timeout" });
  });

  it("调用方 signal 已取消时返回 aborted", async () => {
    const ac = new AbortController();
    ac.abort();
    vi.stubGlobal(
      "fetch",
      vi.fn((_url: string, init?: RequestInit) => {
        if (init?.signal?.aborted) return Promise.reject(new DOMException("Aborted", "AbortError"));
        return Promise.resolve(new Response("ok"));
      }),
    );
    await expect(getText("/api/x", ac.signal)).rejects.toMatchObject({
      status: 0,
      code: "aborted",
      message: "请求已取消",
    });
  });
});

describe("waitJob 轮询与 jobVerdict", () => {
  it("waitJob 已完成任务直接返回；timeoutMs=0 或 signal 已取消立即返回 null", async () => {
    const fetchMock = vi.fn(async () => jsonResponse(200, { id: "j1", status: "done", summary: {} }));
    vi.stubGlobal("fetch", fetchMock);
    await expect(waitJob("job-1")).resolves.toMatchObject({ status: "done" });
    expect(fetchMock).toHaveBeenCalledWith("/api/job?id=job-1", expect.anything());

    fetchMock.mockClear();
    await expect(waitJob("job-2", 0)).resolves.toBeNull();
    const ac = new AbortController();
    ac.abort();
    await expect(waitJob("job-3", 5000, ac.signal)).resolves.toBeNull();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("waitJob 遇到 running 等待 800ms 后继续轮询直到终态；轮询期间取消返回 null", async () => {
    vi.useFakeTimers();
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse(200, { id: "j1", status: "running" }))
      .mockResolvedValueOnce(jsonResponse(200, { id: "j1", status: "failed" }));
    vi.stubGlobal("fetch", fetchMock);
    const pending = waitJob("job-1", 60000);
    await vi.advanceTimersByTimeAsync(0);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(800);
    await expect(pending).resolves.toMatchObject({ status: "failed" });
    expect(fetchMock).toHaveBeenCalledTimes(2);

    // 轮询等待期间取消：等待被立即唤醒并在下一轮循环返回 null。
    const ac = new AbortController();
    const runningFetch = vi.fn(async () => jsonResponse(200, { id: "j2", status: "running" }));
    vi.stubGlobal("fetch", runningFetch);
    const waiting = waitJob("job-2", 60000, ac.signal);
    await vi.advanceTimersByTimeAsync(0);
    expect(runningFetch).toHaveBeenCalledTimes(1);
    ac.abort();
    await expect(waiting).resolves.toBeNull();
    expect(runningFetch).toHaveBeenCalledTimes(1);
  });

  it("waitJob 非终态的 error/cancelled 也会结束；请求错误向上抛", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => jsonResponse(200, { id: "j", status: "error" })),
    );
    await expect(waitJob("j")).resolves.toMatchObject({ status: "error" });
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => jsonResponse(200, { id: "j", status: "cancelled" })),
    );
    await expect(waitJob("j")).resolves.toMatchObject({ status: "cancelled" });
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => jsonResponse(500, { error: "任务接口坏了" })),
    );
    await expect(waitJob("j")).rejects.toMatchObject({ status: 500, message: "任务接口坏了" });
  });

  it("jobVerdict 覆盖空结果、失败原因、成功/部分成功与英文括号", () => {
    expect(jobVerdict(null)).toEqual({ ok: false, text: "仍在后台进行，稍后看任务条结果" });
    expect(jobVerdict({ status: "running", summary: {} } as never)).toEqual({ ok: true, text: "已完成" });
    expect(jobVerdict({ status: "running", message: "完成了一部分", summary: {} } as never)).toEqual({
      ok: true,
      text: "完成了一部分",
    });

    const failedWithDetail = {
      status: "failed",
      summary: {
        matched: 0,
        failed: 2,
        failed_detail_items: {
          a: null,
          b: { error: "" },
          c: { error: "权限不足" },
        },
      },
    };
    expect(jobVerdict(failedWithDetail as never)).toEqual({ ok: false, text: "权限不足" });
    expect(jobVerdict({ status: "error", summary: {} } as never)).toEqual({ ok: false, text: "任务失败" });
    expect(jobVerdict({ status: "failed", message: "接口报错", summary: {} } as never)).toEqual({
      ok: false,
      text: "接口报错",
    });

    expect(jobVerdict({ status: "done", summary: { matched: 3, failed: 0 } } as never)).toEqual({
      ok: true,
      text: "已匹配 3 张",
    });
    expect(jobVerdict({ status: "done", summary: { matched: 2, failed: 1 } } as never)).toEqual({
      ok: true,
      text: "已匹配 2 张，1 张未匹配",
    });
    expect(jobVerdict({ status: "done", summary: { matched: 0, failed: 2 } } as never)).toEqual({
      ok: false,
      text: "未匹配 2 张",
    });
    expect(
      jobVerdict({
        status: "done",
        summary: { matched: 2, failed: 1, failed_detail_items: { x: { error: "歌曲损坏" } } },
      } as never),
    ).toEqual({ ok: true, text: "已匹配 2 张，1 张未匹配（歌曲损坏）" });

    setLang("en");
    expect(
      jobVerdict({
        status: "done",
        summary: { matched: 0, failed: 1, failed_detail_items: { x: { error: "bad file" } } },
      } as never),
    ).toEqual({ ok: false, text: "Unmatched 1 (bad file)" });
  });
});