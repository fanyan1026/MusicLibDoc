import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { intakeItemKey, pendingFolders, useTools } from "./tools";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function deferred<T>() {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

const initial = useTools.getState();

beforeEach(() => {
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
    loadPending: initial.loadPending,
    loadCue: initial.loadCue,
    loadIntake: initial.loadIntake,
    loadMoreIntake: initial.loadMoreIntake,
    setFolder: initial.setFolder,
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("tools 纯函数", () => {
  it("intakeItemKey 优先使用 id，无 id 时按字段拼接并兜底空串", () => {
    expect(intakeItemKey({ id: "i1", src: "/a", dst: "/b", at: "t" })).toBe("i1");
    expect(intakeItemKey({ id: 0, src: "/a", dst: null, at: 2 } as never)).toBe("/a||2");
    expect(intakeItemKey({ src: "/a" })).toBe("/a||");
    expect(intakeItemKey({})).toBe("");
    expect(intakeItemKey({ src: "", dst: undefined, at: null } as never)).toBe("");
  });

  it("pendingFolders 归一化路径、按目录计数并排序", () => {
    expect(pendingFolders(null)).toEqual([]);
    expect(pendingFolders({ items: [] } as never)).toEqual([]);
    const out = pendingFolders({
      items: [
        { src: "D:\\Music\\Inbox\\a.flac" },
        { src: "D:\\Music\\Inbox\\b.flac" },
        { src: "/music/b/c.flac" },
        { src: "/music/a/d.flac" },
        { src: "loose.flac" },
      ],
    } as never);
    expect(out.find((x) => x.dir === "D:/Music/Inbox")?.count).toBe(2);
    expect(out.find((x) => x.dir === "/music/b")?.count).toBe(1);
    expect(out.find((x) => x.dir === "loose.flac")?.count).toBe(1);
    expect(out.map((x) => x.dir)).toEqual([...out.map((x) => x.dir)].sort((a, b) => a.localeCompare(b)));
  });

  it("setFolder 更新当前待整理文件夹", () => {
    useTools.getState().setFolder("/music/inbox");
    expect(useTools.getState().folder).toBe("/music/inbox");
  });
});

describe("tools loadPending", () => {
  it("成功加载并清理 loading/error", async () => {
    const fetchMock = vi.fn(async () => jsonResponse(200, { items: [{ src: "/a/1.flac" }] }));
    vi.stubGlobal("fetch", fetchMock);
    useTools.setState({ pendingError: "旧错误" });
    const p = useTools.getState().loadPending();
    expect(useTools.getState().pendingLoading).toBe(true);
    expect(useTools.getState().pendingError).toBe("");
    await p;
    expect(useTools.getState().pending).toEqual({ items: [{ src: "/a/1.flac" }] });
    expect(useTools.getState().pendingLoading).toBe(false);
    expect(useTools.getState().pendingError).toBe("");
    expect(fetchMock).toHaveBeenCalledWith("/api/organize/preview", expect.any(Object));
  });

  it("失败时保留上一次成功结果并记录错误", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => jsonResponse(500, { error: "预览失败" })));
    useTools.setState({ pending: { items: [{ src: "/old.flac" }] } as never });
    await useTools.getState().loadPending();
    expect(useTools.getState().pending).toEqual({ items: [{ src: "/old.flac" }] });
    expect(useTools.getState().pendingError).toContain("预览失败");
    expect(useTools.getState().pendingLoading).toBe(false);
  });

  it("旧请求晚到不覆盖新结果，旧请求失败也不覆盖新错误态", async () => {
    const d1 = deferred<Response>();
    const d2 = deferred<Response>();
    const queue = [d1, d2];
    vi.stubGlobal("fetch", vi.fn(() => queue.shift()!.promise));
    const p1 = useTools.getState().loadPending();
    const p2 = useTools.getState().loadPending();
    d2.resolve(jsonResponse(200, { items: [{ src: "/new.flac" }] }));
    await p2;
    d1.reject(new Error("旧的失败"));
    await p1;
    expect(useTools.getState().pending).toEqual({ items: [{ src: "/new.flac" }] });
    expect(useTools.getState().pendingError).toBe("");
    expect(useTools.getState().pendingLoading).toBe(false);
  });
});

describe("tools loadCue", () => {
  it("成功加载列表与目录，缺省字段回退空值", async () => {
    const fetchMock = vi.fn(async () => jsonResponse(200, {}));
    vi.stubGlobal("fetch", fetchMock);
    const p = useTools.getState().loadCue();
    expect(useTools.getState().cueLoading).toBe(true);
    await p;
    expect(useTools.getState().cueItems).toEqual([]);
    expect(useTools.getState().cueDir).toBe("");
    expect(useTools.getState().cueLoading).toBe(false);

    vi.stubGlobal("fetch", vi.fn(async () => jsonResponse(200, { items: [{ cue: "/a.cue" }], dir: "/music" })));
    await useTools.getState().loadCue();
    expect(useTools.getState().cueItems).toEqual([{ cue: "/a.cue" }]);
    expect(useTools.getState().cueDir).toBe("/music");
  });

  it("失败时清空列表并记录错误，旧请求结果被忽略", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => jsonResponse(500, { error: "CUE 读取失败" })));
    useTools.setState({ cueItems: [{ cue: "/old.cue" }] as never });
    await useTools.getState().loadCue();
    expect(useTools.getState().cueItems).toEqual([]);
    expect(useTools.getState().cueError).toContain("CUE 读取失败");
    expect(useTools.getState().cueLoading).toBe(false);

    const d1 = deferred<Response>();
    const d2 = deferred<Response>();
    const queue = [d1, d2];
    vi.stubGlobal("fetch", vi.fn(() => queue.shift()!.promise));
    const p1 = useTools.getState().loadCue();
    const p2 = useTools.getState().loadCue();
    d2.resolve(jsonResponse(200, { items: [{ cue: "/new.cue" }], dir: "/new" }));
    await p2;
    d1.resolve(jsonResponse(200, { items: [{ cue: "/stale.cue" }], dir: "/stale" }));
    await p1;
    expect(useTools.getState().cueItems).toEqual([{ cue: "/new.cue" }]);
    expect(useTools.getState().cueDir).toBe("/new");

    const d3 = deferred<Response>();
    const d4 = deferred<Response>();
    const q2 = [d3, d4];
    vi.stubGlobal("fetch", vi.fn(() => q2.shift()!.promise));
    const p3 = useTools.getState().loadCue();
    const p4 = useTools.getState().loadCue();
    d4.resolve(jsonResponse(200, { items: [], dir: "" }));
    await p4;
    d3.reject(new Error("stale cue err"));
    await p3;
    expect(useTools.getState().cueError).toBe("");
  });
});

describe("tools loadIntake 与 loadMoreIntake", () => {
  it("默认按当前范围请求，显式范围会切换 state 并加载", async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) =>
      jsonResponse(200, { items: [], total: 0, queue: 2, confirmed: 3 }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const p = useTools.getState().loadIntake();
    expect(useTools.getState().intakeLoading).toBe(true);
    expect(useTools.getState().intakeScope).toBe("pending");
    await p;
    expect(String(fetchMock.mock.calls[0][0])).toBe("/api/intake/recent?scope=pending&limit=200");
    expect(useTools.getState().intake).toEqual({ items: [], total: 0, queue: 2, confirmed: 3 });
    expect(useTools.getState().intakeLoading).toBe(false);

    await useTools.getState().loadIntake("confirmed");
    expect(useTools.getState().intakeScope).toBe("confirmed");
    expect(String(fetchMock.mock.calls[1][0])).toBe("/api/intake/recent?scope=confirmed&limit=200");
  });

  it("失败清空 intake 并记录错误；范围已变化或请求过期时忽略", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => jsonResponse(500, { error: "入库读取失败" })));
    useTools.setState({ intake: { items: [], total: 1 } as never });
    await useTools.getState().loadIntake();
    expect(useTools.getState().intake).toBeNull();
    expect(useTools.getState().intakeError).toContain("入库读取失败");
    expect(useTools.getState().intakeLoading).toBe(false);

    const d = deferred<Response>();
    vi.stubGlobal("fetch", vi.fn(() => d.promise));
    const p = useTools.getState().loadIntake("pending");
    useTools.setState({ intakeScope: "confirmed" });
    d.resolve(jsonResponse(200, { items: [{ id: "x" }] }));
    await p;
    expect(useTools.getState().intake).toBeNull();

    const dErr = deferred<Response>();
    vi.stubGlobal("fetch", vi.fn(() => dErr.promise));
    const pErr = useTools.getState().loadIntake("pending");
    useTools.setState({ intakeScope: "confirmed" });
    dErr.reject(new Error("stale intake err"));
    await pErr;
    expect(useTools.getState().intakeError).toBe("");
    expect(useTools.getState().intake).toBeNull();
  });

  it("loadMoreIntake 在无数据/无更多/加载中时直接返回", async () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    await useTools.getState().loadMoreIntake();
    useTools.setState({ intake: { items: [], total: 0, has_more: false } as never });
    await useTools.getState().loadMoreIntake();
    useTools.setState({ intake: { items: [], total: 0, has_more: true } as never, intakeLoading: true });
    await useTools.getState().loadMoreIntake();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("loadMoreIntake 去重追加并按结果更新 has_more", async () => {
    useTools.setState({
      intakeScope: "pending",
      intake: { items: [{ id: "1" }, { id: "2" }], total: 5, has_more: true } as never,
    });
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) =>
      jsonResponse(200, {
        items: [
          { id: "2" },
          { id: "3" },
          { src: "/s.flac", dst: "", at: "" },
          { src: "", dst: "", at: "" },
        ],
        total: 5,
        has_more: true,
        queue: 1,
        confirmed: 2,
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    await useTools.getState().loadMoreIntake();
    expect(String(fetchMock.mock.calls[0][0])).toBe("/api/intake/recent?scope=pending&limit=200&offset=2");
    const cur = useTools.getState().intake!;
    expect(cur.items.map((it) => intakeItemKey(it))).toEqual(["1", "2", "3", "/s.flac||", ""]);
    expect(cur.has_more).toBe(true);
    expect(cur.queue).toBe(1);
    expect(cur.confirmed).toBe(2);
    expect(useTools.getState().intakeLoading).toBe(false);

    // 新页全是重复数据时 has_more 必须置 false，避免无限加载。
    const fetchDup = vi.fn(async () => jsonResponse(200, { items: [{ id: "3" }, { id: "2" }], has_more: true }));
    vi.stubGlobal("fetch", fetchDup);
    await useTools.getState().loadMoreIntake();
    expect(useTools.getState().intake?.has_more).toBe(false);
  });

  it("loadMoreIntake 失败时清除 loading 并抛出错误；过期/范围变化则静默忽略", async () => {
    useTools.setState({
      intakeScope: "pending",
      intake: { items: [{ id: "1" }], total: 3, has_more: true } as never,
    });
    vi.stubGlobal("fetch", vi.fn(async () => jsonResponse(500, { error: "更多失败" })));
    await expect(useTools.getState().loadMoreIntake()).rejects.toThrow(/更多失败/);
    expect(useTools.getState().intakeLoading).toBe(false);

    useTools.setState({
      intakeScope: "pending",
      intake: { items: [{ id: "1" }], total: 3, has_more: true } as never,
    });
    const d = deferred<Response>();
    vi.stubGlobal("fetch", vi.fn(() => d.promise));
    const p = useTools.getState().loadMoreIntake();
    useTools.setState({ intakeScope: "confirmed" });
    d.reject(new Error("stale more err"));
    await expect(p).resolves.toBeUndefined();

    useTools.setState({
      intakeScope: "pending",
      intake: { items: [{ id: "1" }], total: 3, has_more: true } as never,
    });
    const d2 = deferred<Response>();
    vi.stubGlobal("fetch", vi.fn(() => d2.promise));
    const p2 = useTools.getState().loadMoreIntake();
    d2.resolve(jsonResponse(200, { items: [{ id: "9" }], has_more: true }));
    useTools.setState({ intakeScope: "confirmed" });
    await p2;
    expect(useTools.getState().intake?.items.map((it) => intakeItemKey(it))).toEqual(["1"]);
  });
});