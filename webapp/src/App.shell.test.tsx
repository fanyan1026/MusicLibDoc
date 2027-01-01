// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor, waitForElementToBeRemoved, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("./components", () => ({
  JobBar: () => <div data-testid="jobbar" />,
  Toasts: () => <div data-testid="toasts" />,
}));
vi.mock("./views/AlbumsView", () => ({ default: () => <div data-testid="view-albums">albums</div> }));
vi.mock("./views/DirsView", () => ({ default: () => <div data-testid="view-dirs">dirs</div> }));
vi.mock("./views/PendingView", () => ({ default: () => <div data-testid="view-pending">pending</div> }));
vi.mock("./views/CueView", () => ({ default: () => <div data-testid="view-cue">cue</div> }));
vi.mock("./views/IntakeView", () => ({ default: () => <div data-testid="view-intake">intake</div> }));
vi.mock("./views/StatsView", () => ({ default: () => <div data-testid="view-stats">stats</div> }));
vi.mock("./views/LosslessView", () => ({ default: () => <div data-testid="view-lossless">lossless</div> }));
vi.mock("./views/JobsView", () => ({ default: () => <div data-testid="view-jobs">jobs</div> }));
vi.mock("./views/SettingsView", () => ({ default: () => <div data-testid="view-settings">settings</div> }));

import App, { shouldRedirectViewer } from "./App";
import { useAuth } from "./stores/auth";
import { useLibrary } from "./stores/library";
import { useStatus } from "./stores/status";
import { useTools } from "./stores/tools";
import { useUi } from "./stores/ui";
import type { Album } from "./api/types";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function lastToast() {
  const list = useUi.getState().toasts;
  return list[list.length - 1];
}

const toolsInitial = useTools.getState();
const statusInitial = useStatus.getState();

async function renderApp(path = "/albums") {
  const result = render(
    <MemoryRouter initialEntries={[path]}>
      <App />
    </MemoryRouter>,
  );
  // 页面改为路由懒加载：等当前路由的第一个页面 chunk 渲染出来再断言。
  await screen.findByTestId(/^view-/);
  return result;
}

beforeEach(() => {
  localStorage.clear();
  useUi.setState({ toasts: [], theme: "auto" });
  useUi.getState().setLang("zh-CN");
  useAuth.setState({ role: "admin", viewer: false, loaded: true });
  useLibrary.setState({
    albums: [],
    artists: [],
    config: null,
    stats: {},
    loading: false,
    loaded: true,
    error: null,
  });
  useStatus.setState({
    stats: {},
    job: null,
    running: [],
    queued: [],
    online: true,
    refresh: statusInitial.refresh,
  });
  useTools.setState({
    pending: null,
    pendingError: "",
    pendingLoading: false,
    cueItems: [],
    cueDir: "",
    cueError: "",
    cueLoading: false,
    intake: null,
    intakeScope: "pending",
    intakeError: "",
    intakeLoading: false,
    folder: "",
    loadPending: toolsInitial.loadPending,
    loadCue: toolsInitial.loadCue,
    loadIntake: toolsInitial.loadIntake,
    loadMoreIntake: toolsInitial.loadMoreIntake,
    setFolder: toolsInitial.setFolder,
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [], theme: "auto" });
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
  useLibrary.setState({ albums: [], artists: [], config: null, stats: {}, loading: false, error: null });
  useStatus.setState({ stats: {}, job: null, running: [], queued: [], online: true });
  useTools.setState({ pending: null, pendingError: "", pendingLoading: false, cueItems: [], cueDir: "", cueError: "", cueLoading: false, intake: null, intakeScope: "pending", intakeError: "", intakeLoading: false, folder: "" });
});

describe("App 权限分流与顶栏", () => {
  it("shouldRedirectViewer 仅对已探明的只读访客隐藏入口生效", () => {
    expect(shouldRedirectViewer(true, "viewer", "/dirs")).toBe(true);
    expect(shouldRedirectViewer(true, "viewer", "/settings")).toBe(true);
    expect(shouldRedirectViewer(true, "viewer", "/albums")).toBe(false);
    expect(shouldRedirectViewer(false, "viewer", "/dirs")).toBe(false);
    expect(shouldRedirectViewer(true, "admin", "/dirs")).toBe(false);
    expect(shouldRedirectViewer(true, "unknown", "/settings")).toBe(false);
  });

  it("只读访客访问设置页重定向到专辑页，隐藏目录/设置入口与写操作按钮", async () => {
    useAuth.setState({ role: "viewer", viewer: true, loaded: true });
    await renderApp("/settings");
    expect(await screen.findByTestId("view-albums")).toBeTruthy();
    expect(screen.queryByTestId("view-settings")).toBeNull();
    const nav = screen.getByRole("navigation", { name: "功能入口" });
    expect(within(nav).queryByRole("link", { name: "乐库目录" })).toBeNull();
    expect(within(nav).queryByRole("link", { name: "设置面板" })).toBeNull();
    expect(within(nav).getByRole("link", { name: "乐库专辑" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "扫描音乐库" })).toBeNull();
    expect(screen.queryByRole("button", { name: "全自动整理" })).toBeNull();
    expect(screen.queryByTitle("更多扫描选项")).toBeNull();
  });

  it("未探明身份时访问设置页不提前重定向", async () => {
    useAuth.setState({ role: "unknown", viewer: true, loaded: false });
    await renderApp("/settings");
    expect(screen.getByTestId("view-settings")).toBeTruthy();
    expect(screen.queryByTestId("view-albums")).toBeNull();
  });

  it("顶栏展示统计、离线提示、语言与主题切换", async () => {
    useStatus.setState({
      online: false,
      stats: { tracks: 10, missing: 2, bad: 1, warn: 3, info: 4, ok: 5 },
    });
    await renderApp("/albums");
    expect(screen.getByText("连接中断，正在重试…")).toBeTruthy();
    const statLabels = Array.from(document.querySelectorAll(".stats dt")).map((x) => x.textContent);
    const statValues = Array.from(document.querySelectorAll(".stats dd")).map((x) => x.textContent);
    expect(statLabels).toEqual(["曲目", "缺歌词", "严重", "警告", "正常"]);
    expect(statValues).toEqual(["10", "2", "1", "7", "5"]);

    fireEvent.change(screen.getByTitle("外观：自动 / 浅色 / 深色"), { target: { value: "dark" } });
    expect(useUi.getState().theme).toBe("dark");
    fireEvent.change(screen.getByTitle("切换界面语言"), { target: { value: "en" } });
    expect(useUi.getState().lang).toBe("en");

    act(() => {
      useStatus.setState({ online: true });
    });
    expect(screen.queryByText("连接中断，正在重试…")).toBeNull();
  });
});

describe("App 扫描与全自动整理", () => {
  it("扫描按钮、下拉菜单的增量/强制扫描、菜单关闭路径与失败提示", async () => {
    const refresh = vi.fn(async () => undefined);
    useStatus.setState({ refresh });
    let failScan = false;
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/scan" && init?.method === "POST") {
        if (failScan) return jsonResponse(500, { error: "扫描启动失败" });
        return jsonResponse(200, { ok: true });
      }
      return jsonResponse(404, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    await renderApp("/albums");
    fireEvent.click(screen.getByRole("button", { name: "扫描音乐库" }));
    await waitFor(() => expect(lastToast()).toMatchObject({
      kind: "ok",
      text: "已开始扫描音乐库（只处理新增/变更，进度见底部任务条）",
    }));
    expect(fetchMock).toHaveBeenLastCalledWith(
      "/api/scan",
      expect.objectContaining({ method: "POST", body: JSON.stringify({ bi: "std" }) }),
    );
    await waitFor(() => expect(refresh).toHaveBeenCalled());

    const caret = screen.getByTitle("更多扫描选项");
    fireEvent.click(caret);
    expect(screen.getByRole("menu")).toBeTruthy();
    fireEvent.click(caret);
    expect(screen.queryByRole("menu")).toBeNull();

    fireEvent.click(caret);
    fireEvent.click(screen.getByRole("menuitem", { name: /增量扫描/ }));
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
    expect(screen.queryByRole("menu")).toBeNull();

    fireEvent.click(caret);
    fireEvent.click(screen.getByRole("menuitem", { name: /强制重新扫描/ }));
    await waitFor(() => expect(lastToast()).toMatchObject({
      kind: "ok",
      text: "已开始强制全量重扫（进度见底部任务条）",
    }));
    expect(fetchMock).toHaveBeenLastCalledWith(
      "/api/scan",
      expect.objectContaining({ method: "POST", body: JSON.stringify({ bi: "std", full: true }) }),
    );

    // 菜单关闭：Esc、点击外部、resize、scroll。
    fireEvent.click(caret);
    fireEvent.keyDown(document, { key: "Escape" });
    expect(screen.queryByRole("menu")).toBeNull();
    fireEvent.click(caret);
    fireEvent.mouseDown(document.body);
    expect(screen.queryByRole("menu")).toBeNull();
    fireEvent.click(caret);
    fireEvent.resize(window);
    expect(screen.queryByRole("menu")).toBeNull();
    fireEvent.click(caret);
    fireEvent.scroll(window);
    expect(screen.queryByRole("menu")).toBeNull();

    failScan = true;
    fireEvent.click(screen.getByRole("button", { name: "扫描音乐库" }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "扫描启动失败" }));
  });

  it("扫描中显示进度条并禁用扫描按钮，取消中/自动任务也视为扫描中", async () => {
    useStatus.setState({
      running: [{ id: "s1", kind: "scan", status: "running", progress: 25, total: 100, message: "扫描中" }],
    });
    await renderApp("/albums");
    const btn = screen.getByRole("button", { name: "扫描中 25%" }) as HTMLButtonElement;
    expect(btn.disabled).toBe(true);
    expect(screen.getByTitle("更多扫描选项").hasAttribute("disabled")).toBe(true);
    const bar = screen.getByRole("progressbar");
    expect(bar.getAttribute("aria-valuenow")).toBe("25");
    expect(bar.textContent).toContain("25%");

    cleanup();
    useStatus.setState({
      running: [{ id: "s2", kind: "auto", status: "cancelling", progress: 1, total: 2 }],
    });
    await renderApp("/albums");
    expect(screen.getByRole("button", { name: "扫描中 50%" })).toBeTruthy();
    expect(screen.getByRole("progressbar").getAttribute("aria-valuenow")).toBe("50");
  });

  it("非扫描任务运行时仍显示任务条，但任务列表页隐藏顶部任务条", async () => {
    useStatus.setState({
      running: [{ id: "o1", kind: "organize", status: "running", progress: 1, total: 2 }],
    });
    await renderApp("/albums");
    expect(screen.getByTestId("jobbar")).toBeTruthy();
    expect(screen.getByRole("button", { name: "扫描音乐库" })).toBeTruthy();

    cleanup();
    await renderApp("/jobs");
    expect(screen.getByTestId("view-jobs")).toBeTruthy();
    expect(screen.queryByTestId("jobbar")).toBeNull();
  });

  it("全自动整理成功后提示并跳任务页，失败时留在原页提示错误", async () => {
    let fail = false;
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input) === "/api/auto" && init?.method === "POST") {
        if (fail) return jsonResponse(500, { error: "自动整理启动失败" });
        return jsonResponse(200, { ok: true });
      }
      return jsonResponse(404, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    await renderApp("/albums");
    fireEvent.click(screen.getByRole("button", { name: "全自动整理" }));
    expect(await screen.findByTestId("view-jobs")).toBeTruthy();
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "已开始全自动整理" }));
    expect(fetchMock).toHaveBeenLastCalledWith(
      "/api/auto",
      expect.objectContaining({ method: "POST", body: "{}" }),
    );

    cleanup();
    fail = true;
    await renderApp("/albums");
    fireEvent.click(screen.getByRole("button", { name: "全自动整理" }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "自动整理启动失败" }));
    expect(screen.getByTestId("view-albums")).toBeTruthy();
    expect(screen.queryByTestId("view-jobs")).toBeNull();
  });
});

describe("App 左侧列表与手机抽屉", () => {
  it("专辑页歌手列表：从专辑聚合兜底、筛选、切换排序与选中全部/单个歌手", async () => {
    useLibrary.setState({
      artists: [],
      albums: [
        { id: "a1", name: "A", artist: "Beta", artist_id: "ar2", state: "none", stats: { tracks: 2 } },
        { id: "a2", name: "B", artist: "", artist_id: "ar1", state: "none", stats: { tracks: 1 } },
        { id: "a3", name: "C", artist: "Alpha", artist_id: "ar3", state: "none", stats: { tracks: 3 } },
        { id: "a4", name: "D", artist: "Beta", artist_id: "ar2", state: "none", stats: { tracks: 1 } },
      ] as unknown as Album[],
    });
    await renderApp("/albums");
    const nav = screen.getByRole("navigation", { name: "歌手列表" });
    const all = within(nav).getByRole("button", { name: /全部歌手/ });
    expect(all.className).toContain("active");
    expect(all.textContent).toContain("4");
    const rowNames = () => within(nav).getAllByTitle(/.*/).map((el) => el.getAttribute("title"));
    expect(rowNames()).toEqual(["Beta", "未知艺术家", "Alpha"]);

    // 切换为按名称排序。
    fireEvent.click(screen.getByTitle("在按数量 / 按名称之间切换"));
    expect(screen.getByTitle("在按数量 / 按名称之间切换").textContent).toBe("按名称");
    expect(rowNames()).toEqual(["未知艺术家", "Alpha", "Beta"]);
    // 再切回按数量。
    fireEvent.click(screen.getByTitle("在按数量 / 按名称之间切换"));
    expect(screen.getByTitle("在按数量 / 按名称之间切换").textContent).toBe("按数量");
    expect(rowNames()).toEqual(["Beta", "未知艺术家", "Alpha"]);

    // 切换到英文：聚合兜底的艺人名必须随语言刷新，不能缓存中文或露出硬编码。
    act(() => {
      useUi.getState().setLang("en");
    });
    expect(rowNames()).toContain("Unknown artist");
    expect(rowNames()).not.toContain("未知艺术家");
    act(() => {
      useUi.getState().setLang("zh-CN");
    });
    expect(rowNames()).toContain("未知艺术家");

    const search = screen.getByPlaceholderText("筛选歌手") as HTMLInputElement;
    fireEvent.change(search, { target: { value: "zzz" } });
    expect(within(nav).getByText("没有匹配的歌手")).toBeTruthy();
    fireEvent.change(search, { target: { value: "bet" } });
    expect(within(nav).getByTitle("Beta")).toBeTruthy();
    expect(within(nav).queryByTitle("Alpha")).toBeNull();

    fireEvent.click(within(nav).getByTitle("Beta"));
    expect(within(nav).getByTitle("Beta").className).toContain("active");
    expect(all.className).not.toContain("active");
    fireEvent.click(all);
    expect(all.className).toContain("active");

    // artists 存在时优先使用 artists 数据（名称/数量缺省兜底）。
    cleanup();
    useLibrary.setState({
      artists: [
        { id: "x1", name: "", album_count: 0 },
        { id: "x2", name: "Known", album_count: 2 },
      ] as never,
    });
    await renderApp("/albums");
    const nav2 = screen.getByRole("navigation", { name: "歌手列表" });
    expect(within(nav2).getByTitle("x1").textContent).toContain("0");
    expect(within(nav2).getByTitle("Known").textContent).toContain("2");
  });

  it("目录页目录树：折叠/展开、搜索自动展开与筛选、选择目录/全部目录", async () => {
    useLibrary.setState({
      config: { music_dirs: ["/vol/music"] } as never,
      albums: [
        { id: "a1", name: "A", artist: "X", artist_id: "x", dir: "/vol/music/root1", state: "none", stats: { tracks: 1 } },
        { id: "a2", name: "B", artist: "X", artist_id: "x", dir: "/vol/music/root1/sub", state: "none", stats: { tracks: 1 } },
        { id: "a3", name: "C", artist: "X", artist_id: "x", dir: "/vol/music/root2", state: "none", stats: { tracks: 1 } },
      ] as unknown as Album[],
    });
    await renderApp("/dirs");
    expect(screen.getByTestId("view-dirs")).toBeTruthy();
    const nav = screen.getByRole("navigation", { name: "目录列表" });
    expect(within(nav).getByTitle("vol/music/root1/sub")).toBeTruthy();
    expect(within(nav).getByTitle("vol/music/root1").textContent).toContain("2");
    expect(within(nav).getByTitle("vol/music/root2").textContent).toContain("1");

    // 折叠 root1 后子目录隐藏，再展开恢复。
    const toggle = within(nav).getByLabelText("折叠 root1");
    fireEvent.click(toggle);
    expect(within(nav).queryByTitle("vol/music/root1/sub")).toBeNull();
    expect(within(nav).getByLabelText("展开 root1")).toBeTruthy();
    expect(within(nav).getByTitle("vol/music/root1").className).not.toContain("active");
    fireEvent.click(within(nav).getByLabelText("展开 root1"));
    expect(within(nav).getByTitle("vol/music/root1/sub")).toBeTruthy();

    // 搜索时自动展开被折叠的层级，只保留命中的目录。
    fireEvent.click(within(nav).getByLabelText("折叠 root1"));
    expect(within(nav).queryByTitle("vol/music/root1/sub")).toBeNull();
    const search = screen.getByPlaceholderText("筛选目录") as HTMLInputElement;
    fireEvent.change(search, { target: { value: "sub" } });
    expect(within(nav).getByTitle("vol/music/root1/sub")).toBeTruthy();
    expect(within(nav).queryByTitle("vol/music/root2")).toBeNull();

    fireEvent.change(search, { target: { value: "no-such-dir" } });
    expect(within(nav).getByText("没有匹配的目录")).toBeTruthy();
    fireEvent.change(search, { target: { value: "" } });

    fireEvent.click(within(nav).getByTitle("vol/music/root1"));
    expect(within(nav).getByTitle("vol/music/root1").className).toContain("active");
    const all = within(nav).getByRole("button", { name: /全部目录/ });
    expect(all.textContent).toContain("1 个根");
    fireEvent.click(all);
    expect(all.className).toContain("active");
    expect(within(nav).getByTitle("vol/music/root1").className).not.toContain("active");

    // 叶子节点没有折叠按钮。
    expect(within(within(nav).getByTitle("vol/music/root2")).queryByRole("button")).toBeNull();
    expect(screen.getByTitle("打开目录树侧栏")).toBeTruthy();
  });

  it("大库左栏首屏只渲染 200 项，点显示全部展开，筛选变化后重置", async () => {
    const manyArtists = Array.from({ length: 205 }, (_, i) => ({ id: `ar${i}`, name: `Artist ${String(i).padStart(3, "0")}`, album_count: i + 1 }));
    const manyAlbums = Array.from({ length: 205 }, (_, i) => ({
      id: `al${i}`,
      name: `Album ${i}`,
      artist: `Artist ${String(i).padStart(3, "0")}`,
      artist_id: `ar${i}`,
      dir: `/vol/music/r${String(i).padStart(3, "0")}`,
      state: "none",
      stats: { tracks: 1 },
    }));
    useLibrary.setState({ config: { music_dirs: ["/vol/music"] } as never, artists: manyArtists as never, albums: manyAlbums as never });
    await renderApp("/albums");
    const nav = screen.getByRole("navigation", { name: "歌手列表" });
    expect(within(nav).getAllByTitle(/^Artist /)).toHaveLength(200);
    const more = within(nav).getByRole("button", { name: /显示全部/ });
    expect(more.textContent).toContain("205");
    fireEvent.click(more);
    expect(within(nav).getAllByTitle(/^Artist /)).toHaveLength(205);
    expect(within(nav).queryByRole("button", { name: /显示全部/ })).toBeNull();
    fireEvent.change(screen.getByPlaceholderText("筛选歌手"), { target: { value: "Artist" } });
    expect(within(nav).getAllByTitle(/^Artist /)).toHaveLength(200);
    expect(within(nav).getByRole("button", { name: /显示全部/ })).toBeTruthy();

    cleanup();
    useLibrary.setState({ config: { music_dirs: ["/vol/music"] } as never, albums: manyAlbums as never, artists: [] });
    await renderApp("/dirs");
    const dirNav = screen.getByRole("navigation", { name: "目录列表" });
    expect(within(dirNav).getAllByTitle(/^vol\/music/)).toHaveLength(200);
    fireEvent.click(within(dirNav).getByRole("button", { name: /显示全部/ }));
    expect(within(dirNav).getAllByTitle(/^vol\/music/)).toHaveLength(206);
  });

  it("待整理项：文件夹聚合、搜索、空态/加载/错误态与选择文件夹", async () => {
    useTools.setState({
      pending: {
        items: [
          { src: "/music/inbox/a.flac" },
          { src: "/music/inbox/b.flac" },
          { src: "/music/other/c.flac" },
          { src: "D:\\win\\d.flac" },
        ],
      } as never,
      pendingLoading: false,
      folder: "",
    });
    await renderApp("/pending");
    const nav = screen.getByRole("navigation", { name: "待整理文件夹" });
    expect(within(nav).getByRole("button", { name: /全部文件夹/ }).textContent).toContain("4");
    expect(within(nav).getByTitle("/music/inbox").textContent).toContain("2");
    expect(within(nav).getByTitle("/music/other").textContent).toContain("1");
    expect(within(nav).getByTitle("D:/win").textContent).toContain("1");
    expect(screen.getByTitle("打开筛选侧栏")).toBeTruthy();

    const search = screen.getByPlaceholderText("筛选文件夹") as HTMLInputElement;
    fireEvent.change(search, { target: { value: "music" } });
    expect(within(nav).queryByTitle("D:/win")).toBeNull();
    expect(within(nav).getByRole("button", { name: /全部文件夹/ }).textContent).toContain("3");

    fireEvent.click(within(nav).getByTitle("/music/inbox"));
    expect(useTools.getState().folder).toBe("/music/inbox");
    await waitFor(() => expect(within(nav).getByTitle("/music/inbox").className).toContain("active"));
    fireEvent.click(within(nav).getByRole("button", { name: /全部文件夹/ }));
    expect(useTools.getState().folder).toBe("");

    // 错误提示与加载/空态（pendingLoading 为 true 时不会自动请求）。
    cleanup();
    useTools.setState({ pending: null, pendingError: "预览接口失败", pendingLoading: true, folder: "" });
    await renderApp("/pending");
    expect(screen.getByText("预览接口失败")).toBeTruthy();
    expect(screen.queryByText(/待整理目录是空的|正在读取…/)).toBeNull();

    cleanup();
    useTools.setState({ pending: null, pendingError: "", pendingLoading: true });
    await renderApp("/pending");
    expect(screen.getByText("正在读取…")).toBeTruthy();
    act(() => {
      useTools.setState({ pendingLoading: false });
    });
    expect(screen.getByText("待整理目录是空的")).toBeTruthy();
  });

  it("音轨分割：目录分组、根目录、搜索与错误/加载/空态", async () => {
    useTools.setState({
      cueItems: [
        { cue: "/music/cue/a.cue" },
        { cue: "C:\\music\\cue\\b.cue" },
        { cue: "root.cue" },
      ] as never,
      cueLoading: false,
      cueError: "",
    });
    await renderApp("/cue");
    const nav = screen.getByRole("navigation", { name: "CUE 目录" });
    expect(within(nav).getByTitle("/music/cue").textContent).toContain("1");
    expect(within(nav).getByTitle("C:/music/cue").textContent).toContain("1");
    expect(within(nav).getByTitle("（根目录）").textContent).toContain("1");
    expect(screen.getByTitle("打开筛选侧栏")).toBeTruthy();

    const search = screen.getByPlaceholderText("筛选目录") as HTMLInputElement;
    fireEvent.change(search, { target: { value: "cue" } });
    expect(within(nav).getByTitle("/music/cue")).toBeTruthy();
    expect(within(nav).queryByTitle("（根目录）")).toBeNull();

    cleanup();
    useTools.setState({ cueItems: [], cueError: "扫描失败", cueLoading: true });
    await renderApp("/cue");
    expect(screen.getByText("扫描失败")).toBeTruthy();
    expect(screen.queryByText(/正在扫描…|没有发现整轨/)).toBeNull();

    cleanup();
    useTools.setState({ cueItems: [], cueError: "", cueLoading: true });
    await renderApp("/cue");
    expect(screen.getByText("正在扫描…")).toBeTruthy();
    act(() => {
      useTools.setState({ cueLoading: false });
    });
    expect(screen.getByText("没有发现整轨 + .cue")).toBeTruthy();
  });

  it("最近入库侧栏：待确认/已确认数量、点击切换范围与请求参数", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("/api/intake/recent?scope=confirmed")) {
        return jsonResponse(200, { items: [], total: 0, queue: 2, confirmed: 3 });
      }
      if (url.includes("/api/intake/recent?scope=pending")) {
        return jsonResponse(200, { items: [], total: 0, queue: 4, confirmed: 3 });
      }
      return jsonResponse(404, {});
    });
    vi.stubGlobal("fetch", fetchMock);
    useTools.setState({
      intake: { items: [], total: 0, queue: 2, confirmed: 2 },
      intakeScope: "pending",
      intakeLoading: false,
    });
    await renderApp("/intake");
    const nav = screen.getByRole("navigation", { name: "入库范围" });
    expect(within(nav).getByRole("button", { name: /待确认/ }).className).toContain("active");
    expect(within(nav).getByRole("button", { name: /已确认/ }).textContent).toContain("2");

    fireEvent.click(within(nav).getByRole("button", { name: /已确认/ }));
    await waitFor(() => expect(useTools.getState().intakeScope).toBe("confirmed"));
    expect(await within(nav).findByRole("button", { name: /待确认/ })).toBeTruthy();
    expect(within(nav).getByRole("button", { name: /已确认/ }).textContent).toContain("3");
    expect(within(nav).getByRole("button", { name: /已确认/ }).className).toContain("active");
    expect(fetchMock.mock.calls.some(([u]) => String(u).includes("scope=confirmed"))).toBe(true);

    fireEvent.click(within(nav).getByRole("button", { name: /待确认/ }));
    await waitFor(() => expect(useTools.getState().intakeScope).toBe("pending"));
    expect(await within(nav).findByRole("button", { name: /待确认/ })).toBeTruthy();
    expect(within(nav).getByRole("button", { name: /待确认/ }).textContent).toContain("4");
  });

  it("手机侧栏抽屉：打开歌手列表、点击遮罩/关闭按钮，更多入口可导航并收起", async () => {
    useLibrary.setState({
      artists: [{ id: "x", name: "Known", album_count: 1 }] as never,
      albums: [] as Album[],
    });
    await renderApp("/albums");
    const openList = screen.getByTitle("打开歌手侧栏");
    fireEvent.click(openList);
    const sheet = document.querySelector(".sheet") as HTMLElement;
    expect(within(sheet).getByText("歌手", { selector: "strong" })).toBeTruthy();
    expect(within(sheet).getByTitle("Known")).toBeTruthy();
    fireEvent.click(within(sheet).getByRole("button", { name: "关闭" }));
    expect(document.querySelector(".sheet")).toBeNull();

    fireEvent.click(openList);
    fireEvent.click(document.querySelector(".sheet-backdrop") as HTMLElement);
    expect(document.querySelector(".sheet")).toBeNull();

    // 更多入口：展示非主入口并点击导航，路由变化后抽屉自动关闭。
    const tabbar = document.querySelector(".tabbar") as HTMLElement;
    fireEvent.click(within(tabbar).getByRole("button", { name: /更多/ }));
    const moreSheet = document.querySelector(".sheet") as HTMLElement;
    expect(within(moreSheet).getByText("更多入口")).toBeTruthy();
    expect(within(moreSheet).getByRole("link", { name: "入库统计" })).toBeTruthy();
    expect(within(moreSheet).getByRole("link", { name: "无损检测" })).toBeTruthy();
    expect(within(moreSheet).getByRole("link", { name: "音轨分割" })).toBeTruthy();
    expect(within(moreSheet).getByRole("link", { name: "最近入库" })).toBeTruthy();
    const sheetRemoved = waitForElementToBeRemoved(() => document.querySelector(".sheet"));
    fireEvent.click(within(moreSheet).getByRole("link", { name: "入库统计" }));
    await sheetRemoved;
    expect(await screen.findByTestId("view-stats")).toBeTruthy();
  });

  it("其它路由页不显示侧栏抽屉按钮，未知路由回落到专辑页", async () => {
    await renderApp("/stats");
    expect(screen.getByTestId("view-stats")).toBeTruthy();
    expect(screen.queryByTitle(/打开.*侧栏/)).toBeNull();
    cleanup();
    await renderApp("/not-a-route");
    expect(screen.getByTestId("view-albums")).toBeTruthy();
    cleanup();
    await renderApp("/");
    expect(screen.getByTestId("view-albums")).toBeTruthy();
    expect(screen.getByTitle("打开歌手侧栏")).toBeTruthy();
  });
});