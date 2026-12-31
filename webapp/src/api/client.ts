/**
 * 后端接口客户端。
 *
 * 只有这一层碰 fetch：视图与 store 都通过它取数，鉴权、错误码、反代前缀都在这里统一处理。
 * 会话走 Cookie（ld_sess），请求体统一 JSON。
 */

import type { Job } from "./types";
import { currentLang, t, trApi, trServer } from "../i18n";

/** 反向代理可能把应用挂在 /app/MusicLibDoc 这类子路径下，接口前缀必须跟着页面路径走。 */
const API_BASE: string = (() => {
  try {
    const forced =
      (window as unknown as { LD_API_BASE?: string }).LD_API_BASE ||
      document.querySelector('meta[name="ld-api-base"]')?.getAttribute("content");
    if (forced) return String(forced).replace(/\/+$/, "");
    const p = location.pathname || "/";
    if (p.endsWith("/")) return p.replace(/\/+$/, "");
    if (!/\.(?:html?|css|js|mjs|json|txt|png|jpg|jpeg|webp|gif|svg|ico)$/i.test(p)) {
      return p.replace(/\/+$/, "");
    }
    return p.replace(/[^/]*$/, "").replace(/\/+$/, "");
  } catch {
    return "";
  }
})();

export function apiUrl(path: string): string {
  return API_BASE + path;
}

/** 媒体地址（封面 / 试听）也要带反代前缀，否则挂在子目录时会 404。 */
export function mediaUrl(path: string | undefined | null): string {
  if (!path) return "";
  const u = String(path);
  if (API_BASE && u.startsWith("/") && !u.startsWith(API_BASE + "/")) return API_BASE + u;
  return u;
}

/** 服务端给的错误处理分类：transient 重试即可、manual 需人核对、fatal 不可恢复。 */
type ApiErrKind = "transient" | "manual" | "fatal";

const API_ERR_KINDS: readonly string[] = ["transient", "manual", "fatal"];

/** 只接受服务端明确给出的三类分类；未登记的码没有 kind，保持旧行为。 */
function parseKind(raw: unknown): ApiErrKind | undefined {
  const v = typeof raw === "string" ? raw : "";
  return API_ERR_KINDS.includes(v) ? (v as ApiErrKind) : undefined;
}

/** 从任意抛出物里读处理分类，不是 ApiError 或未分类时返回 undefined。 */
export function errorKind(e: unknown): ApiErrKind | undefined {
  return (e as { kind?: ApiErrKind } | null)?.kind;
}

class ApiError extends Error {
  status: number;
  code: string;
  params: Record<string, unknown>;
  /** 服务端返回的原文（未本地化），保留给日志/排查使用。 */
  rawMessage: string;
  /** 服务端给的处理分类；undefined 表示该错误码还没登记分类。 */
  kind?: ApiErrKind;
  constructor(
    message: string,
    status: number,
    code: string,
    params: Record<string, unknown>,
    rawMessage?: string,
    kind?: ApiErrKind,
  ) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.params = params;
    this.rawMessage = rawMessage ?? message;
    this.kind = kind;
  }
}

/** 业务错误统一走前端本地化：优先错误码模板 @api/<code>，否则按服务端文案匹配。 */
function localizedApiMessage(raw: string, code: string, params: Record<string, unknown>): string {
  return trApi({ error: raw, code, params }) || trServer(raw);
}

type ApiOptions = {
  method?: "GET" | "POST" | "DELETE" | "PUT";
  body?: unknown;
  signal?: AbortSignal;
  /** 单次请求上限，默认 DEFAULT_TIMEOUT_MS。 */
  timeoutMs?: number;
};

/**
 * 单次请求的默认上限：网关/移动网络把连接挂着不放时 fetch 永不 settle，
 * 状态轮询就停在这一轮不再排下一次，界面永远停在旧数字上。
 * 接口都是「取一页 / 发一个补丁」的量级，45 秒足够；真正的长任务在后端 job 里。
 */
const DEFAULT_TIMEOUT_MS = 45000;

/**
 * 把调用方的 signal 与超时合成一个：任一方触发都中断请求。
 * 手写组合而不用 AbortSignal.any：老 WebView（车载屏、旧电视盒子）没有它。
 */
function combineSignal(signal: AbortSignal | undefined, ms: number) {
  const ctrl = new AbortController();
  let timedOut = false;
  let timer: ReturnType<typeof setTimeout> | null = null;
  const onAbort = () => ctrl.abort();
  if (signal) {
    if (signal.aborted) ctrl.abort();
    else signal.addEventListener("abort", onAbort, { once: true });
  }
  if (ms > 0) {
    timer = setTimeout(() => {
      timedOut = true;
      ctrl.abort();
    }, ms);
  }
  return {
    signal: ctrl.signal,
    isTimeout: () => timedOut,
    /** 请求结束后解绑监听与定时器；不 abort，避免影响已开始读取的响应体。 */
    done: () => {
      if (timer !== null) clearTimeout(timer);
      signal?.removeEventListener("abort", onAbort);
    },
  };
}

/** combineSignal 的返回句柄：api / getText 的失败归类共用这一份。 */
type SignalGuard = ReturnType<typeof combineSignal>;

/**
 * fetch 或读正文失败时归类：调用方取消、超时、连不上。
 * 超时与取消都会表现成 AbortError，只能靠 guard 上的标记区分。
 */
function transportError(
  e: unknown,
  signal: AbortSignal | undefined,
  guard: SignalGuard,
  path: string,
  url: string,
  timeoutMs: number,
): ApiError {
  if (signal?.aborted) {
    return new ApiError(t("ui.api.request_cancelled"), 0, "aborted", { url }, "请求已取消");
  }
  if (guard.isTimeout()) return timeoutError(path, timeoutMs);
  const err = (e as Error).message;
  const raw = `连不上服务：${url}（${err}）`;
  return new ApiError(t("ui.api.cannot_reach_service", { url, err }), 0, "network", { url }, raw);
}

function timeoutError(path: string, timeoutMs: number): ApiError {
  const seconds = Math.max(1, Math.round(timeoutMs / 1000));
  const raw = `请求超时（${seconds} 秒）：${path}`;
  return new ApiError(t("ui.api.request_timed_out_after", { seconds, path }), 0, "timeout",
    { path, seconds }, raw);
}

/** 统一取数：解析失败、401、业务错误码都在这里变成 ApiError，视图只管展示 message。 */
export async function api<T>(path: string, opts: ApiOptions = {}): Promise<T> {
  const url = apiUrl(path);
  const timeoutMs = opts.timeoutMs ?? DEFAULT_TIMEOUT_MS;
  const guard = combineSignal(opts.signal, timeoutMs);
  const init: RequestInit = {
    method: opts.method || "GET",
    headers: { "Content-Type": "application/json" },
    signal: guard.signal,
  };
  if (opts.body !== undefined) init.body = JSON.stringify(opts.body);

  // 整个「请求 + 读正文 + 解析」都在 guard 的保护下：超时定时器直到这里才清，
  // 否则响应头回来了、正文卡住时没有任何超时保护。
  try {
    let res: Response;
    try {
      res = await fetch(url, init);
    } catch (e) {
      throw transportError(e, opts.signal, guard, path, url, timeoutMs);
    }

    const ct = res.headers.get("content-type") || "";
    const jsonish = ct.includes("application/json") || ct.includes("+json");
    if (res.ok && !jsonish) {
      // 反代/网关在会话失效或异常时返回 200 HTML（登录页/错误页），不能当成成功空对象：
      // 否则曲库变空、详情永久 loading、任务轮询静默停止。
      const raw = `服务返回了非 JSON 响应（HTTP ${res.status}）：${path}`;
      throw new ApiError(t("ui.api.service_returned_non_json_response", { status: res.status, path }),
        res.status, "bad_response", { path }, raw);
    }

    let data: Record<string, unknown> = {};
    try {
      data = (await res.json()) as Record<string, unknown>;
    } catch (e) {
      // 正文读到一半超时/被取消，也会让 json() 抛错：这两种必须按语义报，
      // 说成「非 JSON 响应」会把真正原因藏掉。
      if (guard.isTimeout()) throw timeoutError(path, timeoutMs);
      if (opts.signal?.aborted) {
        throw new ApiError(t("ui.api.request_cancelled"), 0, "aborted", { url }, "请求已取消");
      }
      if (res.ok) {
        const raw = `服务返回了非 JSON 响应（HTTP ${res.status}）：${path}`;
        throw new ApiError(t("ui.api.service_returned_non_json_response", { status: res.status, path }),
          res.status, "bad_response", { path }, raw);
      }
      data = {};
    }

    if (res.status === 401) {
      // 会话过期或改过密码：回登录页（带上反代前缀）。
      location.replace((API_BASE || "") + "/login.html");
      throw new ApiError(t("ui.api.not_signed_in_or_session"), 401, "unauthorized", {}, "未登录或登录已过期");
    }
    if (res.status >= 500) {
      // 反代/网关把后端异常换成 HTML 错误页时，json 解析会失败，这里给一句人话。
      const code = String(data.code || "server");
      const raw = String(data.error || "") || `服务端出错（HTTP ${res.status}）：${path}`;
      const params: Record<string, unknown> = {
        ...((data.params as Record<string, unknown>) || {}),
        status: res.status,
        path,
      };
      const msg = data.error
        ? localizedApiMessage(raw, code, params)
        : t("ui.api.server_error_http", { status: res.status, path });
      throw new ApiError(msg, res.status, code, params, raw, parseKind(data.kind));
    }
    if (!res.ok || (typeof data.error === "string" && data.error)) {
      const raw = String(data.error || `HTTP ${res.status}`);
      const code = String(data.code || "");
      const params = (data.params as Record<string, unknown>) || {};
      throw new ApiError(localizedApiMessage(raw, code, params), res.status, code, params, raw, parseKind(data.kind));
    }
    return data as T;
  } finally {
    guard.done();
  }
}

export function get<T>(path: string, signal?: AbortSignal, timeoutMs?: number, retryOnTimeout = false): Promise<T> {
  // 手机经 fnOS 网关访问时偶发 502/504，只读请求自动重试一次，省得界面直接报「连接中断」。
  return api<T>(path, { signal, timeoutMs }).catch((e) => {
    const code = (e as ApiError).code;
    // 主动取消（关弹窗/切曲目）或请求超时不是瞬时网关故障：超时重试会再等 45 秒，
    // 把一次超时放大成约 90 秒，必须直接报错不重试。仅全曲频谱这类显式放宽
    // 超时的重请求允许超时后重试一次。
    if (signal?.aborted || code === "aborted" || (code === "timeout" && !retryOnTimeout)) throw e;
    const status = (e as ApiError).status || 0;
    const retryable = (status === 0 && code === "network") || status === 502 || status === 503 || status === 504 ||
      (code === "timeout" && retryOnTimeout);
    if (!retryable) throw e;
    return new Promise((r) => setTimeout(r, 500)).then(() => {
      if (signal?.aborted) throw new ApiError(t("ui.api.request_cancelled"), 0, "aborted", { path }, "请求已取消");
      return api<T>(path, { signal, timeoutMs });
    });
  });
}

export function post<T>(path: string, body: unknown = {}, timeoutMs?: number): Promise<T> {
  return api<T>(path, { method: "POST", body, timeoutMs });
}

/** 纯文本接口（例如 /api/diag/cover）仍走同一套鉴权与错误处理，避免视图里自己 fetch。 */
export async function getText(path: string, signal?: AbortSignal): Promise<string> {
  const url = apiUrl(path);
  const guard = combineSignal(signal, DEFAULT_TIMEOUT_MS);
  try {
    let res: Response;
    try {
      res = await fetch(url, { headers: { Accept: "text/plain" }, signal: guard.signal });
    } catch (e) {
      throw transportError(e, signal, guard, path, url, DEFAULT_TIMEOUT_MS);
    }
    if (res.status === 401) {
      location.replace((API_BASE || "") + "/login.html");
      throw new ApiError(t("ui.api.not_signed_in_or_session"), 401, "unauthorized", {}, "未登录或登录已过期");
    }
    if (!res.ok) {
      // 与 api() 一致解析服务端 JSON 错误体（error/code/params/kind），
      // 否则 /api/diag/cover 这类纯文本接口的 4xx 只剩 HTTP 状态码。
      let data: Record<string, unknown> = {};
      try {
        const bodyText = await res.text();
        if (bodyText) {
          try {
            const parsed: unknown = JSON.parse(bodyText);
            if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
              data = parsed as Record<string, unknown>;
            }
          } catch {
            // 非 JSON 正文保持 HTTP 状态兜底。
          }
        }
      } catch (e) {
        if (guard.isTimeout()) throw timeoutError(path, DEFAULT_TIMEOUT_MS);
        if (signal?.aborted) {
          throw new ApiError(t("ui.api.request_cancelled"), 0, "aborted", { url }, "请求已取消");
        }
      }
      const serverError = typeof data.error === "string" ? data.error : "";
      if (serverError) {
        const code = String(data.code || (res.status >= 500 ? "server" : ""));
        const params: Record<string, unknown> = {
          ...((data.params as Record<string, unknown>) || {}),
        };
        if (res.status >= 500) {
          params.status = res.status;
          params.path = path;
        }
        throw new ApiError(
          localizedApiMessage(serverError, code, params),
          res.status,
          code,
          params,
          serverError,
          parseKind(data.kind),
        );
      }
      const raw = `服务端出错（HTTP ${res.status}）：${path}`;
      throw new ApiError(
        t("ui.api.server_error_http", { status: res.status, path }),
        res.status, "text", { path }, raw,
      );
    }
    try {
      return await res.text();
    } catch (e) {
      // 正文读取同样受超时/取消保护。
      if (guard.isTimeout()) throw timeoutError(path, DEFAULT_TIMEOUT_MS);
      if (signal?.aborted) {
        throw new ApiError(t("ui.api.request_cancelled"), 0, "aborted", { url }, "请求已取消");
      }
      throw transportError(e, signal, guard, path, url, DEFAULT_TIMEOUT_MS);
    }
  } finally {
    guard.done();
  }
}

/** 轮询一个后台任务直到它结束：单张动作（匹配专辑这类）要能直接报结果，
 *  否则用户只看到「已提交」，专辑还是未匹配，像是按钮没生效。
 *  传入 signal 后，取消信号会同时中断在途请求与轮询等待，立即返回 null。 */
export async function waitJob(jobId: string, timeoutMs = 180000, signal?: AbortSignal): Promise<Job | null> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if (signal?.aborted) return null;
    let j: Job;
    try {
      j = await get<Job>(`/api/job?id=${encodeURIComponent(jobId)}`, signal);
    } catch (e) {
      if (e instanceof ApiError && e.code === "aborted") return null;
      throw e;
    }
    const st = j.status || "";
    if (st === "done" || st === "failed" || st === "error" || st === "cancelled") return j;
    await new Promise<void>((resolve) => {
      const onAbort = () => {
        clearTimeout(timer);
        resolve();
      };
      const timer = setTimeout(() => {
        signal?.removeEventListener("abort", onAbort);
        resolve();
      }, 800);
      if (signal?.aborted) onAbort();
      else signal?.addEventListener("abort", onAbort, { once: true });
    });
  }
  return null;
}

/** 从任务快照里挑一句人话结果：匹配成功/失败原因都在 summary 里。 */
export function jobVerdict(j: Job | null): { ok: boolean; text: string } {
  if (!j) return { ok: false, text: t("ui.api.still_running_in_background_check") };
  const sum = (j.summary || {}) as Record<string, unknown>;
  const matched = Number(sum.matched || 0);
  const failed = Number(sum.failed || 0);
  const items = (sum.failed_detail_items || {}) as Record<string, { error?: string }>;
  const firstErr = Object.values(items).map((x) => x?.error || "").find((s) => s);
  // 括号随语言走：中文用全角，英文用半角加空格；词条里用 {tail} 占位。
  const tail = firstErr ? (currentLang() === "zh-CN" ? `（${firstErr}）` : ` (${firstErr})`) : "";
  if (j.status === "failed" || j.status === "error") return { ok: false, text: firstErr || j.message || t("ui.api.task_failed") };
  if (matched > 0 && failed === 0) return { ok: true, text: t("ui.api.matched", { matched }) };
  if (matched > 0) return { ok: true, text: t("ui.api.matched_unmatched", { matched, failed, tail }) };
  if (failed > 0) return { ok: false, text: t("ui.api.unmatched", { failed, tail }) };
  return { ok: true, text: j.message || t("ui.api.done") };
}
