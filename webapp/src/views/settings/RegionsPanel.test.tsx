// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useAuth } from "../../stores/auth";
import { useUi } from "../../stores/ui";
import { AliasSuggestPanel, RegionsPanel } from "./RegionsPanel";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function deferred<T>() {
  let resolve: (v: T) => void = () => undefined;
  const promise = new Promise<T>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

function lastToast() {
  const list = useUi.getState().toasts;
  return list[list.length - 1];
}

const regionData = {
  total: 6,
  online: 1,
  manual: 1,
  onlineMiss: 1,
  builtinMiss: 1,
  fallback: 1,
  builtin: 2,
  default: "欧美",
  truncated: true,
  cats: [{ name: "华语" }, { name: "欧美" }, { dir: "纯音乐" }],
  items: [
    { key: "k1", name: "歌手甲", code: "CN", category: "华语", manual: true, base: "华语", source: "musicbrainz" },
    { key: "k2", name: "歌手乙", code: "", area: "US", category: "", fallback: true, source: "musicbrainz-miss" },
    { key: "歌手丙", name: "", code: "JP", category: "日语", source: "musicbrainz" },
    { key: "k4", name: "歌手丁", code: "KR", category: "韩语", source: "local" },
    { key: "k5", name: "歌手戊", code: "", area: "", category: "", source: "custom" },
    { key: "k6", name: "歌手己", code: "", category: "", source: "musicbrainz" },
  ],
};

beforeEach(() => {
  localStorage.clear();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "admin", viewer: false, loaded: true });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
});

describe("RegionsPanel 歌手地区分配表", () => {
  it("加载中展示提示，加载后展示汇总、截断提示、来源徽标与未归类筛选项", async () => {
    const pending = deferred<Response>();
    const fetchMock = vi.fn(async () => pending.promise);
    vi.stubGlobal("fetch", fetchMock);
    render(<RegionsPanel />);
    expect(screen.getByText("正在读取地区缓存…")).toBeTruthy();
    expect(fetchMock).toHaveBeenCalledWith("/api/artist-regions", expect.anything());

    pending.resolve(jsonResponse(200, regionData));
    expect(
      await screen.findByText(
        "已展示 6 位：联网识别 1 位，手工 1 位，联网未识别保留兜底 2 位，走兜底类别 1 位；内置离线兜底 2 位；默认兜底类别「欧美」",
      ),
    ).toBeTruthy();
    expect(screen.getByText("表格只显示前 500 行，完整数据在 data/artist_region.json。")).toBeTruthy();
    const rows = () => Array.from(document.querySelectorAll<HTMLElement>("tbody tr"));
    expect(rows()).toHaveLength(6);
    expect(within(rows()[0]).getByText("歌手甲")).toBeTruthy();
    expect(within(rows()[0]).getByText("手工")).toBeTruthy();
    expect(within(rows()[0]).getByText("CN")).toBeTruthy();
    expect(within(rows()[0]).getAllByText("华语").length).toBe(2);
    expect((within(rows()[0]).getByRole("combobox") as HTMLSelectElement).value).toBe("华语");

    expect(within(rows()[1]).getByText("歌手乙")).toBeTruthy();
    expect(within(rows()[1]).getByText("联网未识别·保留内置")).toBeTruthy();
    expect(within(rows()[1]).getByText("兜底")).toBeTruthy();
    expect(within(rows()[1]).getByText("US")).toBeTruthy();
    expect(within(rows()[1]).getByText("未归类")).toBeTruthy();
    expect((within(rows()[1]).getByRole("combobox") as HTMLSelectElement).value).toBe("");

    expect(within(rows()[2]).getByText("歌手丙")).toBeTruthy();
    expect(within(rows()[2]).getByText("联网")).toBeTruthy();
    expect(within(rows()[3]).getByText("内置")).toBeTruthy();
    expect(within(rows()[4]).getByText("—")).toBeTruthy();
    expect(within(rows()[5]).getByText("联网未识别")).toBeTruthy();
    expect(within(rows()[0]).getAllByRole("option").map((o) => o.textContent)).toEqual([
      "自动判定",
      "华语",
      "欧美",
      "纯音乐",
    ]);

    const filter = screen.getByRole("checkbox", { name: "只看未归类/兜底" });
    fireEvent.click(filter);
    expect(rows()).toHaveLength(3);
    expect(screen.queryByText("歌手甲")).toBeNull();
    expect(screen.getByText("歌手乙")).toBeTruthy();
    fireEvent.click(filter);
    expect(rows()).toHaveLength(6);
  });

  it("手工分类保存成功/恢复自动判定/失败回滚草稿值，并处理旧请求乱序", async () => {
    const calls: Array<{ url: string; method: string; body?: string }> = [];
    let failManual: string | null = null;
    const loads: Array<ReturnType<typeof deferred<Response>>> = [];
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method || "GET";
      if (url === "/api/artist-regions" && method === "GET") {
        const p = deferred<Response>();
        loads.push(p);
        return p.promise;
      }
      calls.push({ url, method, body: init?.body ? String(init.body) : undefined });
      if (url === "/api/artist-regions/manual") {
        if (failManual) return jsonResponse(500, { error: failManual });
        return jsonResponse(200, { ok: true });
      }
      return jsonResponse(404, { error: "not found" });
    });
    vi.stubGlobal("fetch", fetchMock);
    render(<RegionsPanel />);
    loads[0].resolve(jsonResponse(200, regionData));
    expect(await screen.findByText("歌手甲")).toBeTruthy();
    const rows = () => Array.from(document.querySelectorAll<HTMLElement>("tbody tr"));

    // 手动归到华语：先设置草稿值，接口成功后提示并重新加载。
    const select = within(rows()[1]).getByRole("combobox") as HTMLSelectElement;
    fireEvent.change(select, { target: { value: "华语" } });
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "已归到「华语」" }));
    expect(calls[0]).toEqual({
      url: "/api/artist-regions/manual",
      method: "POST",
      body: JSON.stringify({ artist: "歌手乙", category: "华语" }),
    });
    await waitFor(() => expect(loads.length).toBe(2));
    loads[1].resolve(jsonResponse(200, regionData));
    await waitFor(() => expect((screen.getByRole("button", { name: "刷新表格" }) as HTMLButtonElement).disabled).toBe(false));

    // 连续两次刷新：先返回新请求，再返回旧请求，旧响应不能覆盖新数据。
    fireEvent.click(screen.getByRole("button", { name: "刷新表格" }));
    fireEvent.click(screen.getByRole("button", { name: "刷新表格" }));
    await waitFor(() => expect(loads.length).toBe(4));
    loads[3].resolve(jsonResponse(200, { ...regionData, total: 99, items: [regionData.items[0]] }));
    expect(await screen.findByText("已展示 99 位", { exact: false })).toBeTruthy();
    loads[2].resolve(jsonResponse(200, { ...regionData, total: 7, items: [regionData.items[1]] }));
    await act(async () => {
      await Promise.resolve();
    });
    expect(screen.getByText("已展示 99 位", { exact: false })).toBeTruthy();
    expect(screen.getByText("歌手甲")).toBeTruthy();
    expect(screen.queryByText("歌手乙")).toBeNull();

    // 恢复自动判定：category 为空字符串；成功后重新加载恢复完整表格。
    calls.length = 0;
    fireEvent.change(within(rows()[0]).getByRole("combobox"), { target: { value: "" } });
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "已恢复自动判定" }));
    expect(JSON.parse(calls[0].body || "{}")).toEqual({ artist: "歌手甲", category: "" });
    await waitFor(() => expect(loads.length).toBe(5));
    loads[4].resolve(jsonResponse(200, regionData));
    expect(await screen.findByText("歌手乙")).toBeTruthy();

    // 保存失败必须回滚下拉草稿值到服务端状态（非手工为空）。
    calls.length = 0;
    failManual = "地区保存失败";
    const retrySelect = within(rows()[1]).getByRole("combobox") as HTMLSelectElement;
    fireEvent.change(retrySelect, { target: { value: "欧美" } });
    await waitFor(() => expect(lastToast()?.kind === "err").toBe(true));
    expect(lastToast()?.text).toContain("地区保存失败");
    await waitFor(() => expect(retrySelect.value).toBe(""));
  });

  it("开始识别/联网重查/刷新按钮互斥禁用，忘记需确认并正确处理错误", async () => {
    let failCheck: string | null = null;
    let failForget: string | null = null;
    let checkPending: ReturnType<typeof deferred<Response>> | null = null;
    let loadCount = 0;
    const posts: Array<{ url: string; body: unknown }> = [];
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method || "GET";
      if (url === "/api/artist-regions" && method === "GET") {
        loadCount += 1;
        return jsonResponse(200, regionData);
      }
      const body = init?.body ? JSON.parse(String(init.body)) : {};
      posts.push({ url, body });
      if (url === "/api/artist-regions/check") {
        if (failCheck) return jsonResponse(500, { error: failCheck });
        if (checkPending) {
          const p = checkPending;
          checkPending = null;
          return p.promise;
        }
        return jsonResponse(200, { ok: true });
      }
      if (url === "/api/artist-regions/forget") {
        if (failForget) return jsonResponse(500, { error: failForget });
        return jsonResponse(200, { ok: true });
      }
      return jsonResponse(404, { error: "not found" });
    });
    vi.stubGlobal("fetch", fetchMock);
    render(<RegionsPanel />);
    expect(await screen.findByText("歌手甲")).toBeTruthy();

    // 开始识别：排队期间所有动作按钮禁用。
    const pendingCheck = deferred<Response>();
    checkPending = pendingCheck;
    fireEvent.click(screen.getByRole("button", { name: "开始识别歌手地区" }));
    expect(screen.getByRole("button", { name: "刷新表格" }).hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("button", { name: "开始识别歌手地区" }).hasAttribute("disabled")).toBe(true);
    pendingCheck.resolve(jsonResponse(200, { ok: true }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "已开始识别歌手地区，进度见任务条" }));
    expect(posts[0]).toEqual({ url: "/api/artist-regions/check", body: { force: false } });
    await waitFor(() => expect((screen.getByRole("button", { name: "刷新表格" }) as HTMLButtonElement).disabled).toBe(false));

    // 联网重查：force=true。
    fireEvent.click(screen.getByRole("button", { name: "联网重查内置项" }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "已开始联网重查内置/未识别歌手，进度见任务条" }));
    expect(posts[1]).toEqual({ url: "/api/artist-regions/check", body: { force: true } });

    // 识别失败提示错误并恢复按钮。
    failCheck = "识别队列不可用";
    fireEvent.click(screen.getByRole("button", { name: "开始识别歌手地区" }));
    await waitFor(() => expect(lastToast()?.kind === "err" && lastToast()!.text.includes("识别队列不可用")).toBe(true));
    await waitFor(() => expect((screen.getByRole("button", { name: "开始识别歌手地区" }) as HTMLButtonElement).disabled).toBe(false));
    failCheck = null;

    // 刷新表格重新拉取地区数据。
    const beforeLoads = loadCount;
    fireEvent.click(screen.getByRole("button", { name: "刷新表格" }));
    await waitFor(() => expect(loadCount).toBe(beforeLoads + 1));
    const rows = () => Array.from(document.querySelectorAll<HTMLElement>("tbody tr"));

    // 忘记：取消确认不发请求；确认后 POST 并重载。
    const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
    posts.length = 0;
    fireEvent.click(within(rows()[0]).getByRole("button", { name: "忘记" }));
    expect(confirm).toHaveBeenCalledTimes(1);
    expect(posts).toHaveLength(0);
    confirm.mockReturnValue(true);
    fireEvent.click(within(rows()[0]).getByRole("button", { name: "忘记" }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "已从缓存删除" }));
    expect(posts[0]).toEqual({ url: "/api/artist-regions/forget", body: { artist: "歌手甲" } });

    // 忘记失败提示错误。
    failForget = "删缓存失败";
    await waitFor(() => expect((within(rows()[0]).getByRole("button", { name: "忘记" }) as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(within(rows()[0]).getByRole("button", { name: "忘记" }));
    await waitFor(() => expect(lastToast()?.kind === "err" && lastToast()!.text.includes("删缓存失败")).toBe(true));
  });

  it("空结果、筛选无匹配、加载失败与只读访客状态", async () => {
    let mode: "empty" | "fail" | "ok" = "empty";
    vi.stubGlobal("fetch", vi.fn(async () => {
      if (mode === "fail") return jsonResponse(500, { error: "地区接口失败" });
      if (mode === "empty") return jsonResponse(200, { total: 0, items: [], cats: [] });
      return jsonResponse(200, regionData);
    }));
    const { unmount } = render(<RegionsPanel />);
    expect(await screen.findByText("还没有识别结果，点「开始识别歌手地区」。")).toBeTruthy();
    fireEvent.click(screen.getByRole("checkbox", { name: "只看未归类/兜底" }));
    expect(screen.getByText("没有未归类/兜底的歌手。")).toBeTruthy();
    unmount();

    mode = "fail";
    render(<RegionsPanel />);
    await waitFor(() => expect(lastToast()?.kind === "err" && lastToast()!.text.includes("地区接口失败")).toBe(true));
    cleanup();

    useAuth.setState({ role: "viewer", viewer: true, loaded: true });
    mode = "ok";
    render(<RegionsPanel />);
    expect(await screen.findByText("歌手甲")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "开始识别歌手地区" })).toBeNull();
    expect(screen.queryByRole("button", { name: "联网重查内置项" })).toBeNull();
    expect(screen.queryByRole("button", { name: "忘记" })).toBeNull();
    expect(screen.getByRole("button", { name: "刷新表格" })).toBeTruthy();
    expect((screen.getAllByRole("combobox")[0] as HTMLSelectElement).disabled).toBe(true);
  });
});

describe("AliasSuggestPanel 歌手别名建议", () => {
  it("提交查询任务后轮询结果、展示前 60 条并追加到别名清单", async () => {
    const lines = Array.from({ length: 62 }, (_, i) => `别名${i + 1} = 主名`);
    const pendingPost = deferred<Response>();
    let posted = false;
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/artist-aliases/suggest" && init?.method === "POST") {
        posted = true;
        return pendingPost.promise;
      }
      if (url === "/api/job?id=job-a") {
        return jsonResponse(200, {
          id: "job-a",
          status: "done",
          message: "已查询",
          summary: { note: "共查询 62 条", groups: [{ lines: lines.slice(0, 31) }, { lines: lines.slice(31) }] },
        });
      }
      return jsonResponse(404, { error: "not found" });
    });
    vi.stubGlobal("fetch", fetchMock);
    const onApply = vi.fn();
    render(<AliasSuggestPanel onApply={onApply} />);
    expect(screen.getByText("建议格式是「别名 = 主名」，只写进输入框，点保存才生效。")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /追加/ })).toBeNull();

    const btn = screen.getByRole("button", { name: "开始查询别名" }) as HTMLButtonElement;
    fireEvent.click(btn);
    expect(btn.disabled).toBe(true);
    expect(screen.getByRole("button", { name: "已提交…" })).toBeTruthy();
    expect(posted).toBe(true);

    pendingPost.resolve(jsonResponse(200, { id: "job-a" }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "已开始联网查询歌手别名，进度见任务条" }));
    expect(await screen.findByText("done · 已查询")).toBeTruthy();
    expect(screen.getByText("共查询 62 条")).toBeTruthy();
    const items = Array.from(document.querySelectorAll<HTMLElement>(".mini-list li"));
    expect(items).toHaveLength(61);
    expect(items[0].textContent).toBe("别名1 = 主名");
    expect(items[59].textContent).toBe("别名60 = 主名");
    expect(screen.queryByText("别名61 = 主名")).toBeNull();
    expect(screen.getByText("…还有 2 条")).toBeTruthy();

    const applyBtn = screen.getByRole("button", { name: "追加 62 条到别名清单" });
    fireEvent.click(applyBtn);
    expect(onApply).toHaveBeenCalledWith(lines);
    expect(lastToast()).toMatchObject({ kind: "ok", text: "已追加 62 条到别名清单，记得点「保存」" });
  });

  it("查询任务无结果时只展示状态徽标，提交失败提示错误，只读隐藏入口", async () => {
    let failPost = true;
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/artist-aliases/suggest" && init?.method === "POST") {
        if (failPost) return jsonResponse(500, { error: "查询接口失败" });
        return jsonResponse(200, { id: "job-b" });
      }
      if (url === "/api/job?id=job-b") {
        return jsonResponse(200, { id: "job-b", status: "done", summary: {} });
      }
      return jsonResponse(404, { error: "not found" });
    });
    vi.stubGlobal("fetch", fetchMock);
    const onApply = vi.fn();
    render(<AliasSuggestPanel onApply={onApply} />);
    fireEvent.click(screen.getByRole("button", { name: "开始查询别名" }));
    await waitFor(() => expect(lastToast()?.kind === "err" && lastToast()!.text.includes("查询接口失败")).toBe(true));
    await waitFor(() => expect((screen.getByRole("button", { name: "开始查询别名" }) as HTMLButtonElement).disabled).toBe(false));

    failPost = false;
    fireEvent.click(screen.getByRole("button", { name: "开始查询别名" }));
    expect(await screen.findByText("done")).toBeTruthy();
    expect(screen.getByText("建议格式是「别名 = 主名」，只写进输入框，点保存才生效。")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /追加/ })).toBeNull();
    cleanup();

    useAuth.setState({ role: "viewer", viewer: true, loaded: true });
    act(() => {
      render(<AliasSuggestPanel onApply={onApply} />);
    });
    expect(screen.queryByRole("button", { name: "开始查询别名" })).toBeNull();
  });
});