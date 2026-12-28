// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Track } from "../../api/types";
import { t } from "../../i18n";
import { useUi } from "../../stores/ui";
import { LyricsListModal } from "./LyricsListModal";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const track = (id: string, albumId: string, title = id) => ({ id, album_id: albumId, title, name: `${title}.flac` }) as unknown as Track;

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

describe("LyricsListModal 目录批量下载歌词", () => {
  it("所选曲目没有所属专辑时直接报错", async () => {
    render(<LyricsListModal tracks={[track("t1", "")]} onClose={() => undefined} />);
    expect(await screen.findByText("所选曲目没有所属专辑，无法检索平台歌词")).toBeTruthy();
    expect(screen.queryByText(t("ui.common.no_downloadable_lyrics_candidates_for"))).toBeNull();
  });

  it("并发检索多张专辑，合并可写结果、汇总错误并支持展开歌词和下载", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/album/download/preview" && init?.method === "POST") {
        const body = JSON.parse(String(init.body));
        return jsonResponse(200, { id: `job-${body.album_id}` });
      }
      if (url === "/api/job?id=job-a1") {
        return jsonResponse(200, {
          id: "job-a1",
          status: "done",
          summary: {
            matched: true,
            items: [
              {
                id: "t1",
                name: "晨曲",
                action: "download",
                status: "missing",
                local: { lines: 0 },
                candidate: { source: "qq", score: 92, lines: 4, text: "[00:01.00]平台词\n[00:02.5]第二句" },
              },
              { id: "other-track", name: "其他曲目", action: "download", status: "missing" },
            ],
          },
        });
      }
      if (url === "/api/job?id=job-a2") {
        return jsonResponse(200, { id: "job-a2", status: "done", summary: { matched: false, message: "没有匹配平台专辑" } });
      }
      if (url === "/api/job?id=job-a3") {
        return jsonResponse(200, { id: "job-a3", status: "failed", summary: { message: "平台搜索失败" } });
      }
      if (url === "/api/download" && init?.method === "POST") {
        return jsonResponse(200, { ok: true });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);
    const onClose = vi.fn();
    const onDone = vi.fn();

    render(
      <LyricsListModal
        tracks={[track("t1", "a1", "晨曲"), track("t2", "a2", "未匹配曲"), track("t3", "a3", "失败曲")]}
        onClose={onClose}
        onDone={onDone}
      />,
    );
    expect(screen.getByText(t("ui.common.download_lyrics"))).toBeTruthy();
    expect(await screen.findByText("晨曲")).toBeTruthy();
    expect(screen.getByText(/没有匹配平台专辑；平台搜索失败/)).toBeTruthy();
    expect(screen.getByText("可写 1 首 · 已选 1 首")).toBeTruthy();
    expect(screen.getByText(/本地 0 行 · 平台候选 4 行（qq · 92.0 分）/)).toBeTruthy();
    expect(screen.getByText("缺歌词")).toBeTruthy();
    expect(screen.queryByText("其他曲目")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.view_lyrics") }));
    expect(screen.getByText(/00:01\.000 平台词/)).toBeTruthy();
    expect(screen.getByText(/00:02\.500 第二句/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.hide_lyrics") }));
    expect(screen.queryByText(/00:01\.000 平台词/)).toBeNull();

    fireEvent.click(screen.getByRole("checkbox"));
    expect(screen.getByText("可写 1 首 · 已选 0 首")).toBeTruthy();
    expect((screen.getByRole("button", { name: t("ui.common.download") }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.select_all_writable") }));
    expect(screen.getByText("执行下载 · 1 首")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "执行下载 · 1 首" }));
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
    expect(onDone).toHaveBeenCalledTimes(1);
    const downloadCall = fetchMock.mock.calls.find(([u]) => String(u) === "/api/download");
    expect(JSON.parse(String(downloadCall?.[1]?.body))).toEqual({
      ids: ["t1"],
      mode: "selected",
      overwrite_ids: [],
    });
    expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text === "已提交歌词下载：1 首，进度见任务条")).toBe(true);
  });

  it("单张专辑检索请求失败只记错误不崩溃，全部匹配但无候选显示空提示", async () => {
    let call = 0;
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/album/download/preview" && init?.method === "POST") {
        call += 1;
        if (call === 1) return jsonResponse(500, { error: "预览请求失败", code: "server" });
        return jsonResponse(200, { id: "job-empty" });
      }
      if (url === "/api/job?id=job-empty") {
        return jsonResponse(200, { id: "job-empty", status: "done", summary: { matched: true, items: [] } });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    const { unmount } = render(<LyricsListModal tracks={[track("t1", "a1", "晨曲")]} onClose={() => undefined} />);
    expect(await screen.findByText(/专辑 a1：预览请求失败/)).toBeTruthy();
    unmount();

    cleanup();
    render(<LyricsListModal tracks={[track("t1", "a1", "晨曲")]} onClose={() => undefined} />);
    expect(await screen.findByText(t("ui.common.no_downloadable_lyrics_candidates_for"))).toBeTruthy();
    expect(screen.getByText("可写 0 首 · 已选 0 首")).toBeTruthy();
  });

  it("下载失败展示错误 toast 并保留弹窗", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/album/download/preview" && init?.method === "POST") return jsonResponse(200, { id: "job-a1" });
      if (url === "/api/job?id=job-a1") {
        return jsonResponse(200, {
          id: "job-a1",
          status: "done",
          summary: {
            matched: true,
            items: [{ id: "t1", name: "晨曲", action: "download", status: "missing", candidate: { text: "歌词" } }],
          },
        });
      }
      if (url === "/api/download" && init?.method === "POST") return jsonResponse(500, { error: "下载失败原因", code: "server" });
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);
    const onClose = vi.fn();
    render(<LyricsListModal tracks={[track("t1", "a1", "晨曲")]} onClose={onClose} />);
    await screen.findByText("晨曲");
    fireEvent.click(screen.getByRole("button", { name: "执行下载 · 1 首" }));
    await waitFor(() => expect(useUi.getState().toasts.some((x) => x.kind === "err" && x.text.includes("下载失败原因"))).toBe(true));
    expect(onClose).not.toHaveBeenCalled();
  });
});