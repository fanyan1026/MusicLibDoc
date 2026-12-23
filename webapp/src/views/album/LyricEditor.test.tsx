// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Track } from "../../api/types";
import { t } from "../../i18n";
import { useUi } from "../../stores/ui";
import { LyricEditor } from "./LyricEditor";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const track = { id: "t1", title: "晴天", name: "晴天", artist: "周杰伦", lrc_path: "/music/a.lrc" } as Track;

function setupFetch(editResponses: Array<() => Response>, onOffset?: () => void) {
  let editCall = 0;
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    const method = (init?.method || "GET").toUpperCase();
    if (url.startsWith("/api/lyrics?track=")) {
      return jsonResponse(200, { raw: "[00:01.00]line", encoding: "utf-8", offset_range: { min_ms: -1000, max_ms: 1000 } });
    }
    if (url.startsWith("/api/lrc/edit?track_id=")) {
      const next = editResponses[Math.min(editCall, editResponses.length - 1)];
      editCall++;
      return next();
    }
    if (url === "/api/lrc/offset" && method === "POST") {
      onOffset?.();
      return jsonResponse(200, { ok: true });
    }
    return jsonResponse(200, {});
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

beforeEach(() => {
  localStorage.clear();
  useUi.setState({ toasts: [] });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useUi.setState({ toasts: [] });
});

describe("LyricEditor 偏移与重载", () => {
  it("偏移成功但重新载入失败时给出警告而不是成功提示", async () => {
    const onSaved = vi.fn();
    setupFetch([
      () => jsonResponse(200, { text: "[00:01.00]line", stats: { lines: 1, bad_lines: 0 } }),
      () => jsonResponse(500, { code: "lrc_read_failed", message: "磁盘读取失败" }),
    ]);
    render(<LyricEditor track={track} onClose={vi.fn()} onSaved={onSaved} />);
    const textarea = screen.getByRole("dialog").querySelector("textarea") as HTMLTextAreaElement;
    await waitFor(() => expect(textarea.value).toBe("[00:01.00]line"));

    fireEvent.change(document.querySelector('input[type="number"]') as HTMLInputElement, { target: { value: "500" } });
    fireEvent.click(screen.getByRole("button", { name: t("应用偏移") }));

    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    const toasts = useUi.getState().toasts;
    expect(toasts.some((x) => x.kind === "warn" && x.text.includes("已整体偏移 +500 ms") && x.text.includes("重新载入失败"))).toBe(true);
    expect(toasts.some((x) => x.kind === "ok" && x.text.includes("已整体偏移"))).toBe(false);
    expect(await screen.findByText(/读取完整歌词失败：.*HTTP 500/)).toBeTruthy();
  });

  it("重新载入成功时更新编辑框并提示成功", async () => {
    const onSaved = vi.fn();
    setupFetch([
      () => jsonResponse(200, { text: "[00:01.00]line", stats: { lines: 1, bad_lines: 0 } }),
      () => jsonResponse(200, { text: "[00:01.50]line", stats: { lines: 1, bad_lines: 0 } }),
    ]);
    render(<LyricEditor track={track} onClose={vi.fn()} onSaved={onSaved} />);
    const textarea = screen.getByRole("dialog").querySelector("textarea") as HTMLTextAreaElement;
    await waitFor(() => expect(textarea.value).toBe("[00:01.00]line"));

    fireEvent.change(document.querySelector('input[type="number"]') as HTMLInputElement, { target: { value: "500" } });
    fireEvent.click(screen.getByRole("button", { name: t("应用偏移") }));

    await waitFor(() => expect(textarea.value).toBe("[00:01.50]line"));
    expect(onSaved).toHaveBeenCalledTimes(1);
    expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text === "已整体偏移 +500 ms")).toBe(true);
  });

  it("有未保存修改时取消确认不会发出偏移请求", async () => {
    const onOffset = vi.fn();
    const fetchMock = setupFetch(
      [() => jsonResponse(200, { text: "[00:01.00]line", stats: { lines: 1, bad_lines: 0 } })],
      onOffset,
    );
    vi.spyOn(window, "confirm").mockReturnValue(false);
    render(<LyricEditor track={track} onClose={vi.fn()} onSaved={vi.fn()} />);
    const textarea = screen.getByRole("dialog").querySelector("textarea") as HTMLTextAreaElement;
    await waitFor(() => expect(textarea.value).toBe("[00:01.00]line"));

    fireEvent.change(textarea, { target: { value: "[00:02.00]edited" } });
    fireEvent.change(document.querySelector('input[type="number"]') as HTMLInputElement, { target: { value: "100" } });
    fireEvent.click(screen.getByRole("button", { name: t("应用偏移") }));
    await waitFor(() => expect(window.confirm).toHaveBeenCalled());
    expect(onOffset).not.toHaveBeenCalled();
    expect(fetchMock.mock.calls.some(([u]) => String(u) === "/api/lrc/offset")).toBe(false);
  });
});