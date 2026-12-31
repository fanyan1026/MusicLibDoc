// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Album, Track } from "../api/types";
import { t, trText } from "../i18n";
import { useAuth } from "../stores/auth";
import { useLibrary } from "../stores/library";
import { useUi } from "../stores/ui";
import AlbumDetail from "./AlbumDetail";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const tracks = [
  {
    id: "t1",
    title: "有词曲目",
    artist: "歌手甲",
    track_no: 1,
    duration: 180,
    lrc_lines: 12,
    lrc_encoding: "UTF-8",
    issues: [],
  },
  {
    id: "t2",
    title: "纯音乐曲目",
    artist: "歌手甲",
    track_no: 2,
    duration: 90,
    instrumental: true,
  },
  {
    id: "t3",
    title: "无词曲目",
    artist: "歌手甲",
    track_no: 3,
    duration: 200,
    lrc_lines: 0,
    lrc_encoding: "",
  },
] as unknown as Track[];

const matchedAlbum = {
  id: "a1",
  name: "晨曲专辑",
  artist: "歌手甲",
  dir: "/music/pop/a1",
  cover: "",
  state: "auto",
  platform_id: "p1",
  stats: { tracks: 3, ok: 3, missing: 0, bad: 0, warn: 0, info: 0 },
  tracks,
} as unknown as Album;

const unmatchedAlbum = {
  id: "a2",
  name: "未匹配专辑",
  artist: "歌手乙",
  dir: "/music/rock/a2",
  cover: "",
  state: "none",
  stats: { tracks: 0, missing: 0, bad: 0, warn: 0, info: 0 },
  tracks: [],
} as unknown as Album;

function mockDetailFetch(extra?: (url: string, init?: RequestInit) => Response | null) {
  return vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    const handled = extra?.(url, init);
    if (handled) return handled;
    if (url.startsWith("/api/library/album?id=a2")) return jsonResponse(200, { album: unmatchedAlbum });
    if (url.startsWith("/api/library/album?id=a1")) return jsonResponse(200, { album: matchedAlbum });
    if (url === "/api/fix/quick" && init?.method === "POST") return jsonResponse(200, { ok: true });
    if (url === "/api/album/unmatch" && init?.method === "POST") return jsonResponse(200, { ok: true });
    return jsonResponse(200, {});
  });
}

beforeEach(() => {
  localStorage.clear();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "admin", viewer: false, loaded: true });
  useLibrary.setState({ revision: 0 });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
  useLibrary.setState({ revision: 0 });
});

describe("AlbumDetail 专辑详情", () => {
  it("加载并展示专辑信息、曲目歌词状态与专辑操作", async () => {
    vi.stubGlobal("fetch", mockDetailFetch());
    render(<AlbumDetail id="a1" onClose={() => undefined} />);

    expect(screen.getByText(t("ui.common.loading_tracks"))).toBeTruthy();
    expect(await screen.findByText("晨曲专辑")).toBeTruthy();
    expect(screen.getByText("有词曲目")).toBeTruthy();
    expect(screen.getByText(/有歌词 · 12 行 · UTF-8/)).toBeTruthy();
    expect(screen.getByText("纯音乐曲目")).toBeTruthy();
    expect(screen.getByText("无词曲目")).toBeTruthy();
    expect(screen.getAllByText(/纯音乐/).length).toBeGreaterThanOrEqual(1);

    for (const name of ["解除匹配", "重新匹配专辑", "编辑专辑信息", "刮削预览", "歌词对比", "整张修复"]) {
      expect(screen.getByRole("button", { name: trText(name) })).toBeTruthy();
    }
    expect(screen.getAllByRole("button", { name: t("ui.common.smart_match") }).length).toBe(3);
    expect(screen.getAllByRole("button", { name: t("ui.common.audition_verify") }).length).toBe(3);
  });

  it("同一曲目重复 issue code 使用唯一 key 渲染，不产生 duplicate key 警告", async () => {
    const dupTrack = {
      ...tracks[0],
      issues: [
        { code: "dup_issue", level: "high", message: "第一个问题" },
        { code: "dup_issue", level: "warn", message: "第二个问题" },
      ],
    } as unknown as Track;
    const dupAlbum = { ...matchedAlbum, tracks: [dupTrack] } as unknown as Album;
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      if (String(input).startsWith("/api/library/album?id=a1")) return jsonResponse(200, { album: dupAlbum });
      return jsonResponse(200, {});
    }));
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => undefined);

    render(<AlbumDetail id="a1" onClose={() => undefined} />);
    await screen.findByText("晨曲专辑");
    const duplicateKeyLog = errSpy.mock.calls.some((args) => args.map(String).join(" ").includes("same key"));
    expect(duplicateKeyLog).toBe(false);
  });

  it("未匹配专辑展示匹配入口，禁用解除匹配与歌词对比", async () => {
    vi.stubGlobal("fetch", mockDetailFetch());
    render(<AlbumDetail id="a2" onClose={() => undefined} />);
    expect(await screen.findByText("未匹配专辑")).toBeTruthy();
    expect(screen.getByText(t("ui.common.this_album_has_no_track"))).toBeTruthy();
    expect(screen.getByRole("button", { name: t("ui.common.match_album") })).toBeTruthy();
    expect(screen.queryByRole("button", { name: t("ui.common.unmatch") })).toBeNull();
    expect((screen.getByRole("button", { name: t("ui.common.lyrics_compare") }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("整张修复提交专辑 ID，解除匹配需要确认并刷新详情", async () => {
    const fetchMock = mockDetailFetch();
    vi.stubGlobal("fetch", fetchMock);
    const confirmSpy = vi.spyOn(window, "confirm").mockReturnValue(false);
    render(<AlbumDetail id="a1" onClose={() => undefined} />);
    await screen.findByText("晨曲专辑");

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.fix_album") }));
    await waitFor(() => expect(fetchMock.mock.calls.some(([u]) => String(u) === "/api/fix/quick")).toBe(true));
    const quickCall = fetchMock.mock.calls.find(([u]) => String(u) === "/api/fix/quick");
    expect(JSON.parse(String(quickCall?.[1]?.body))).toEqual({ album_ids: ["a1"] });
    expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text === "已提交整张修复，进度见任务条")).toBe(true);

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.unmatch") }));
    expect(confirmSpy).toHaveBeenCalled();
    expect(fetchMock.mock.calls.some(([u]) => String(u) === "/api/album/unmatch")).toBe(false);

    confirmSpy.mockReturnValue(true);
    const detailCallsBefore = fetchMock.mock.calls.filter(([u]) => String(u).startsWith("/api/library/album")).length;
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.unmatch") }));
    await waitFor(() => expect(fetchMock.mock.calls.some(([u]) => String(u) === "/api/album/unmatch")).toBe(true));
    const unmatchCall = fetchMock.mock.calls.find(([u]) => String(u) === "/api/album/unmatch");
    expect(JSON.parse(String(unmatchCall?.[1]?.body))).toEqual({ album_id: "a1" });
    await waitFor(() => {
      expect(fetchMock.mock.calls.filter(([u]) => String(u).startsWith("/api/library/album")).length).toBeGreaterThan(detailCallsBefore);
    });
    expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text === "已解除匹配")).toBe(true);
  });

  it("读取失败展示错误信息；只读访客隐藏写操作和曲目操作条", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      if (String(input).startsWith("/api/library/album")) return jsonResponse(500, { error: "专辑读取失败", code: "server" });
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);
    const { unmount } = render(<AlbumDetail id="a1" onClose={() => undefined} />);
    expect(await screen.findByText("专辑读取失败")).toBeTruthy();
    expect(screen.queryByRole("button", { name: t("ui.common.fix_album") })).toBeNull();
    unmount();

    vi.stubGlobal("fetch", mockDetailFetch());
    useAuth.setState({ role: "viewer", viewer: true, loaded: true });
    render(<AlbumDetail id="a1" onClose={() => undefined} />);
    expect(await screen.findByText("晨曲专辑")).toBeTruthy();
    expect(screen.queryByRole("button", { name: t("ui.common.fix_album") })).toBeNull();
    expect(screen.queryByRole("button", { name: t("ui.common.unmatch") })).toBeNull();
    expect(screen.queryByRole("button", { name: t("ui.common.edit_album_info") })).toBeNull();
    expect(screen.queryAllByRole("button", { name: t("ui.common.smart_match") }).length).toBe(0);
    expect(screen.getAllByRole("button", { name: t("ui.common.audition_verify") }).length).toBe(3);
  });
});