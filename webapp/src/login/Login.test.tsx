// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../i18n";
import { useUi } from "../stores/ui";
import Login from "./Login";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

beforeEach(() => {
  localStorage.clear();
  useUi.getState().setLang("zh-CN");
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("Login 请求超时", () => {
  it("登录请求 45 秒无响应会中止并恢复提交按钮", async () => {
    vi.useFakeTimers();
    let loginSignal: AbortSignal | undefined;
    const fetchMock = vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/api/health")) {
        return Promise.resolve(jsonResponse(200, { version: "2.3.21", token_enabled: true }));
      }
      if (url.endsWith("/api/login")) {
        loginSignal = init?.signal || undefined;
        return new Promise<Response>((_, reject) => {
          loginSignal?.addEventListener("abort", () => reject(new DOMException("Aborted", "AbortError")));
        });
      }
      return Promise.resolve(jsonResponse(200, {}));
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<Login />);
    await act(async () => {
      await Promise.resolve();
    });

    fireEvent.change(screen.getByLabelText(t("ui.common.password")), { target: { value: "secret" } });
    const submit = screen.getByRole("button", { name: t("ui.common.enter") }) as HTMLButtonElement;
    fireEvent.click(submit);
    await act(async () => {
      await Promise.resolve();
    });
    expect(submit.disabled).toBe(true);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(45000);
    });

    expect(loginSignal?.aborted).toBe(true);
    expect(screen.getByText(t("ui.common.request_timed_out"))).toBeTruthy();
    expect(submit.disabled).toBe(false);
  });
});