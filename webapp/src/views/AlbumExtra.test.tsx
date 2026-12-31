// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Album, Track } from "../api/types";
import { useUi } from "../stores/ui";
import { AlbumScrapePreview, AlbumVersionPicker, LyricPreviewModal } from "./AlbumExtra";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const album = {
  id: "al1",
  name: "晨曲专辑",
  artist: "原歌手",
  dir: "/music/pop/晨曲",
  stats: { tracks: 5 },
} as unknown as Album;

const track = { id: "t1", name: "晨曲", title: "", lrc_lines: 0 } as unknown as Track;

function lastToast() {
  const list = useUi.getState().toasts;
  return list[list.length - 1];
}

beforeEach(() => {
  localStorage.clear();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useUi.setState({ toasts: [] });
});

describe("AlbumVersionPicker 手动匹配专辑", () => {
  it("加载平台选项、展示版本摘要并采用版本只建立映射", async () => {
    const bodies: Record<string, unknown>[] = [];
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/sources") {
        return jsonResponse(200, {
          list: [
            { name: "netease", label: "网易云", caps: { album: true }, enabled: true },
            { name: "disabled", label: "已停用", caps: { album: true }, enabled: false },
            { name: "nolyric", label: "无专辑能力", caps: { album: false } },
            { name: "qq", label: "QQ 音乐", caps: { album: true } },
          ],
        });
      }
      if (url === "/api/album/versions" && init?.method === "POST") {
        bodies.push(JSON.parse(String(init.body)));
        return jsonResponse(200, { id: "job1" });
      }
      if (url.startsWith("/api/job?id=job1")) {
        return jsonResponse(200, {
          id: "job1",
          status: "done",
          summary: {
            local_count: 5,
            versions: [
              {
                id: "v1",
                source: "netease",
                name: "版本一",
                artist: "歌手A",
                year: 2020,
                tracks_total: 10,
                title_hits: 3,
                title_rate: 0.5,
                score: 88,
              },
              { id: "v2", source: "qq", name: "版本二", artist: "歌手B", year: 0 },
            ],
          },
        });
      }
      if (url === "/api/album/name" && init?.method === "POST") {
        bodies.push(JSON.parse(String(init.body)));
        return jsonResponse(200, { ok: true });
      }
      return jsonResponse(404, { error: "not found" });
    });
    vi.stubGlobal("fetch", fetchMock);
    const onClose = vi.fn();
    const onDone = vi.fn();
    render(<AlbumVersionPicker album={album} onClose={onClose} onDone={onDone} />);

    expect(screen.getByText("手动匹配专辑")).toBeTruthy();
    expect(await screen.findByText("版本一")).toBeTruthy();
    expect(bodies[0]).toEqual({ album_id: "al1" });
    expect(screen.getByRole("option", { name: "网易云" })).toBeTruthy();
    expect(screen.getByRole("option", { name: "QQ 音乐" })).toBeTruthy();
    expect(screen.queryByRole("option", { name: "已停用" })).toBeNull();
    expect(screen.queryByRole("option", { name: "无专辑能力" })).toBeNull();
    expect(screen.getByText("2020")).toBeTruthy();
    expect(screen.getAllByText(/平台 10 首 \/ 本地 5 首 · 曲名命中 3（50%）· 评分 88/).length).toBe(1);
    expect(screen.getByText(/歌手B · 平台 0 首 \/ 本地 5 首/)).toBeTruthy();
    expect(screen.queryByText("平台没有返回可用版本；多半是专辑名/歌手与平台不一致，改上面两个框再点「手动查询」。") ).toBeNull();

    fireEvent.click(screen.getAllByRole("button", { name: "用这个" })[0]);
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
    expect(onDone).toHaveBeenCalledTimes(1);
    expect(lastToast()).toMatchObject({ kind: "ok", text: "已匹配为「版本一」，只建映射，没下载歌词" });
    expect(bodies[1]).toEqual({
      album_id: "al1",
      name: "版本一",
      artist: "歌手A",
      year: 2020,
      source: "netease",
      album_meta_id: "v1",
      id: "v1",
      tracks_total: 10,
      songs: [],
      songs_meta: [],
      score: 88,
      title_rate: 0.5,
      download: false,
    });
  });

  it("初始查询留空走真实标签回退，连续查询时旧响应不覆盖新任务", async () => {
    let resolveFirst: (r: Response) => void = () => undefined;
    let postCount = 0;
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/sources") return jsonResponse(200, { list: [] });
      if (url === "/api/album/versions" && init?.method === "POST") {
        postCount += 1;
        if (postCount === 1) {
          return new Promise<Response>((res) => {
            resolveFirst = res;
          });
        }
        return jsonResponse(200, { id: "job-new" });
      }
      if (url.startsWith("/api/job?id=job-new")) {
        return jsonResponse(200, {
          id: "job-new",
          status: "done",
          summary: {
            local_count: 1,
            versions: [{ id: "v-new", source: "qq", name: "新版本", artist: "新歌手", year: 2021, tracks_total: 2, title_rate: 1, score: 90 }],
          },
        });
      }
      if (url.startsWith("/api/job?id=job-old")) {
        return jsonResponse(200, {
          id: "job-old",
          status: "done",
          summary: {
            local_count: 1,
            versions: [{ id: "v-old", source: "netease", name: "旧版本", artist: "旧歌手" }],
          },
        });
      }
      return jsonResponse(404, { error: "not found" });
    });
    vi.stubGlobal("fetch", fetchMock);
    render(<AlbumVersionPicker album={album} onClose={() => undefined} onDone={() => undefined} />);
    await waitFor(() => expect(postCount).toBe(1));

    fireEvent.change(screen.getByPlaceholderText("专辑名"), { target: { value: "新专辑" } });
    fireEvent.change(screen.getByPlaceholderText("歌手"), { target: { value: "新歌手" } });
    fireEvent.click(screen.getByRole("button", { name: "手动查询" }));
    expect(await screen.findByText("新版本")).toBeTruthy();

    resolveFirst(jsonResponse(200, { id: "job-old" }));
    await waitFor(() => expect(screen.queryByText("旧版本")).toBeNull());
    expect(screen.getByText("新版本")).toBeTruthy();
    expect(fetchMock.mock.calls.some(([u]) => String(u).includes("job-old"))).toBe(false);
  });

  it("手动查询改名与平台、显示空版本提示、接口失败与采用失败提示", async () => {
    let failVersions = false;
    let failUse = false;
    const bodies: Record<string, unknown>[] = [];
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/sources") {
        if (failUse) throw new Error("源列表不可用");
        return jsonResponse(200, { list: [{ name: "qq", label: "QQ 音乐", caps: { album: true } }] });
      }
      if (url === "/api/album/versions" && init?.method === "POST") {
        bodies.push(JSON.parse(String(init.body)));
        if (failVersions) return jsonResponse(500, { error: "版本查询失败", code: "server" });
        return jsonResponse(200, { id: "job2" });
      }
      if (url.startsWith("/api/job?id=job2")) {
        const versions = failUse
          ? [{ id: "v2", name: "版本二", artist: "歌手B", source: "qq", year: 2021, tracks_total: 2, title_rate: 1, score: 90 }]
          : [];
        return jsonResponse(200, { id: "job2", status: "done", summary: { local_count: 1, versions } });
      }
      if (url === "/api/album/name" && init?.method === "POST") {
        return jsonResponse(500, { error: "映射保存失败", code: "server" });
      }
      return jsonResponse(404, { error: "not found" });
    });
    vi.stubGlobal("fetch", fetchMock);
    const { unmount } = render(<AlbumVersionPicker album={album} onClose={() => undefined} onDone={() => undefined} />);
    expect(await screen.findByText("平台没有返回可用版本；多半是专辑名/歌手与平台不一致，改上面两个框再点「手动查询」。")).toBeTruthy();

    fireEvent.change(screen.getByPlaceholderText("专辑名"), { target: { value: "  改名专辑  " } });
    fireEvent.change(screen.getByPlaceholderText("歌手"), { target: { value: "  新歌手  " } });
    fireEvent.change(screen.getByRole("combobox"), { target: { value: "qq" } });
    fireEvent.click(screen.getByRole("button", { name: "手动查询" }));
    await waitFor(() => expect(bodies.length).toBe(2));
    expect(bodies[1]).toEqual({ album_id: "al1", album_name: "改名专辑", artist: "新歌手", platforms: "qq" });

    // 回车也能触发查询；空输入不携带可选字段。
    fireEvent.change(screen.getByPlaceholderText("专辑名"), { target: { value: "   " } });
    fireEvent.change(screen.getByPlaceholderText("歌手"), { target: { value: "" } });
    fireEvent.keyDown(screen.getByPlaceholderText("歌手"), { key: "Enter" });
    await waitFor(() => expect(bodies.length).toBe(3));
    expect(bodies[2]).toEqual({ album_id: "al1", platforms: "qq" });

    // 查询接口失败把原因展示在弹窗内。
    failVersions = true;
    fireEvent.click(screen.getByRole("button", { name: "手动查询" }));
    expect(await screen.findByText("版本查询失败")).toBeTruthy();

    // 采用版本失败时提示错误并重新启用按钮。
    failVersions = false;
    failUse = true;
    cleanup();
    render(<AlbumVersionPicker album={album} onClose={() => undefined} onDone={() => undefined} />);
    const useBtn = await screen.findByRole("button", { name: "用这个" });
    fireEvent.click(useBtn);
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "采用版本失败：映射保存失败" }));
    await waitFor(() => expect((useBtn as HTMLButtonElement).disabled).toBe(false));
    unmount();
  });
});

describe("AlbumScrapePreview 刮削预览", () => {
  const previewData = {
    matched: true,
    kind: "netease",
    album: { name: "平台专辑", artist: "平台歌手" },
    tracks: [
      { id: "t1", track_no: 1, title: "曲一", name: "文件名1", suggest_no: 2, suggest_title: "新曲一", match: "exact" },
      { id: "t2", track_no: 3, title: "曲二", name: "文件名2", suggest_no: 0, suggest_title: "", match: "" },
      { id: "t3", track_no: 0, title: "", name: "空建议", suggest_no: 0, suggest_title: "" },
    ],
  };

  it("展示匹配明细与建议变更，按预览写入逐首建议并回调解压", async () => {
    const bodies: Record<string, unknown>[] = [];
    let resolvePreview: (r: Response) => void = () => undefined;
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/album/tag/preview?album_id=al1") {
        return new Promise<Response>((res) => {
          resolvePreview = res;
        });
      }
      if (url === "/api/tracks/tags/edit" && init?.method === "POST") {
        bodies.push(JSON.parse(String(init.body)));
        return jsonResponse(200, { changed: 1, failed: [] });
      }
      return jsonResponse(404, { error: "not found" });
    });
    vi.stubGlobal("fetch", fetchMock);
    const onClose = vi.fn();
    const onDone = vi.fn();
    render(<AlbumScrapePreview album={album} onClose={onClose} onDone={onDone} />);
    expect(screen.getByText("刮削预览")).toBeTruthy();
    expect(screen.getByText("正在读取平台曲目表…")).toBeTruthy();
    expect((screen.getByRole("button", { name: "按预览写入" }) as HTMLButtonElement).disabled).toBe(true);

    resolvePreview(jsonResponse(200, previewData));
    expect(await screen.findByText("平台曲目表（netease）")).toBeTruthy();
    expect(screen.getByText("平台专辑 · 平台歌手")).toBeTruthy();
    expect(screen.getByText("曲一")).toBeTruthy();
    expect(screen.getByText("→ 新曲一")).toBeTruthy();
    expect(screen.getByText("exact")).toBeTruthy();
    expect(screen.getByText("1 → 2")).toBeTruthy();
    expect(screen.getByText("3 → -")).toBeTruthy();
    expect(screen.getByText("「→」右边是建议值，写入前请核对")).toBeTruthy();

    const writeBtn = screen.getByRole("button", { name: "按预览写入" }) as HTMLButtonElement;
    expect(writeBtn.disabled).toBe(false);
    fireEvent.click(writeBtn);
    await waitFor(() => expect(bodies.length).toBe(1));
    expect(bodies[0]).toEqual({
      dir: "/music/pop/晨曲",
      ids: ["t1", "t2", "t3"],
      items: [{ id: "t1", title: "新曲一", track: "2" }],
      dry_run: false,
    });
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
    expect(onDone).toHaveBeenCalledTimes(1);
    expect(lastToast()).toMatchObject({ kind: "ok", text: "已按预览写入 1 首" });
  });

  it("未匹配/加载失败/空建议展示对应状态且按钮禁用", async () => {
    let rejectPreview = false;
    const fetchMock = vi.fn(async () => {
      if (rejectPreview) throw new Error("预览接口失败");
      return jsonResponse(200, {
        matched: false,
        kind: "",
        album: {},
        tracks: [{ id: "t1", track_no: 1, title: "曲一", name: "曲一", suggest_no: 0, suggest_title: "" }],
      });
    });
    vi.stubGlobal("fetch", fetchMock);
    const { unmount } = render(<AlbumScrapePreview album={album} onClose={() => undefined} onDone={() => undefined} />);
    expect(await screen.findByText("平台没有曲目表")).toBeTruthy();
    expect(screen.getByText("晨曲专辑 · 原歌手")).toBeTruthy();
    const btn = screen.getByRole("button", { name: "按预览写入" }) as HTMLButtonElement;
    expect(btn.disabled).toBe(true);
    expect(btn.title).toBe("没有平台曲目表，写不了");
    unmount();

    rejectPreview = true;
    render(<AlbumScrapePreview album={album} onClose={() => undefined} onDone={() => undefined} />);
    expect(await screen.findByText(/预览接口失败/)).toBeTruthy();
    expect(screen.queryByText("正在读取平台曲目表…")).toBeNull();
  });

  it("写入接口返回 partial、失败明细、无变化与异常时给出不同提示", async () => {
    const cases = [
      { response: { partial: true, changed: 2, failed: ["t2 只读"] }, kind: "err", includes: "t2 只读", done: true, close: false },
      { response: { changed: 0, failed: ["t2 只读", "t3 占用"] }, kind: "err", includes: "部分写入失败：t2 只读；t3 占用", done: true, close: false },
      { response: { changed: 0, failed: [] }, kind: "warn", includes: "预览建议与现有标签一致，无需写入", done: false, close: true },
    ];
    for (const item of cases) {
      const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.startsWith("/api/album/tag/preview")) return jsonResponse(200, previewData);
        if (url === "/api/tracks/tags/edit" && init?.method === "POST") return jsonResponse(200, item.response);
        return jsonResponse(404, {});
      });
      vi.stubGlobal("fetch", fetchMock);
      useUi.setState({ toasts: [] });
      const onClose = vi.fn();
      const onDone = vi.fn();
      render(<AlbumScrapePreview album={album} onClose={onClose} onDone={onDone} />);
      const btn = await screen.findByRole("button", { name: "按预览写入" });
      await waitFor(() => expect((btn as HTMLButtonElement).disabled).toBe(false));
      fireEvent.click(btn);
      await waitFor(() => expect(lastToast()?.kind).toBe(item.kind));
      expect(lastToast()?.text).toContain(item.includes);
      expect(onDone).toHaveBeenCalledTimes(item.done ? 1 : 0);
      expect(onClose).toHaveBeenCalledTimes(item.close ? 1 : 0);
      cleanup();
    }

    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.startsWith("/api/album/tag/preview")) return jsonResponse(200, previewData);
      if (url === "/api/tracks/tags/edit" && init?.method === "POST") throw new Error("写入接口异常");
      return jsonResponse(404, {});
    });
    vi.stubGlobal("fetch", fetchMock);
    useUi.setState({ toasts: [] });
    const onClose = vi.fn();
    render(<AlbumScrapePreview album={album} onClose={onClose} onDone={() => undefined} />);
    const btn = await screen.findByRole("button", { name: "按预览写入" });
    await waitFor(() => expect((btn as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(btn);
    await waitFor(() => expect(lastToast()?.kind).toBe("err"));
    expect(lastToast()?.text).toContain("写入失败：");
    expect(lastToast()?.text).toContain("写入接口异常");
    expect(onClose).not.toHaveBeenCalled();
  });
});

describe("LyricPreviewModal 只读歌词预览", () => {
  it("显示加载态、编码信息、转码提示与歌词原文", async () => {
    let resolvePreview: (r: Response) => void = () => undefined;
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      if (String(input) === "/api/preview?track_id=t1") {
        return new Promise<Response>((res) => {
          resolvePreview = res;
        });
      }
      return jsonResponse(404, {});
    });
    vi.stubGlobal("fetch", fetchMock);
    render(<LyricPreviewModal track={track} onClose={() => undefined} />);
    expect(screen.getByText("预览歌词")).toBeTruthy();
    expect(screen.getByText("晨曲")).toBeTruthy();
    expect(screen.getByText("正在读取歌词…")).toBeTruthy();

    resolvePreview(jsonResponse(200, { lrc_info: { encoding: "UTF-8", needs_convert: false }, lrc: "[00:01.00]第一行\n[00:02.00]第二行" }));
    expect(await screen.findByText(/编码 UTF-8 · 编码正常 · 2 行/)).toBeTruthy();
    const area = screen.getByRole("textbox") as HTMLTextAreaElement;
    expect(area.value).toContain("第一行");
    expect(area.readOnly).toBe(true);
  });

  it("缺编码需要转码时显示未知、空歌词提示，并用标题或 id 兜底副标题", async () => {
    const fetchMock = vi.fn(async () => jsonResponse(200, { lrc_info: { needs_convert: true }, lrc: "" }));
    vi.stubGlobal("fetch", fetchMock);
    render(<LyricPreviewModal track={{ ...track, title: "副标题", name: "" } as unknown as Track} onClose={() => undefined} />);
    expect(await screen.findByText(/编码 未知 · 需要转码/)).toBeTruthy();
    expect(screen.getByText("这首没有同名 .lrc。先去「智能匹配」或「下载歌词」拿一份。")).toBeTruthy();
    expect(screen.getByText("副标题")).toBeTruthy();
    cleanup();

    render(<LyricPreviewModal track={{ id: "t9" } as unknown as Track} onClose={() => undefined} />);
    expect(await screen.findByText(/编码 未知 · 需要转码/)).toBeTruthy();
    expect(screen.getByText("t9")).toBeTruthy();
  });

  it("预览接口失败显示错误信息并停止加载态", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => {
      throw new Error("预览请求失败");
    }));
    render(<LyricPreviewModal track={track} onClose={() => undefined} />);
    expect(await screen.findByText(/预览请求失败/)).toBeTruthy();
    expect(screen.queryByText("正在读取歌词…")).toBeNull();
  });
});