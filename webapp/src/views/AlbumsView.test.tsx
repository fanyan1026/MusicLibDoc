// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MemoryRouter, useLocation } from "react-router-dom";
import type { Album } from "../api/types";
import { t } from "../i18n";
import { useAuth } from "../stores/auth";
import { useLibrary } from "../stores/library";
import { useStatus } from "../stores/status";
import { useUi } from "../stores/ui";
import AlbumsView from "./AlbumsView";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const albums = [
  {
    id: "a1",
    name: "晨曲专辑",
    artist: "歌手甲",
    artist_id: "artist-1",
    dir: "/music/pop/a1",
    cover: "",
    state: "auto",
    platform_id: "p1",
    stats: { tracks: 3, ok: 3, missing: 0, bad: 0, warn: 0, info: 0 },
  },
  {
    id: "a2",
    name: "未匹配专辑",
    artist: "歌手乙",
    artist_id: "artist-2",
    dir: "/music/rock/a2",
    cover: "",
    state: "none",
    stats: { tracks: 2, ok: 1, missing: 1, bad: 0, warn: 0, info: 0 },
  },
  {
    id: "a3",
    name: "问题专辑",
    artist: "歌手丙",
    artist_id: "artist-3",
    dir: "/music/pop/a3",
    cover: "",
    state: "auto_version",
    platform_id: "p3",
    stats: { tracks: 4, ok: 2, missing: 0, bad: 1, warn: 1, info: 0 },
  },
] as unknown as Album[];

function SearchProbe() {
  const loc = useLocation();
  return <div data-testid="search">{loc.search}</div>;
}

function renderAlbums(initial = "/albums") {
  return render(
    <MemoryRouter initialEntries={[initial]}>
      <AlbumsView />
      <SearchProbe />
    </MemoryRouter>,
  );
}

beforeEach(() => {
  localStorage.clear();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "admin", viewer: false, loaded: true });
  useLibrary.setState({ albums, loading: false, error: null, loaded: true, revision: 0 });
  useStatus.setState({ stats: {}, job: null, running: [], queued: [], online: true });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
  useLibrary.setState({ albums: [], loading: false, error: null, loaded: false, revision: 0 });
  useStatus.setState({ stats: {}, job: null, running: [], queued: [], online: true });
});

describe("AlbumsView 乐库专辑", () => {
  it("展示专辑计数、筛选、搜索与空状态", () => {
    renderAlbums();
    expect(screen.getByText("3 张专辑 / 共 3 张")).toBeTruthy();
    expect(screen.getByText("晨曲专辑")).toBeTruthy();
    expect(screen.getByText("未匹配专辑")).toBeTruthy();
    expect(screen.getByText("问题专辑")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.no_lyrics") }));
    expect(screen.getByText("1 张专辑 / 共 3 张")).toBeTruthy();
    expect(screen.getByText("未匹配专辑")).toBeTruthy();
    expect(screen.queryByText("晨曲专辑")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: t("ui.albums.filter_all") }));
    fireEvent.change(screen.getByPlaceholderText(t("ui.common.search_album_artist")), { target: { value: "问题" } });
    expect(screen.getByText("1 张专辑 / 共 3 张")).toBeTruthy();
    expect(screen.getByText("问题专辑")).toBeTruthy();

    fireEvent.change(screen.getByPlaceholderText(t("ui.common.search_album_artist")), { target: { value: "不存在" } });
    expect(screen.getByText(t("ui.common.no_matching_albums"))).toBeTruthy();
  });

  it("勾选与全选只作用于当前筛选结果，批量操作提交所选专辑 ID", async () => {
    const posts: Array<{ url: string; body: unknown }> = [];
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/status") {
        return jsonResponse(200, { stats: {}, job: null, running: [], queued: [] });
      }
      if (init?.method === "POST") {
        posts.push({ url, body: JSON.parse(String(init.body)) });
        return jsonResponse(200, { id: "job-1", status: "queued" });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    renderAlbums();
    const checks = screen.getAllByRole("checkbox");
    fireEvent.click(checks[0]);
    expect(screen.getByText(/已选 1 张/)).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.auto_match_selected") }));
    await waitFor(() => expect(posts.length).toBe(1));
    expect(posts[0].url).toBe("/api/albums/resolve");
    expect(posts[0].body).toEqual({ album_ids: ["a1"] });
    expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text.includes("已提交 1 张专辑"))).toBe(true);

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.no_lyrics") }));
    fireEvent.click(screen.getByRole("button", { name: "全选专辑（1 张）" }));
    expect(screen.getByText(/已选 1 张/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.auto_match_selected") }));
    await waitFor(() => expect(posts.length).toBe(2));
    expect(posts[1].body).toEqual({ album_ids: ["a2"] });

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.deselect_all") }));
    expect(screen.queryByText(/已选 \d+ 张/)).toBeNull();
    expect((screen.getByRole("button", { name: t("ui.common.auto_match_selected") }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("超过 24 张专辑时分页，翻页展示下一页", () => {
    const many = Array.from({ length: 25 }, (_, i) => ({
      ...albums[0],
      id: `page-${i + 1}`,
      name: `第${i + 1}张专辑`,
      artist: "分页歌手",
      artist_id: "artist-page",
    })) as unknown as Album[];
    useLibrary.setState({ albums: many, loading: false, error: null, loaded: true, revision: 0 });

    renderAlbums();
    expect(screen.getByText("第 1 / 2 页")).toBeTruthy();
    expect(screen.getByText("第1张专辑")).toBeTruthy();
    expect(screen.queryByText("第25张专辑")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.next") }));
    expect(screen.getByText("第 2 / 2 页")).toBeTruthy();
    expect(screen.getByText("第25张专辑")).toBeTruthy();
    expect(screen.queryByText("第1张专辑")).toBeNull();
  });

  it("读取失败展示错误提示，加载中不误报空列表；只读访客隐藏写操作", () => {
    useLibrary.setState({ albums: [], loading: true, error: null, loaded: false, revision: 0 });
    const { rerender } = renderAlbums();
    expect(screen.queryByText(t("ui.common.no_matching_albums"))).toBeNull();

    useLibrary.setState({ albums: [], loading: false, error: "曲库读取失败", loaded: false, revision: 0 });
    rerender(
      <MemoryRouter initialEntries={["/albums"]}>
        <AlbumsView />
      </MemoryRouter>,
    );
    expect(screen.getByText("曲库读取失败")).toBeTruthy();
    expect(screen.queryByText(t("ui.common.no_matching_albums"))).toBeNull();

    useLibrary.setState({ albums, loading: false, error: null, loaded: true, revision: 0 });
    useAuth.setState({ role: "viewer", viewer: true, loaded: true });
    rerender(
      <MemoryRouter initialEntries={["/albums"]}>
        <AlbumsView />
      </MemoryRouter>,
    );
    expect(screen.queryByRole("button", { name: "全选专辑（3 张）" })).toBeNull();
    expect(screen.queryByRole("button", { name: t("ui.common.auto_match_selected") })).toBeNull();
    expect(screen.queryByRole("button", { name: t("ui.common.match_album") })).toBeNull();
    expect(screen.queryByRole("button", { name: t("ui.common.rematch_album") })).toBeNull();
    expect(screen.getAllByRole("button", { name: t("ui.common.view_album") }).length).toBe(3);
  });

  it("带 open 参数时直接打开专辑详情；带目录筛选时按目录前缀过滤", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.startsWith("/api/library/album?id=a1")) {
        return jsonResponse(200, { album: { ...albums[0], tracks: [] } });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    renderAlbums("/albums?open=a1");
    expect(await screen.findByText(t("ui.common.this_album_has_no_track"))).toBeTruthy();

    cleanup();
    renderAlbums("/albums?dir=/music/pop");
    expect(screen.getByText("pop")).toBeTruthy();
    expect(screen.getByText("2 张专辑 / 共 3 张")).toBeTruthy();
    expect(screen.getByText("晨曲专辑")).toBeTruthy();
    expect(screen.getByText("问题专辑")).toBeTruthy();
    expect(screen.queryByText("未匹配专辑")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.clear_filters") }));
    expect(screen.getByText("3 张专辑 / 共 3 张")).toBeTruthy();
  });

  it("全选超过 300 张时批量任务提交完整专辑列表，不静默截断", async () => {
    const many = Array.from({ length: 305 }, (_, i) => ({
      ...albums[0],
      id: `bulk-${i + 1}`,
      name: `批量专辑${i + 1}`,
      artist: "批量歌手",
      artist_id: "artist-bulk",
    })) as unknown as Album[];
    useLibrary.setState({ albums: many, loading: false, error: null, loaded: true, revision: 0 });
    const posts: Array<{ url: string; body: { album_ids?: string[] } }> = [];
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/status") return jsonResponse(200, { stats: {}, job: null, running: [], queued: [] });
      if (init?.method === "POST") {
        posts.push({ url, body: JSON.parse(String(init.body)) });
        return jsonResponse(200, { id: "job-bulk", status: "queued" });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    renderAlbums();
    fireEvent.click(screen.getByRole("button", { name: "全选专辑（305 张）" }));
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.auto_match_selected") }));
    await waitFor(() => expect(posts.length).toBe(1));
    expect(posts[0].body.album_ids).toHaveLength(305);
    expect(posts[0].body.album_ids?.[0]).toBe("bulk-1");
    expect(posts[0].body.album_ids?.[304]).toBe("bulk-305");
    expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text.includes("已提交 305 张专辑"))).toBe(true);
  });

  it("筛选、搜索与页码写入 URL，刷新后按 URL 恢复", () => {
    const many = Array.from({ length: 30 }, (_, i) => ({
      ...albums[0],
      id: `url-${i + 1}`,
      name: `分页专辑${i + 1}`,
      artist: "分页歌手",
      artist_id: "artist-url",
    })) as unknown as Album[];
    useLibrary.setState({ albums: many, loading: false, error: null, loaded: true, revision: 0 });

    renderAlbums("/albums?page=2");
    expect(screen.getByText("第 2 / 2 页")).toBeTruthy();
    expect(screen.getByText("分页专辑25")).toBeTruthy();
    expect(screen.queryByText("分页专辑1")).toBeNull();

    cleanup();
    // 刷新时曲库还没加载完：不能先按空库把 page=2 从 URL 夹掉。
    useLibrary.setState({ albums: [], loading: true, error: null, loaded: false, revision: 0 });
    renderAlbums("/albums?page=2");
    expect(screen.getByTestId("search").textContent).toContain("page=2");
    cleanup();
    useLibrary.setState({ albums: many, loading: false, error: null, loaded: true, revision: 0 });
    renderAlbums("/albums?page=2");

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.previous") }));
    expect(screen.getByText("第 1 / 2 页")).toBeTruthy();
    expect(screen.getByTestId("search").textContent).not.toContain("page=");

    fireEvent.change(screen.getByPlaceholderText(t("ui.common.search_album_artist")), { target: { value: "分页专辑3" } });
    expect(screen.getByTestId("search").textContent).toContain("q=");
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.no_lyrics") }));
    expect(screen.getByTestId("search").textContent).toContain("filter=missing");

    cleanup();
    useLibrary.setState({ albums, loading: false, error: null, loaded: true, revision: 0 });
    renderAlbums("/albums?filter=missing&q=" + encodeURIComponent("未匹配"));
    expect((screen.getByPlaceholderText(t("ui.common.search_album_artist")) as HTMLInputElement).value).toBe("未匹配");
    expect(screen.getByText("未匹配专辑")).toBeTruthy();
    expect(screen.queryByText("晨曲专辑")).toBeNull();
    expect(screen.getByRole("button", { name: t("ui.common.no_lyrics") }).className).toContain("active");
    expect(screen.getByTestId("search").textContent).toContain("filter=missing");
  });

  it("勾选专辑后无损检测只提交所选专辑，未勾选仍按整库提交", async () => {
    const posts: Array<{ url: string; body: Record<string, unknown> }> = [];
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/status") return jsonResponse(200, { stats: {}, job: null, running: [], queued: [] });
      if (init?.method === "POST") {
        posts.push({ url, body: JSON.parse(String(init.body)) });
        return jsonResponse(200, { id: "job-lossless", status: "queued" });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    renderAlbums();
    expect(screen.getByRole("button", { name: t("ui.common.lossless_check") })).toBeTruthy();
    fireEvent.click(screen.getAllByRole("checkbox")[0]);
    fireEvent.click(screen.getByRole("button", { name: `${t("ui.common.check_selected")}（1）` }));
    await waitFor(() => expect(posts.length).toBe(1));
    expect(posts[0]).toEqual({ url: "/api/lossless", body: { force: false, album_ids: ["a1"] } });
    expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text.includes("所选 1 张专辑"))).toBe(true);

    fireEvent.click(screen.getByRole("button", { name: `${t("ui.common.re_check_selected")}（1）` }));
    await waitFor(() => expect(posts.length).toBe(2));
    expect(posts[1]).toEqual({ url: "/api/lossless", body: { force: true, album_ids: ["a1"] } });

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.deselect_all") }));
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.lossless_check") }));
    await waitFor(() => expect(posts.length).toBe(3));
    expect(posts[2]).toEqual({ url: "/api/lossless", body: { force: false } });
  });
});