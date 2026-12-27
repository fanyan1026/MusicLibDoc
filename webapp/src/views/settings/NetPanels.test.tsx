// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }));
vi.mock("../../api/client", () => ({ get: api.get, post: api.post }));

import { useAuth } from "../../stores/auth";
import { useUi } from "../../stores/ui";
import { CookiePanel, NetProbePanel, SourcesProbePanel } from "./NetPanels";

function deferred<T>() {
  let resolve: (v: T) => void = () => undefined;
  let reject: (e: Error) => void = () => undefined;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function lastToast() {
  const list = useUi.getState().toasts;
  return list[list.length - 1];
}

beforeEach(() => {
  vi.clearAllMocks();
  localStorage.clear();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "admin", viewer: false, loaded: true });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
});

describe("SourcesProbePanel 接口体检", () => {
  it("并发体检后按来源展示命中、无结果与超时徽标", async () => {
    const pending = deferred<Record<string, unknown>>();
    api.post.mockReturnValueOnce(pending.promise);
    render(<SourcesProbePanel />);
    const btn = screen.getByRole("button", { name: "接口体检（每个源搜一首歌）" }) as HTMLButtonElement;
    fireEvent.click(btn);
    expect(btn.disabled).toBe(true);
    expect(screen.getByRole("button", { name: "体检中…" })).toBeTruthy();
    expect(api.post).toHaveBeenCalledWith("/api/sources/probe", {});

    pending.resolve({
      probe_note: "共 5 个源",
      sources: {
        qq: { label: "QQ 音乐" },
        netease: {},
        kugou: { label: "酷狗" },
        lrclib: { label: "LRCLIB" },
      },
      sample: {
        qq: 2,
        qq_lyric: true,
        qq_state: "ok",
        netease: 0,
        netease_state: "ok",
        kugou: 0,
        kugou_state: "timeout",
        lrclib: 1,
        lrclib_lyric: false,
        lrclib_state: "ok",
        timeout: 5000,
      },
    });
    expect(await screen.findByText("共 5 个源")).toBeTruthy();
    expect(screen.getByText("QQ 音乐")).toBeTruthy();
    expect(screen.getAllByText("netease").length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText("搜到 2 条· 歌词可取")).toBeTruthy();
    expect(screen.getByText("搜不到")).toBeTruthy();
    expect(screen.getByText("超时，未取到")).toBeTruthy();
    expect(screen.getByText("搜到 1 条· 歌词取不到")).toBeTruthy();
    expect(screen.getByText("5 个歌词源都会真去检索一首样本歌；酷狗、酷我和 LRCLIB 不依赖 Cookie。")).toBeTruthy();
    expect(lastToast()).toMatchObject({ kind: "ok", text: "接口体检完成" });
    expect((screen.getByRole("button", { name: "接口体检（每个源搜一首歌）" }) as HTMLButtonElement).disabled).toBe(false);
  });

  it("体检失败提示错误、只读访客看不到入口", async () => {
    api.post.mockRejectedValueOnce(new Error("体检接口超时"));
    render(<SourcesProbePanel />);
    fireEvent.click(screen.getByRole("button", { name: "接口体检（每个源搜一首歌）" }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "接口体检失败：体检接口超时" }));
    cleanup();

    useAuth.setState({ role: "viewer", viewer: true, loaded: true });
    render(<SourcesProbePanel />);
    expect(screen.queryByRole("button", { name: "接口体检（每个源搜一首歌）" })).toBeNull();
  });
});

describe("NetProbePanel 网络诊断", () => {
  it("展示正常/不通/无耗时三行结果与诊断结论", async () => {
    const pending = deferred<Record<string, unknown>>();
    api.post.mockReturnValueOnce(pending.promise);
    render(<NetProbePanel />);
    fireEvent.click(screen.getByRole("button", { name: "开始网络诊断" }));
    expect(screen.getByRole("button", { name: "诊断中…" })).toBeTruthy();
    pending.resolve({
      verdict: "整体正常",
      rows: [
        { host: "a.example.com", tcp4: { ok: true, ms: 12 } },
        { host: "b.example.com", tcp4: { ok: false, err: "connect timeout" } },
        { host: "c.example.com", tcp4: { ok: false } },
      ],
    });
    expect(await screen.findByText("整体正常")).toBeTruthy();
    expect(screen.getByText("a.example.com")).toBeTruthy();
    expect(screen.getByText("通 12 ms")).toBeTruthy();
    expect(screen.getByText("connect timeout")).toBeTruthy();
    expect(screen.getAllByText("不通")).toHaveLength(2);
    expect(api.post).toHaveBeenCalledWith("/api/netprobe", {});
  });

  it("诊断失败提示错误；只读访客不显示按钮", async () => {
    api.post.mockRejectedValueOnce(new Error("网络诊断超时"));
    render(<NetProbePanel />);
    fireEvent.click(screen.getByRole("button", { name: "开始网络诊断" }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "网络诊断失败：网络诊断超时" }));
    cleanup();

    useAuth.setState({ role: "viewer", viewer: true, loaded: true });
    render(<NetProbePanel />);
    expect(screen.queryByRole("button", { name: "开始网络诊断" })).toBeNull();
  });
});

describe("CookiePanel 平台 Cookie", () => {
  function mockSources() {
    api.get.mockImplementation((url: string) => {
      if (url === "/api/sources") {
        return Promise.resolve({
          list: [
            { name: "qq", label: "QQ音乐", cookie_key: "qq", cookie_hint: "提示QQ" },
            { name: "netease", label: "网易云", cookie_key: "netease" },
            { name: "nokey", label: "无 Cookie 平台" },
          ],
        });
      }
      if (url === "/api/config") {
        return Promise.resolve({ cookies: { set: { qq: true }, len: { qq: 16 } } });
      }
      return Promise.resolve({});
    });
  }

  it("加载平台清单与保存状态，支持留空检测、带值检测和结果按平台名/键回显", async () => {
    mockSources();
    api.post.mockImplementation(async (url: string, body: unknown) => {
      if (url === "/api/cookie/check") {
        if (JSON.stringify(body) === "{}") return { qq: { state: "ok", message: "有效" } };
        return { netease: { state: "bad", message: "失效" } };
      }
      return {};
    });
    render(<CookiePanel />);
    expect(await screen.findByText("QQ音乐")).toBeTruthy();
    expect(screen.getByText("已保存 16 字符")).toBeTruthy();
    expect(screen.getByText("未保存")).toBeTruthy();
    expect(screen.queryByText("无 Cookie 平台")).toBeNull();
    expect(screen.getByText("检测只做一次轻量请求，不会写入；保存才写进 config.json，页面永远不回显明文。")).toBeTruthy();
    expect(api.get).toHaveBeenCalledWith("/api/sources");
    expect(api.get).toHaveBeenCalledWith("/api/config");

    const rows = document.querySelectorAll<HTMLElement>(".cookie-row");
    expect(rows).toHaveLength(2);
    expect(within(rows[0]).getByText("提示QQ")).toBeTruthy();
    expect(within(rows[0]).getByPlaceholderText("已保存（留空沿用）")).toBeTruthy();
    expect(within(rows[1]).getByPlaceholderText("粘贴 Cookie")).toBeTruthy();

    // 已保存平台留空检测：请求体为空对象。
    fireEvent.click(within(rows[0]).getByRole("button", { name: "检测" }));
    await waitFor(() => expect(api.post).toHaveBeenCalledWith("/api/cookie/check", {}));
    expect(await within(rows[0]).findByText("有效")).toBeTruthy();
    expect(lastToast()).toMatchObject({ kind: "ok", text: "Cookie 检测完成" });

    // 未保存平台粘贴新值检测：去掉首尾空白后只提交该平台。
    const input = within(rows[1]).getByPlaceholderText("粘贴 Cookie");
    fireEvent.change(input, { target: { value: "  cookie123  " } });
    fireEvent.click(within(rows[1]).getByRole("button", { name: "检测" }));
    await waitFor(() => expect(api.post).toHaveBeenCalledWith("/api/cookie/check", { netease: "cookie123" }));
    expect(await within(rows[1]).findByText("失效")).toBeTruthy();
    const warnBadge = within(rows[1]).getByText("失效");
    expect(warnBadge.className).toContain("badge-warn");
  });

  it("保存校验空输入、写入后清空并重载；清除需确认并处理成功/失败", async () => {
    mockSources();
    const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
    let failClear = false;
    api.post.mockImplementation(async (url: string, body: unknown) => {
      if (url === "/api/config") {
        if (failClear) throw new Error("清除接口失败");
        void body;
        return {};
      }
      return {};
    });
    render(<CookiePanel />);
    expect(await screen.findByText("QQ音乐")).toBeTruthy();
    const rows = () => document.querySelectorAll<HTMLElement>(".cookie-row");

    // 空值保存直接告警，不发请求。
    fireEvent.click(within(rows()[1]).getByRole("button", { name: "保存" }));
    expect(lastToast()).toMatchObject({ kind: "warn", text: "先粘贴新的 Cookie 再保存" });
    expect(api.post).not.toHaveBeenCalled();

    // 输入新值保存：清空输入框、提示成功并重新拉取清单与配置。
    const qqInput = within(rows()[0]).getByPlaceholderText("已保存（留空沿用）") as HTMLInputElement;
    fireEvent.change(qqInput, { target: { value: " new-cookie " } });
    const getCalls = api.get.mock.calls.length;
    fireEvent.click(within(rows()[0]).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(api.post).toHaveBeenCalledWith("/api/config", { cookies: { qq: "new-cookie" } }));
    await waitFor(() => expect(qqInput.value).toBe(""));
    await waitFor(() => expect(api.get.mock.calls.length).toBeGreaterThan(getCalls));
    expect(lastToast()).toMatchObject({ kind: "ok", text: "Cookie 已保存" });

    // 清除：取消确认不发请求；未保存平台的清除按钮禁用。
    api.post.mockClear();
    expect((within(rows()[1]).getByRole("button", { name: "清除" }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(within(rows()[0]).getByRole("button", { name: "清除" }));
    expect(confirm).toHaveBeenCalledTimes(1);
    expect(api.post).not.toHaveBeenCalled();

    confirm.mockReturnValue(true);
    fireEvent.click(within(rows()[0]).getByRole("button", { name: "清除" }));
    await waitFor(() => expect(api.post).toHaveBeenCalledWith("/api/config", { cookies: { clear: ["qq"] } }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "已清除" }));

    // 清除失败提示错误。
    api.post.mockClear();
    failClear = true;
    await waitFor(() => expect((within(rows()[0]).getByRole("button", { name: "清除" }) as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(within(rows()[0]).getByRole("button", { name: "清除" }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "清除接口失败" }));
  });

  it("加载失败、检测/保存失败都提示错误；只读访客输入禁用且动作隐藏", async () => {
    api.get.mockRejectedValueOnce(new Error("清单接口失败"));
    render(<CookiePanel />);
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "清单接口失败" }));
    expect(screen.getByText("正在读取平台清单…")).toBeTruthy();
    cleanup();

    mockSources();
    api.post.mockRejectedValueOnce(new Error("检测接口失败")).mockRejectedValueOnce(new Error("保存接口失败"));
    render(<CookiePanel />);
    expect(await screen.findByText("QQ音乐")).toBeTruthy();
    const rows = () => document.querySelectorAll<HTMLElement>(".cookie-row");
    fireEvent.click(within(rows()[0]).getByRole("button", { name: "检测" }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "检测接口失败" }));

    fireEvent.change(within(rows()[0]).getByPlaceholderText("已保存（留空沿用）"), { target: { value: " c " } });
    fireEvent.click(within(rows()[0]).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "保存接口失败" }));
    cleanup();

    useAuth.setState({ role: "viewer", viewer: true, loaded: true });
    mockSources();
    render(<CookiePanel />);
    expect(await screen.findByText("QQ音乐")).toBeTruthy();
    const input = screen.getByPlaceholderText("已保存（留空沿用）") as HTMLInputElement;
    expect(input.disabled).toBe(true);
    expect(screen.queryByRole("button", { name: "检测" })).toBeNull();
    expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  });
});