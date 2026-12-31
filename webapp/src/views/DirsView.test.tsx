// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MemoryRouter, useLocation } from "react-router-dom";
import type { Album, Track } from "../api/types";
import { t } from "../i18n";
import { useAuth } from "../stores/auth";
import { useLibrary } from "../stores/library";
import { useStatus } from "../stores/status";
import { useUi } from "../stores/ui";
import DirsView from "./DirsView";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const albums = [
  { id: "a1", name: "专辑甲", artist: "歌手甲", dir: "/music/pop/a1", stats: { tracks: 2 } },
  { id: "a2", name: "专辑乙", artist: "歌手乙", dir: "/music/rock/a2", stats: { tracks: 1 } },
] as unknown as Album[];

const track = {
  id: "t1",
  name: "01 晨曲.flac",
  title: "晨曲",
  artist: "歌手甲",
  album_name: "专辑甲",
  album_dir: "/music/pop/a1",
  album_id: "a1",
  path: "/music/pop/a1/01 晨曲.flac",
  duration: 185,
  lrc_lines: 5,
  lrc_encoding: "UTF-8",
} as unknown as Track;

const secondTrack = { ...track, id: "t2", title: "第二页曲目", name: "02 第二页.flac" } as unknown as Track;

function fetchCalls(fetchMock: ReturnType<typeof vi.fn>, prefix: string) {
  return fetchMock.mock.calls.filter(([u]) => String(u).startsWith(prefix));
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

function SearchProbe() {
  const loc = useLocation();
  return <div data-testid="search">{loc.search}</div>;
}

function renderDirs(initial = "/dirs") {
  return render(
    <MemoryRouter initialEntries={[initial]}>
      <DirsView />
      <SearchProbe />
    </MemoryRouter>,
  );
}

describe("DirsView 乐库目录", () => {
  it("加载曲目并展示数量、跳过记录、时长与歌词状态；搜索参数随请求变化", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.startsWith("/api/tracks/page")) {
        if (url.includes("q=")) return jsonResponse(200, { tracks: [], total: 0, skipped: 0 });
        return jsonResponse(200, { tracks: [track], total: 1, skipped: 1 });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    renderDirs();
    expect(await screen.findByText("晨曲")).toBeTruthy();
    expect(screen.getByRole("heading", { name: t("ui.common.all_tracks") })).toBeTruthy();
    expect(screen.getByText(/1 首曲目 · 2 张专辑/)).toBeTruthy();
    expect(screen.getByText(/有 1 条损坏记录被跳过/)).toBeTruthy();
    expect(screen.getByText("3:05")).toBeTruthy();
    expect(screen.getByText("有")).toBeTruthy();
    expect(screen.getByText("第 1 / 1 页")).toBeTruthy();

    const firstUrl = String(fetchMock.mock.calls[0][0]);
    expect(firstUrl).toContain("/api/tracks/page?");
    expect(firstUrl).toContain("page=1");
    expect(firstUrl).toContain("page_size=100");
    expect(firstUrl).not.toContain("dir=");

    fireEvent.change(screen.getByPlaceholderText(t("ui.common.search_track_album_artist_filename")), { target: { value: "不存在" } });
    expect(await screen.findByText(t("ui.common.no_matching_tracks_in_this"))).toBeTruthy();
    expect(fetchMock.mock.calls.some(([u]) => String(u).includes("q=%E4%B8%8D%E5%AD%98%E5%9C%A8"))).toBe(true);
  });

  it("按目录筛选时展示目录标题与专辑数，回到全部后重新加载", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.startsWith("/api/tracks/page")) {
        if (decodeURIComponent(url).includes("dir=music/pop")) {
          return jsonResponse(200, { tracks: [track], total: 1, skipped: 0 });
        }
        return jsonResponse(200, { tracks: [track, secondTrack], total: 2, skipped: 0 });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    renderDirs("/dirs?dir=/music/pop");
    expect(await screen.findByText("晨曲")).toBeTruthy();
    expect(screen.getByRole("heading", { name: "/music/pop" })).toBeTruthy();
    expect(screen.getByText(/1 首曲目 · 1 张专辑/)).toBeTruthy();
    expect(fetchMock.mock.calls.some(([u]) => decodeURIComponent(String(u)).includes("dir=music/pop"))).toBe(true);

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.back_to_all") }));
    expect(await screen.findByRole("heading", { name: t("ui.common.all_tracks") })).toBeTruthy();
    expect(await screen.findByText(/2 首曲目 · 2 张专辑/)).toBeTruthy();
    await waitFor(() => expect(fetchCalls(fetchMock, "/api/tracks/page").length).toBeGreaterThanOrEqual(2));
  });

  it("列表加载失败保留错误态与重试入口，重试后恢复", async () => {
    let calls = 0;
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      if (String(input).startsWith("/api/tracks/page")) {
        calls += 1;
        if (calls === 1) return jsonResponse(500, { error: "曲库分页失败", code: "server" });
        return jsonResponse(200, { tracks: [track], total: 1, skipped: 0 });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    renderDirs();
    expect(await screen.findByRole("button", { name: t("ui.common.retry_query") })).toBeTruthy();
    expect(screen.queryByText(t("ui.common.no_matching_tracks_in_this"))).toBeNull();
    expect(screen.getByTitle("曲库分页失败")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.retry_query") }));
    expect(await screen.findByText("晨曲")).toBeTruthy();
    expect(calls).toBe(2);
  });

  it("勾选、全选与批量修复提交当前勾选的曲目 ID", async () => {
    const posts: Array<{ url: string; body: unknown }> = [];
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.startsWith("/api/tracks/page")) {
        if (url.includes("ids_only=1")) return jsonResponse(200, { tracks: [track], total: 1, skipped: 0 });
        return jsonResponse(200, { tracks: [track], total: 1, skipped: 0 });
      }
      if (url === "/api/status") return jsonResponse(200, { stats: {}, job: null, running: [], queued: [] });
      if (init?.method === "POST") {
        posts.push({ url, body: JSON.parse(String(init.body)) });
        return jsonResponse(200, { id: "job-1", status: "queued" });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    renderDirs();
    const check = await screen.findByRole("checkbox", { name: t("ui.common.select", { name: "晨曲" }) });
    fireEvent.click(check);
    expect(screen.getByText(/已选 1 首/)).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.fix_selected") }));
    await waitFor(() => expect(posts.length).toBe(1));
    expect(posts[0]).toEqual({ url: "/api/fix/quick", body: { ids: ["t1"] } });
    await waitFor(() => expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text === "修复所选：已提交 1 首")).toBe(true));
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.deselect_all") }));
    expect(screen.queryByText(/已选 \d+ 首/)).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "全选（1 首）" }));
    await waitFor(() => expect(fetchMock.mock.calls.some(([u]) => String(u).includes("ids_only=1"))).toBe(true));
    expect(screen.getByText(/已选 1 首/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.deselect_all") }));
    expect(screen.queryByText(/已选 \d+ 首/)).toBeNull();
  });

  it("快速修改标签支持校验、预检并在写入成功后关闭弹窗刷新列表", async () => {
    const editBodies: unknown[] = [];
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.startsWith("/api/tracks/page")) {
        return jsonResponse(200, { tracks: [track], total: 1, skipped: 0 });
      }
      if (url === "/api/tracks/tags/edit" && init?.method === "POST") {
        const body = JSON.parse(String(init.body));
        editBodies.push(body);
        return jsonResponse(200, { changed: 1 });
      }
      if (url === "/api/status") return jsonResponse(200, { stats: {}, job: null, running: [], queued: [] });
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    renderDirs();
    fireEvent.click(await screen.findByRole("checkbox", { name: t("ui.common.select", { name: "晨曲" }) }));
    fireEvent.click(screen.getByRole("button", { name: "快速修改标签（1 首）" }));
    expect(await screen.findByRole("heading", { name: t("ui.common.quick_tag_edit") })).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.precheck") }));
    await waitFor(() => {
      expect(useUi.getState().toasts.some((x) => x.kind === "err" && x.text === "专辑名、专辑艺人、演唱者至少填一个")).toBe(true);
    });
    expect(editBodies.length).toBe(0);

    fireEvent.change(screen.getByLabelText(/专辑名/), { target: { value: "新专辑" } });
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.precheck") }));
    expect(await screen.findByText(t("ui.common.tags_of_tracks_will_change", { changed: 1, dirs: 1 }))).toBeTruthy();
    expect(editBodies[0]).toEqual({
      dir: "/music/pop/a1",
      ids: ["t1"],
      album_name: "新专辑",
      album_artist: "",
      artist: "",
      dry_run: true,
    });

    const listCallsBefore = fetchCalls(fetchMock, "/api/tracks/page").length;
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.write_tags_2") }));
    await waitFor(() => expect(screen.queryByRole("heading", { name: t("ui.common.quick_tag_edit") })).toBeNull());
    expect(editBodies[1]).toEqual({
      dir: "/music/pop/a1",
      ids: ["t1"],
      album_name: "新专辑",
      album_artist: "",
      artist: "",
      dry_run: false,
    });
    expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text === "标签已写入 1 首")).toBe(true);
    await waitFor(() => expect(fetchCalls(fetchMock, "/api/tracks/page").length).toBeGreaterThan(listCallsBefore));
  });

  it("超过 100 首时显示分页并加载下一页", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("page=2")) return jsonResponse(200, { tracks: [secondTrack], total: 101, skipped: 0 });
      return jsonResponse(200, { tracks: [track], total: 101, skipped: 0 });
    });
    vi.stubGlobal("fetch", fetchMock);

    renderDirs();
    expect(await screen.findByText("晨曲")).toBeTruthy();
    expect(screen.getAllByText("第 1 / 2 页").length).toBe(2);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.next") }));
    expect(await screen.findByText("第二页曲目")).toBeTruthy();
    expect(screen.getAllByText("第 2 / 2 页").length).toBe(2);
    expect(fetchMock.mock.calls.some(([u]) => String(u).includes("page=2"))).toBe(true);
  });

  it("只读访客隐藏勾选、批量与编辑入口，仅保留试听与刷新", async () => {
    useAuth.setState({ role: "viewer", viewer: true, loaded: true });
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      if (String(input).startsWith("/api/tracks/page")) {
        return jsonResponse(200, { tracks: [track], total: 1, skipped: 0 });
      }
      return jsonResponse(200, {});
    }));

    renderDirs();
    expect(await screen.findByText("晨曲")).toBeTruthy();
    expect(screen.queryAllByRole("checkbox").length).toBe(0);
    expect(screen.queryByRole("button", { name: /全选/ })).toBeNull();
    expect(screen.queryByRole("button", { name: t("ui.common.fix_selected") })).toBeNull();
    expect(screen.queryByRole("button", { name: t("ui.dirs.edit_lyrics") })).toBeNull();
    expect(screen.queryByRole("button", { name: t("ui.common.smart_match") })).toBeNull();
    expect(screen.getByRole("button", { name: t("ui.common.audition_verify") })).toBeTruthy();
    expect(screen.getByRole("button", { name: t("ui.common.refresh_list") })).toBeTruthy();
  });

  it("搜索词与页码写入 URL，刷新后按 URL 恢复并继续翻页", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("page=2")) return jsonResponse(200, { tracks: [secondTrack], total: 101, skipped: 0 });
      return jsonResponse(200, { tracks: [track], total: 101, skipped: 0 });
    });
    vi.stubGlobal("fetch", fetchMock);

    renderDirs("/dirs?q=" + encodeURIComponent("晨曲") + "&page=2");
    expect((screen.getByPlaceholderText(t("ui.common.search_track_album_artist_filename")) as HTMLInputElement).value).toBe("晨曲");
    expect(await screen.findByText("第二页曲目")).toBeTruthy();
    expect(screen.getAllByText("第 2 / 2 页").length).toBe(2);
    const restored = fetchMock.mock.calls.map(([u]) => decodeURIComponent(String(u))).find((u) => u.includes("/api/tracks/page"));
    expect(restored).toContain("q=晨曲");
    expect(restored).toContain("page=2");

    fireEvent.change(screen.getByPlaceholderText(t("ui.common.search_track_album_artist_filename")), { target: { value: "第二页" } });
    await waitFor(() => expect(decodeURIComponent(screen.getByTestId("search").textContent || "")).toContain("q=第二页"));
    expect(screen.getByTestId("search").textContent).not.toContain("page=");

    fireEvent.click(await screen.findByRole("button", { name: t("ui.common.next") }));
    expect(await screen.findByText("第二页曲目")).toBeTruthy();
    expect(screen.getByTestId("search").textContent).toContain("page=2");
  });

  it("空结果时越界页码回退到第一页", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      if (String(input).startsWith("/api/tracks/page")) {
        return jsonResponse(200, { tracks: [], total: 0, skipped: 0 });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    renderDirs("/dirs?page=2");
    expect(await screen.findByText(t("ui.common.no_matching_tracks_in_this"))).toBeTruthy();
    await waitFor(() => expect(screen.getByTestId("search").textContent).not.toContain("page="));
    await waitFor(() => expect(screen.getByText("第 1 / 1 页")).toBeTruthy());
  });

  it("同 code 的多条问题徽章都渲染且不产生重复 key 警告", async () => {
    const issueTrack = {
      ...track,
      issues: [
        { code: "dup_code", label: "重复问题", level: "high" },
        { code: "dup_code", label: "重复问题", level: "warn" },
      ],
    } as unknown as Track;
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      if (String(input).startsWith("/api/tracks/page")) {
        return jsonResponse(200, { tracks: [issueTrack], total: 1, skipped: 0 });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});

    renderDirs();
    expect(await screen.findByText("晨曲")).toBeTruthy();
    expect(screen.getAllByText("重复问题").length).toBe(2);
    const keyWarnings = errSpy.mock.calls.filter((args) =>
      args.map((a) => String(a)).join(" ").includes("unique \"key\""),
    );
    expect(keyWarnings).toEqual([]);
  });
});