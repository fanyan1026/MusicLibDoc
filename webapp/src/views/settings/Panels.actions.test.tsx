// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useAuth } from "../../stores/auth";
import { useUi } from "../../stores/ui";
import {
  CachePanel,
  CoverDiagPanel,
  DirProbePanel,
  LogsPanel,
  RestorePanel,
  ScanSkippedPanel,
  TopDirsPanel,
  UpdatePanel,
} from "./Panels";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function textResponse(status: number, body: string): Response {
  return new Response(body, {
    status,
    headers: { "Content-Type": "text/plain" },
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

type FetchCall = { url: string; method: string; body?: string };

function mockFetch(handler: (url: string, init?: RequestInit) => Response | Promise<Response>) {
  const calls: FetchCall[] = [];
  const fn = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    calls.push({
      url,
      method: init?.method || "GET",
      body: init?.body ? String(init.body) : undefined,
    });
    return handler(url, init);
  });
  vi.stubGlobal("fetch", fn);
  return { fn, calls };
}

beforeEach(() => {
  localStorage.clear();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "admin", viewer: false, loaded: true });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
});

describe("DirProbePanel 目录权限自检", () => {
  it("只读访客只显示说明，不请求目录体检接口", async () => {
    useAuth.setState({ viewer: true, loaded: true });
    const { fn } = mockFetch(() => jsonResponse(404, {}));
    render(<DirProbePanel />);
    expect(screen.getByText("只读访客不能使用目录权限体检")).toBeTruthy();
    await act(async () => {
      await Promise.resolve();
    });
    expect(fn).not.toHaveBeenCalled();
  });

  it("未体检展示占位文案，开始体检、取消体检、已有任务与结果汇总", async () => {
    let state: Record<string, unknown> = { running: false, probed: false };
    let refreshResp: Record<string, unknown> = { already_running: true };
    const { calls } = mockFetch((url, init) => {
      const method = init?.method || "GET";
      if (url === "/api/dirprobe?consume_warnings=1" && method === "GET") return jsonResponse(200, state);
      if (url === "/api/dirprobe/refresh" && method === "POST") return jsonResponse(200, refreshResp);
      if (url === "/api/dirprobe/cancel" && method === "POST") return jsonResponse(200, { ok: true });
      return jsonResponse(404, { error: "not found" });
    });

    render(<DirProbePanel />);
    expect(await screen.findByText("未体检")).toBeTruthy();
    expect(screen.getByText("点「重新探测」才会全库遍历，平时不自动扫盘。")).toBeTruthy();
    expect(screen.getByRole("button", { name: "取消体检" }).hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("link", { name: "下载失败目录清单" }).getAttribute("href")).toBe("/api/dirprobe/failed");

    // 已有一轮在跑：toast 提示，不再切换状态。
    fireEvent.click(screen.getByRole("button", { name: "重新探测目录权限" }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "已有一轮体检在跑，等它结束" }));

    // 正常开始体检后，读取到 running=true 的进度与 7 条结果（只展示前 6 条）。
    refreshResp = {};
    state = {
      running: true,
      probed: true,
      at: "10:00",
      warnings: ["w1", "w2"],
      results: [
        { dir: "/music", failed: [] },
        { dir: "/bad", failed: ["a", "b"] },
        { dir: "/r3", failed: [] },
        { dir: "/r4", failed: [] },
        { dir: "/r5", failed: [] },
        { dir: "/r6", failed: [] },
        { dir: "/r7", failed: [] },
      ],
    };
    fireEvent.click(screen.getByRole("button", { name: "重新探测目录权限" }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "已开始全库目录体检" }));
    expect(await screen.findByText("体检进行中…")).toBeTruthy();
    expect(screen.getByText("w1；w2")).toBeTruthy();
    expect(screen.getByText("/music")).toBeTruthy();
    expect(screen.getAllByText("可读").length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText("2 个不可读")).toBeTruthy();
    expect(screen.queryByText("/r7")).toBeNull();
    expect(screen.getByRole("button", { name: "重新探测目录权限" }).hasAttribute("disabled")).toBe(true);
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "取消体检" }).hasAttribute("disabled")).toBe(false),
    );
    expect(calls.filter((c) => c.url === "/api/dirprobe/refresh" && c.method === "POST")).toHaveLength(2);

    // 取消体检完成并刷新为「上次体检」；结果为空且 probed=true 时显示全库可读。
    state = { running: false, probed: true, at: "10:05", warnings: [], results: [] };
    fireEvent.click(screen.getByRole("button", { name: "取消体检" }));
    await waitFor(() =>
      expect(lastToast()).toMatchObject({ kind: "ok", text: "已取消体检，保留上一次的完整结果" }),
    );
    expect(await screen.findByText("上次体检 10:05")).toBeTruthy();
    expect(screen.getByText("所有音乐目录都可读。")).toBeTruthy();
    expect(screen.getByRole("button", { name: "取消体检" }).hasAttribute("disabled")).toBe(true);
  });

  it("轮询在 running 时每 2 秒触发，结束后停止", async () => {
    vi.useFakeTimers();
    let calls = 0;
    mockFetch((url) => {
      if (url === "/api/dirprobe?consume_warnings=1") {
        calls += 1;
        if (calls < 3) return jsonResponse(200, { running: true, probed: true, at: String(calls) });
        return jsonResponse(200, { running: false, probed: true, at: "done" });
      }
      return jsonResponse(404, {});
    });
    render(<DirProbePanel />);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(calls).toBe(1);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(2000);
    });
    expect(calls).toBe(2);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2000);
    });
    expect(calls).toBe(3);
    expect(screen.getByText("上次体检 done")).toBeTruthy();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(6000);
    });
    expect(calls).toBe(3);
  });

  it("读取失败与开始/取消失败都会提示错误", async () => {
    let mode: "load-fail" | "running" = "load-fail";
    mockFetch((url) => {
      if (url === "/api/dirprobe?consume_warnings=1") {
        if (mode === "load-fail") return jsonResponse(500, { error: "体检读取失败" });
        return jsonResponse(200, { running: true, probed: true, at: "t" });
      }
      if (url === "/api/dirprobe/refresh") return jsonResponse(500, { error: "刷新接口失败" });
      if (url === "/api/dirprobe/cancel") return jsonResponse(500, { error: "取消接口失败" });
      return jsonResponse(404, {});
    });
    render(<DirProbePanel />);
    await waitFor(() => expect(lastToast()?.text).toContain("目录自检读取失败：体检读取失败"));
    fireEvent.click(screen.getByRole("button", { name: "重新探测目录权限" }));
    await waitFor(() => expect(lastToast()?.text).toContain("刷新接口失败"));

    mode = "running";
    fireEvent.click(screen.getByRole("button", { name: "重新探测目录权限" }));
    await waitFor(() => expect(lastToast()?.text).toContain("刷新接口失败"));
    // 重新挂载以读取 running=true 的数据，再测取消失败。
    cleanup();
    render(<DirProbePanel />);
    expect(await screen.findByText("体检进行中…")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "取消体检" }));
    await waitFor(() => expect(lastToast()?.text).toContain("取消接口失败"));
  });
});

describe("CachePanel 缓存占用与清理", () => {
  it("展示占用换算、统计错误、任务中禁用封面清理，并处理清理成功与刷新", async () => {
    let cache = {
      files: 3,
      bytes: 2048,
      cover_files: 2,
      cover_bytes: 5 * 1024 * 1024,
      cover_limit_bytes: 2 * 1024 * 1024 * 1024,
      job_busy: true,
      cover_stats_error: "封面统计超时",
    };
    mockFetch((url, init) => {
      const method = init?.method || "GET";
      if (url === "/api/cache" && method === "GET") return jsonResponse(200, cache);
      if (url === "/api/cache/clear" && method === "POST") return jsonResponse(200, { message: "试听缓存清完了" });
      if (url === "/api/cover/gc" && method === "POST") return jsonResponse(200, {});
      return jsonResponse(404, {});
    });
    render(<CachePanel />);
    expect(
      await screen.findByText(
        "试听缓存 3 个 / 2.0 KB；封面缓存 2 个 / 5.0 MB（上限软限制 2.00 GB）",
      ),
    ).toBeTruthy();
    expect(screen.getByText("封面统计超时")).toBeTruthy();
    expect(screen.getByRole("button", { name: "清理封面缓存" }).hasAttribute("disabled")).toBe(true);

    cache = { ...cache, job_busy: false, cover_stats_error: "", files: 1, bytes: 500 };
    fireEvent.click(screen.getByRole("button", { name: "刷新占用" }));
    expect(
      await screen.findByText(
        "试听缓存 1 个 / 500 B；封面缓存 2 个 / 5.0 MB（上限软限制 2.00 GB）",
      ),
    ).toBeTruthy();
    expect(screen.queryByText("封面统计超时")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "清理试听缓存" }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "试听缓存清完了" }));
    fireEvent.click(screen.getByRole("button", { name: "清理封面缓存" }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "封面缓存已清理" }));
  });

  it("缓存读取、清理试听与清理封面失败时提示接口错误", async () => {
    let first = true;
    mockFetch((url, init) => {
      const method = init?.method || "GET";
      if (url === "/api/cache" && method === "GET") {
        if (first) {
          first = false;
          return jsonResponse(500, { error: "缓存读取失败" });
        }
        return jsonResponse(200, { job_busy: false });
      }
      if (url === "/api/cache/clear") return jsonResponse(500, { error: "试听清理失败" });
      if (url === "/api/cover/gc") return jsonResponse(500, { error: "封面清理失败" });
      return jsonResponse(404, {});
    });
    render(<CachePanel />);
    await waitFor(() => expect(lastToast()?.text).toContain("缓存状态读取失败：缓存读取失败"));
    fireEvent.click(screen.getByRole("button", { name: "刷新占用" }));
    await waitFor(() => expect(screen.queryByText("缓存读取失败", { exact: false })).toBeNull());
    fireEvent.click(screen.getByRole("button", { name: "清理试听缓存" }));
    await waitFor(() => expect(lastToast()?.text).toContain("试听清理失败"));
    fireEvent.click(screen.getByRole("button", { name: "清理封面缓存" }));
    await waitFor(() => expect(lastToast()?.text).toContain("封面清理失败"));
  });
});

describe("LogsPanel 运行日志", () => {
  it("只读访客不显示日志按钮与 CSV 导出，只提示不可查看", async () => {
    useAuth.setState({ viewer: true, loaded: true });
    const { fn } = mockFetch(() => jsonResponse(200, {}));
    render(<LogsPanel />);
    expect(screen.getByText("只读访客不能查看运行日志")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "查看运行日志" })).toBeNull();
    expect(screen.queryByRole("link", { name: "导出问题清单 CSV" })).toBeNull();
    expect(fn).not.toHaveBeenCalled();
  });

  it("加载未完成时不发请求，加载后查看、刷新为空、收起与失败提示", async () => {
    useAuth.setState({ viewer: false, loaded: false });
    let text = "line-1\nline-2";
    let fail = false;
    const { fn } = mockFetch((url) => {
      if (url === "/api/logs") {
        if (fail) return jsonResponse(500, { error: "日志读取失败" });
        return jsonResponse(200, { text });
      }
      return jsonResponse(404, {});
    });
    render(<LogsPanel />);
    expect(screen.queryByRole("button", { name: "查看运行日志" })).toBeNull();
    expect(screen.queryByRole("link", { name: "导出问题清单 CSV" })).toBeNull();
    expect(fn).not.toHaveBeenCalled();

    useAuth.setState({ loaded: true });
    const show = await screen.findByRole("button", { name: "查看运行日志" });
    expect(screen.getByRole("link", { name: "导出问题清单 CSV" }).getAttribute("href")).toBe("/api/report?format=csv");
    fireEvent.click(show);
    const area = (await screen.findByRole("textbox")) as HTMLTextAreaElement;
    expect(area.readOnly).toBe(true);
    expect(area.value).toBe("line-1\nline-2");
    expect(screen.getByText("日志尾巴（最多 400 行）")).toBeTruthy();

    text = "";
    fireEvent.click(screen.getByRole("button", { name: "刷新" }));
    await waitFor(() => expect(area.value).toBe("（日志为空）"));

    fireEvent.click(screen.getByRole("button", { name: "收起" }));
    expect(screen.queryByRole("textbox")).toBeNull();

    fail = true;
    fireEvent.click(screen.getByRole("button", { name: "查看运行日志" }));
    await waitFor(() => expect(lastToast()?.text).toContain("日志读取失败"));
  });
});

describe("ScanSkippedPanel 扫描诊断清单", () => {
  it("只读访客只显示说明，不请求清单", async () => {
    useAuth.setState({ viewer: true, loaded: true });
    const { fn } = mockFetch(() => jsonResponse(404, {}));
    render(<ScanSkippedPanel />);
    expect(screen.getByText("只读访客不能查看扫描诊断清单")).toBeTruthy();
    expect(fn).not.toHaveBeenCalled();
  });

  it("加载过滤空 job_id、展示任务时间/跳过统计、切换选择并刷新保持或回落", async () => {
    let lists: Array<Record<string, unknown>> = [
      { job_id: "", title: "无效" },
      { job_id: "job-a", title: "扫描任务", at: 0, skipped: 2, empty_roots: 1, bad_roots: 0 },
      { job_id: "job-b", title: "夜扫", at: 1700000000, skipped: 4, empty_roots: 0, bad_roots: 1 },
    ];
    let fail = false;
    const { calls } = mockFetch((url) => {
      if (url === "/api/scan/skipped/list") {
        if (fail) return jsonResponse(500, { error: "清单读取失败" });
        return jsonResponse(200, { items: lists });
      }
      return jsonResponse(404, {});
    });
    render(<ScanSkippedPanel />);
    expect(await screen.findByRole("option", { name: "时间未知 · 扫描任务（跳过 2 / 空根 1 / 坏根 0）" })).toBeTruthy();
    const select = screen.getByLabelText("选择扫描任务") as HTMLSelectElement;
    expect(select.value).toBe("job-a");
    expect(screen.getByText("清单是纯文本，含完整路径：跳过目录、可疑空根、不可访问的音乐根都在里面。")).toBeTruthy();
    const options = screen.getAllByRole("option");
    expect(options).toHaveLength(2);
    expect(options[1].textContent).toMatch(/\d{2}-\d{2} \d{2}:\d{2} · 夜扫（跳过 4 \/ 空根 0 \/ 坏根 1）/);
    expect(screen.getByRole("link", { name: "下载诊断清单" }).getAttribute("href")).toBe(
      "/api/scan/skipped?job_id=job-a",
    );
    expect(screen.getByRole("link", { name: "下载诊断清单" }).getAttribute("download")).toBe("scan-skipped.txt");

    fireEvent.change(select, { target: { value: "job-b" } });
    expect(select.value).toBe("job-b");
    expect(screen.getByRole("link", { name: "下载诊断清单" }).getAttribute("href")).toBe(
      "/api/scan/skipped?job_id=job-b",
    );

    // 刷新后仍包含 job-b：保持选择。
    lists = [{ job_id: "job-b", title: "夜扫", at: 1700000000, skipped: 4, empty_roots: 0, bad_roots: 1 }];
    fireEvent.click(screen.getByRole("button", { name: "刷新" }));
    await waitFor(() => expect(calls.filter((c) => c.url === "/api/scan/skipped/list")).toHaveLength(2));
    expect(select.value).toBe("job-b");

    // 刷新后 job-b 消失：回落到第一项。
    lists = [{ job_id: "job-c", title: "新扫", at: 1700000000, skipped: 0, empty_roots: 0, bad_roots: 0 }];
    fireEvent.click(screen.getByRole("button", { name: "刷新" }));
    await waitFor(() => expect(select.value).toBe("job-c"));

    // 空清单：下拉禁用、下载链接无 href 且带 disabled 样式。
    lists = [{ job_id: "", title: "无效" }];
    fireEvent.click(screen.getByRole("button", { name: "刷新" }));
    expect(await screen.findByRole("option", { name: "还没有可下载的诊断清单" })).toBeTruthy();
    expect(select.hasAttribute("disabled")).toBe(true);
    const dl = screen.getByText("下载诊断清单").closest("a") as HTMLAnchorElement;
    expect(dl.getAttribute("href")).toBeNull();
    expect(dl.getAttribute("aria-disabled")).toBe("true");
    expect(dl.className).toContain("disabled");
    expect(screen.getByText("先跑一次扫描；扫描结束后这里会列出最近 20 份可下载的诊断清单。")).toBeTruthy();

    fail = true;
    fireEvent.click(screen.getByRole("button", { name: "刷新" }));
    await waitFor(() => expect(lastToast()?.text).toContain("清单读取失败"));
  });
});

describe("TopDirsPanel 目录统计", () => {
  it("统计一级目录、展示前 30 个与省略提示、失败提示", async () => {
    let names: string[] = Array.from({ length: 31 }, (_, i) => `dir-${i + 1}`);
    const { calls } = mockFetch((url) => {
      if (url === "/api/library/top-dirs") {
        if (names.length === 0) return jsonResponse(500, { error: "统计失败" });
        return jsonResponse(200, { names });
      }
      return jsonResponse(404, {});
    });
    render(<TopDirsPanel />);
    expect(screen.queryByText("30 个一级目录")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "统计库根目录" }));
    expect(await screen.findByText("31 个一级目录")).toBeTruthy();
    expect(screen.getByText("dir-1")).toBeTruthy();
    expect(screen.getByText("dir-30")).toBeTruthy();
    expect(screen.queryByText("dir-31")).toBeNull();
    expect(screen.getByText("…只显示前 30 个")).toBeTruthy();

    names = ["only-one"];
    fireEvent.click(screen.getByRole("button", { name: "统计库根目录" }));
    expect(await screen.findByText("1 个一级目录")).toBeTruthy();
    expect(screen.getByText("only-one")).toBeTruthy();
    expect(screen.queryByText("…只显示前 30 个")).toBeNull();

    names = [];
    fireEvent.click(screen.getByRole("button", { name: "统计库根目录" }));
    await waitFor(() => expect(lastToast()?.text).toContain("统计失败"));
    expect(calls.filter((c) => c.url === "/api/library/top-dirs")).toHaveLength(3);
  });
});

describe("UpdatePanel 更新信息", () => {
  it("只读访客不请求更新接口，版本为空显示未知，默认提示应用中心", async () => {
    useAuth.setState({ viewer: true, loaded: true });
    const { fn } = mockFetch(() => jsonResponse(404, {}));
    render(<UpdatePanel version="" />);
    expect(screen.getByText("当前版本 未知")).toBeTruthy();
    expect(screen.getByText("已上架飞牛应用中心，请前往应用中心检查更新；源码与问题反馈见项目地址。")).toBeTruthy();
    expect(screen.queryByRole("link", { name: "项目地址" })).toBeNull();
    await act(async () => {
      await Promise.resolve();
    });
    expect(fn).not.toHaveBeenCalled();
  });

  it("加载后展示项目地址与自定义提示，非法协议地址被过滤", async () => {
    let resp: Record<string, unknown> = { project_url: "https://github.com/fanyan1026/MusicLibDoc", message: "发现新版本 2.4.0" };
    mockFetch((url, init) => {
      if (url === "/api/update" && init?.method === "POST") return jsonResponse(200, resp);
      return jsonResponse(404, {});
    });
    render(<UpdatePanel version="2.3.21" />);
    expect(await screen.findByRole("link", { name: "项目地址" })).toBeTruthy();
    expect(screen.getByText(/发现新版本 2\.4\.0/)).toBeTruthy();
    expect(screen.getByText("https://github.com/fanyan1026/MusicLibDoc")).toBeTruthy();
    expect(screen.getByRole("link", { name: "项目地址" }).getAttribute("href")).toBe(
      "https://github.com/fanyan1026/MusicLibDoc",
    );

    cleanup();
    resp = { url: "javascript:alert(1)", message: "不安全的地址" };
    render(<UpdatePanel version="2.3.21" />);
    expect(await screen.findByText("不安全的地址")).toBeTruthy();
    expect(screen.queryByRole("link", { name: "项目地址" })).toBeNull();

    cleanup();
    resp = { url: "http://nas.local:8899/", message: "内网地址" };
    render(<UpdatePanel version="2.3.21" />);
    expect(await screen.findByRole("link", { name: "项目地址" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "项目地址" }).getAttribute("href")).toBe("http://nas.local:8899/");
  });

  it("更新接口失败保持默认提示且不抛错", async () => {
    mockFetch((url) => {
      if (url === "/api/update") return jsonResponse(500, { error: "更新接口失败" });
      return jsonResponse(404, {});
    });
    render(<UpdatePanel version="2.3.21" />);
    expect(await screen.findByText("当前版本 2.3.21")).toBeTruthy();
    await act(async () => {
      await Promise.resolve();
    });
    expect(screen.getByText("已上架飞牛应用中心，请前往应用中心检查更新；源码与问题反馈见项目地址。")).toBeTruthy();
    expect(lastToast()).toBeUndefined();
  });
});

describe("RestorePanel 配置恢复", () => {
  it("配置正常时不显示恢复按钮；访客在损坏状态也隐藏恢复按钮", async () => {
    let health: Record<string, unknown> = { config_corrupt: false };
    mockFetch((url) => {
      if (url === "/api/health") return jsonResponse(200, health);
      return jsonResponse(404, {});
    });
    render(<RestorePanel />);
    expect(await screen.findByText("当前配置正常，无需恢复。")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "从备份恢复配置" })).toBeNull();

    cleanup();
    useAuth.setState({ viewer: true, loaded: true });
    health = { config_corrupt: true, config_restore_allowed: true, config_backup: "bak.json" };
    render(<RestorePanel />);
    expect(await screen.findByText("当前配置处于损坏状态，可用备份恢复（备份：bak.json）。")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "从备份恢复配置" })).toBeNull();
    expect(screen.getByRole("button", { name: "重新检测" })).toBeTruthy();
  });

  it("展示备份与禁用原因、重新检测解除限制、恢复成功后重新检测", async () => {
    let health: Record<string, unknown> = {
      config_corrupt: true,
      config_restore_allowed: false,
      config_backup: "bak.json",
    };
    const { calls } = mockFetch((url, init) => {
      const method = init?.method || "GET";
      if (url === "/api/health" && method === "GET") return jsonResponse(200, health);
      if (url === "/api/config/restore-corrupt" && method === "POST") return jsonResponse(200, { restored_from: "bak.json" });
      return jsonResponse(404, {});
    });
    render(<RestorePanel />);
    const restore = (await screen.findByRole("button", { name: "从备份恢复配置" })) as HTMLButtonElement;
    expect(screen.getByText("当前配置处于损坏状态，可用备份恢复（备份：bak.json）。")).toBeTruthy();
    expect(restore.disabled).toBe(true);
    expect(restore.title).toBe("只允许网关管理员或 NAS 本机恢复");

    health = { config_corrupt: true, config_restore_allowed: true };
    fireEvent.click(screen.getByRole("button", { name: "重新检测" }));
    await waitFor(() => expect(restore.disabled).toBe(false));
    expect(screen.getByText("当前配置处于损坏状态，可用备份恢复。")).toBeTruthy();
    expect(restore.title).toBe("用最近一次可用备份覆盖当前配置");

    health = { config_corrupt: false };
    fireEvent.click(restore);
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "已从备份恢复：bak.json" }));
    expect(await screen.findByText("当前配置正常，无需恢复。")).toBeTruthy();
    const restoreCall = calls.find((c) => c.url === "/api/config/restore-corrupt" && c.method === "POST");
    expect(restoreCall?.body).toBe("{}");
  });

  it("重新检测失败与恢复失败时提示错误并恢复按钮可用", async () => {
    let failHealth = false;
    mockFetch((url, init) => {
      const method = init?.method || "GET";
      if (url === "/api/health" && method === "GET") {
        if (failHealth) return jsonResponse(500, { error: "健康检查失败" });
        return jsonResponse(200, { config_corrupt: true, config_restore_allowed: true });
      }
      if (url === "/api/config/restore-corrupt" && method === "POST") return jsonResponse(500, { error: "恢复失败" });
      return jsonResponse(404, {});
    });
    render(<RestorePanel />);
    const restore = (await screen.findByRole("button", { name: "从备份恢复配置" })) as HTMLButtonElement;
    failHealth = true;
    fireEvent.click(screen.getByRole("button", { name: "重新检测" }));
    await waitFor(() => expect(lastToast()?.text).toContain("健康检查失败"));
    expect(screen.getByText("当前配置处于损坏状态，可用备份恢复。")).toBeTruthy();

    fireEvent.click(restore);
    await waitFor(() => expect(lastToast()?.text).toContain("恢复失败"));
    await waitFor(() => expect(restore.disabled).toBe(false));
  });
});

describe("CoverDiagPanel 封面字段诊断", () => {
  it("只读访客只显示说明，不请求诊断接口", async () => {
    useAuth.setState({ viewer: true, loaded: true });
    const { fn } = mockFetch(() => textResponse(200, "x"));
    render(<CoverDiagPanel />);
    expect(screen.getByText("只读访客不能使用诊断接口")).toBeTruthy();
    expect(fn).not.toHaveBeenCalled();
  });

  it("统计中展示禁用按钮，成功后弹窗展示纯文本并可关闭，失败提示错误", async () => {
    const pending = deferred<Response>();
    let fail = false;
    mockFetch((url) => {
      if (url === "/api/diag/cover") {
        if (fail) return jsonResponse(500, { error: "诊断失败" });
        return pending.promise;
      }
      return jsonResponse(404, {});
    });
    render(<CoverDiagPanel />);
    const btn = () => screen.getByRole("button", { name: /正在统计…|封面字段诊断/ }) as HTMLButtonElement;
    fireEvent.click(btn());
    expect(btn().textContent).toBe("正在统计…");
    expect(btn().disabled).toBe(true);
    await act(async () => {
      pending.resolve(textResponse(200, "tracks=10\nunique albums=2"));
    });
    expect(await screen.findByRole("dialog")).toBeTruthy();
    expect(screen.getByText("tracks / unique albums 与字段覆盖率")).toBeTruthy();
    expect(screen.getByText(/tracks=10\s+unique albums=2/)).toBeTruthy();
    expect(btn().disabled).toBe(false);

    // 弹窗头部与底部各有一个「关闭」按钮，点击底部 footer 关闭。
    const closeButtons = screen.getAllByRole("button", { name: "关闭" });
    expect(closeButtons.length).toBe(2);
    fireEvent.click(closeButtons[closeButtons.length - 1]);
    expect(screen.queryByRole("dialog")).toBeNull();

    fail = true;
    fireEvent.click(btn());
    await waitFor(() => expect(lastToast()?.text).toContain("服务端出错（HTTP 500）：/api/diag/cover"));
    expect(btn().disabled).toBe(false);
  });
});