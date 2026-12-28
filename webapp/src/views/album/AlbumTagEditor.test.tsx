// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Album } from "../../api/types";
import { t } from "../../i18n";
import { useUi } from "../../stores/ui";
import { AlbumTagEditor } from "./AlbumTagEditor";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const albumDir = "/music/pop/晨曲";
const album = {
  id: "a1",
  name: "晨曲专辑",
  artist: "歌手甲",
  dir: albumDir,
} as unknown as Album;

beforeEach(() => {
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useUi.setState({ toasts: [] });
});

describe("AlbumTagEditor 专辑信息编辑", () => {
  it("预检请求携带专辑目录与字段，并展示变更数量或失败明细", async () => {
    const bodies: unknown[] = [];
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      bodies.push(JSON.parse(String(init?.body)));
      if (bodies.length === 1) return jsonResponse(200, { changed: 2, failed: [] });
      return jsonResponse(200, { changed: 0, failed: ["曲目 2 只读"] });
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<AlbumTagEditor album={album} onClose={() => undefined} onSaved={() => undefined} />);
    expect(screen.getByText(t("ui.common.edit_album_info"))).toBeTruthy();
    expect(screen.getByText(albumDir)).toBeTruthy();
    const nameInput = screen.getByLabelText(/专辑名/) as HTMLInputElement;
    expect(nameInput.value).toBe("晨曲专辑");
    fireEvent.change(nameInput, { target: { value: "新专辑" } });
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.precheck") }));

    await waitFor(() => expect(bodies.length).toBe(1));
    expect(bodies[0]).toEqual({
      album_id: "a1",
      dir: "/music/pop/晨曲",
      album_name: "新专辑",
      album_artist: "歌手甲",
      dry_run: true,
    });
    expect(await screen.findByText("将改动 2 首")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.precheck") }));
    expect(await screen.findByText("预检：曲目 2 只读")).toBeTruthy();
  });

  it("预检无变化时提示无需写入；写入无变化时告警并关闭", async () => {
    const fetchMock = vi.fn(async () => jsonResponse(200, { changed: 0, failed: [] }));
    vi.stubGlobal("fetch", fetchMock);
    const onClose = vi.fn();
    render(<AlbumTagEditor album={album} onClose={onClose} onSaved={() => undefined} />);

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.precheck") }));
    expect(await screen.findByText("字段没变化，不需要写入")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.write_album") }));
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
    expect(useUi.getState().toasts.some((x) => x.kind === "warn" && x.text === "字段没有变化，未写入")).toBe(true);
  });

  it("写入成功回调刷新并关闭，失败保留弹窗提示原因", async () => {
    let call = 0;
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => {
      call += 1;
      if (call === 1) return jsonResponse(200, { changed: 3, failed: [] });
      return jsonResponse(200, { changed: 0, failed: ["文件被占用"] });
    });
    vi.stubGlobal("fetch", fetchMock);
    const onClose = vi.fn();
    const onSaved = vi.fn();
    render(<AlbumTagEditor album={album} onClose={onClose} onSaved={onSaved} />);

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.write_album") }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text === "专辑信息已写入（3 首）")).toBe(true);
    expect(JSON.parse(String(fetchMock.mock.calls[0][1]?.body)).dry_run).toBe(false);

    cleanup();
    useUi.setState({ toasts: [] });
    render(<AlbumTagEditor album={album} onClose={onClose} onSaved={onSaved} />);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.write_album") }));
    expect(await screen.findByText("写入失败：文件被占用")).toBeTruthy();
    expect(useUi.getState().toasts.some((x) => x.kind === "err" && x.text.includes("文件被占用"))).toBe(true);
    expect(onSaved).toHaveBeenCalledTimes(1);
  });

  it("部分成功时展示数量与失败明细，有实际写入则刷新列表", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => jsonResponse(200, {
      partial: true,
      changed: 2,
      failed: ["3.flac 只读"],
    })));
    const onSaved = vi.fn();
    render(<AlbumTagEditor album={album} onClose={() => undefined} onSaved={onSaved} />);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.write_album") }));
    expect(await screen.findByText(/已写入 2 首，但写入排队超时/)).toBeTruthy();
    expect(onSaved).toHaveBeenCalledTimes(1);
    expect(useUi.getState().toasts.some((x) => x.kind === "err" && x.text.includes("3.flac 只读"))).toBe(true);
  });
});