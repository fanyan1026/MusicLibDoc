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

type Reply = () => Response;

function setupFetch(opts: {
  summary?: Reply;
  edits?: Reply[];
  saves?: Reply[];
  offsets?: Reply[];
}) {
  let editCall = 0;
  let saveCall = 0;
  let offsetCall = 0;
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    const method = (init?.method || "GET").toUpperCase();
    if (url.startsWith("/api/lyrics?track=")) {
      return (opts.summary || (() => jsonResponse(200, { raw: "[00:01]a", encoding: "utf-8" })))();
    }
    if (url.startsWith("/api/lrc/edit?track_id=")) {
      const list = opts.edits || [() => jsonResponse(200, { text: "[00:01]a", stats: { lines: 1, bad_lines: 0 } })];
      const next = list[Math.min(editCall, list.length - 1)];
      editCall++;
      return next();
    }
    if (url === "/api/lrc/save" && method === "POST") {
      const list = opts.saves || [() => jsonResponse(200, { message: "ok" })];
      const next = list[Math.min(saveCall, list.length - 1)];
      saveCall++;
      return next();
    }
    if (url === "/api/lrc/offset" && method === "POST") {
      const list = opts.offsets || [() => jsonResponse(200, { ok: true })];
      const next = list[Math.min(offsetCall, list.length - 1)];
      offsetCall++;
      return next();
    }
    return jsonResponse(404, {});
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

function lastToast() {
  const list = useUi.getState().toasts;
  return list[list.length - 1];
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

describe("LyricEditor 加载与保存", () => {
  it("摘要失败与完整歌词读取失败时展示错误，未配置 .lrc 时提示会新建文件", async () => {
    setupFetch({
      summary: () => jsonResponse(500, { error: "摘要读取失败" }),
      edits: [() => jsonResponse(500, { error: "歌词文件不存在" })],
    });
    const trackNoLrc = { id: "t1", title: "", name: "无名", artist: "", lrc_path: "" } as Track;
    render(<LyricEditor track={trackNoLrc} onClose={vi.fn()} onSaved={vi.fn()} />);
    expect(await screen.findByText("摘要读取失败")).toBeTruthy();
    expect(await screen.findByText(/读取完整歌词失败：歌词文件不存在/)).toBeTruthy();
    expect(screen.getByText("还没有 .lrc，保存会新建文件")).toBeTruthy();
    const textarea = screen.getByRole("dialog").querySelector("textarea") as HTMLTextAreaElement;
    expect(textarea.placeholder).toBe("正在载入完整歌词…");
    expect(textarea.value).toBe("");
    expect((screen.getByRole("button", { name: t("ui.common.precheck") }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("button", { name: t("ui.common.save_to_lrc") }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("button", { name: t("ui.common.replace_all") }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("button", { name: t("ui.common.apply_offset") }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("展示元数据与乱码样本、默认预检文案、正式保存并关闭", async () => {
    const onClose = vi.fn();
    const onSaved = vi.fn();
    const samples = [1, 2, 3, 4, 5, 6].map((line) => ({ line, text: `bad-${line}` }));
    const fetchMock = setupFetch({
      summary: () => jsonResponse(200, { raw: "short", encoding: "gbk", offset_range: { min_ms: -500, max_ms: 500 } }),
      edits: [
        () =>
          jsonResponse(200, {
            text: "line1\nline2",
            stats: { lines: 12, bad_lines: 6, bad_samples: samples },
          }),
      ],
      saves: [
        () => jsonResponse(200, { message: "将写入 2 行" }),
        () => jsonResponse(200, { message: "" }),
        () => jsonResponse(200, { message: "" }),
      ],
    });
    render(<LyricEditor track={track} onClose={onClose} onSaved={onSaved} />);
    const dialog = screen.getByRole("dialog");
    const textarea = dialog.querySelector("textarea") as HTMLTextAreaElement;
    await waitFor(() => expect(textarea.value).toBe("line1\nline2"));

    expect(screen.getByText(/文件：\/music\/a\.lrc/)).toBeTruthy();
    expect(screen.getByText(/编码 gbk/)).toBeTruthy();
    expect(screen.getByText(/共 12 行/)).toBeTruthy();
    expect(screen.getByText(/有 6 行含乱码（U\+FFFD）/)).toBeTruthy();
    expect(screen.getAllByText(/^第 \d 行：bad-/)).toHaveLength(5);
    expect(screen.getByText("第 1 行：bad-1")).toBeTruthy();
    expect(screen.queryByText("第 6 行：bad-6")).toBeNull();
    const offsetInput = document.querySelector('input[type="number"]') as HTMLInputElement;
    expect(offsetInput.min).toBe("-500");
    expect(offsetInput.max).toBe("500");
    expect(screen.getByText("毫秒（可调 -500 … 500）")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.precheck") }));
    expect(await screen.findByText("将写入 2 行")).toBeTruthy();
    expect(JSON.parse(String(fetchMock.mock.calls.find(([u]) => String(u) === "/api/lrc/save")?.[1]?.body))).toEqual({
      id: "t1",
      text: "line1\nline2",
      dry_run: true,
    });

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.precheck") }));
    expect(await screen.findByText("预检通过")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.save_to_lrc") }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(lastToast()).toMatchObject({ kind: "ok", text: "歌词已保存" });
    const saveCalls = fetchMock.mock.calls.filter(([u]) => String(u) === "/api/lrc/save");
    expect(saveCalls).toHaveLength(3);
    expect(JSON.parse(String(saveCalls[2][1]?.body))).toMatchObject({ id: "t1", dry_run: false });
  });
});

describe("LyricEditor 替换、重载与偏移异常", () => {
  it("查找替换校验、保存失败、重载失败再到成功、偏移失败", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    const onSaved = vi.fn();
    const fetchMock = setupFetch({
      summary: () => jsonResponse(200, { raw: "short" }),
      edits: [
        () => jsonResponse(200, { text: "[00:01]a [00:01]a", stats: { lines: 1, bad_lines: 0 } }),
        () => jsonResponse(500, { error: "磁盘读失败" }),
        () => jsonResponse(200, { text: "[00:02]b", stats: { lines: 1, bad_lines: 0 } }),
      ],
      saves: [() => jsonResponse(500, { error: "保存失败" })],
      offsets: [() => jsonResponse(500, { error: "偏移失败" })],
    });
    render(<LyricEditor track={track} onClose={vi.fn()} onSaved={onSaved} />);
    const textarea = screen.getByRole("dialog").querySelector("textarea") as HTMLTextAreaElement;
    await waitFor(() => expect(textarea.value).toBe("[00:01]a [00:01]a"));
    expect(screen.getByText("毫秒（可调 -3600000 … 3600000）")).toBeTruthy();

    const findInput = screen.getByPlaceholderText("查找") as HTMLInputElement;
    const replInput = screen.getByPlaceholderText("替换为（留空 = 删除）") as HTMLInputElement;
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.replace_all") }));
    expect(lastToast()).toMatchObject({ kind: "warn", text: "先填要查找的内容" });

    fireEvent.change(findInput, { target: { value: "zzz" } });
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.replace_all") }));
    expect(lastToast()).toMatchObject({ kind: "warn", text: "没有找到匹配内容" });

    fireEvent.change(findInput, { target: { value: "[00:01]" } });
    fireEvent.change(replInput, { target: { value: "[00:02]" } });
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.replace_all") }));
    expect(textarea.value).toBe("[00:02]a [00:02]a");
    expect(lastToast()).toMatchObject({ kind: "ok", text: "已替换，确认无误后点「保存到 .lrc」" });

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.precheck") }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "保存失败" }));
    expect((screen.getByRole("button", { name: t("ui.common.precheck") }) as HTMLButtonElement).disabled).toBe(false);

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.reload_from_disk") }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "重新载入失败，请看上方错误提示" }));
    expect(await screen.findByText(/读取完整歌词失败：磁盘读失败/)).toBeTruthy();
    expect(textarea.value).toBe("");

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.reload_from_disk") }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "已从磁盘重新载入完整歌词" }));
    expect(textarea.value).toBe("[00:02]b");

    fireEvent.change(document.querySelector('input[type="number"]') as HTMLInputElement, { target: { value: "100" } });
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.apply_offset") }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "偏移失败" }));
    expect(onSaved).not.toHaveBeenCalled();
    expect(fetchMock.mock.calls.filter(([u]) => String(u) === "/api/lrc/offset")).toHaveLength(1);
  });

  it("未保存时拦截离开页面；确认后应用负偏移并成功重载", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    const onSaved = vi.fn();
    const fetchMock = setupFetch({
      edits: [
        () => jsonResponse(200, { text: "[00:01]a", stats: { lines: 1, bad_lines: 0 } }),
        () => jsonResponse(200, { text: "[00:01]a", stats: { lines: 1, bad_lines: 0 } }),
      ],
    });
    render(<LyricEditor track={track} onClose={vi.fn()} onSaved={onSaved} />);
    const textarea = screen.getByRole("dialog").querySelector("textarea") as HTMLTextAreaElement;
    await waitFor(() => expect(textarea.value).toBe("[00:01]a"));

    const cleanUnload = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(cleanUnload);
    expect(cleanUnload.defaultPrevented).toBe(false);

    fireEvent.change(textarea, { target: { value: "[00:01]a edited" } });
    const dirtyUnload = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(dirtyUnload);
    expect(dirtyUnload.defaultPrevented).toBe(true);

    fireEvent.change(document.querySelector('input[type="number"]') as HTMLInputElement, { target: { value: "-250" } });
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.apply_offset") }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    expect(window.confirm).toHaveBeenCalled();
    expect(lastToast()).toMatchObject({ kind: "ok", text: "已整体偏移 -250 ms" });
    expect(fetchMock.mock.calls.some(([u]) => String(u) === "/api/lrc/offset")).toBe(true);
    const offsetCall = fetchMock.mock.calls.find(([u]) => String(u) === "/api/lrc/offset");
    expect(JSON.parse(String(offsetCall?.[1]?.body))).toEqual({ id: "t1", offset_ms: -250 });
    expect(textarea.value).toBe("[00:01]a");
  });
});