// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }));
vi.mock("../api/client", () => ({ get: api.get, post: api.post }));

import type { Album } from "../api/types";
import { buildDirTree, useLibrary } from "./library";

type Resolver = (value: unknown) => void;

function deferred() {
  let resolve: Resolver = () => undefined;
  let reject: (err: Error) => void = () => undefined;
  const promise = new Promise((res, rej) => {
    resolve = res as Resolver;
    reject = rej;
  });
  return { promise, resolve, reject };
}

beforeEach(() => {
  vi.clearAllMocks();
  useLibrary.setState({
    albums: [],
    artists: [],
    stats: {},
    config: null,
    configLoading: false,
    configError: null,
    loaded: false,
    loading: false,
    error: null,
    revision: 0,
  });
});

describe("useLibrary 曲库与配置加载", () => {
  it("loadLibrary 拉取骨架并写入专辑、艺人，缺省字段回落为空数组", async () => {
    api.get.mockResolvedValueOnce({ albums: [{ id: "a1" }], artists: [{ name: "歌手" }] });
    await useLibrary.getState().loadLibrary();
    expect(api.get).toHaveBeenCalledWith("/api/library?skeleton=1&compact=1");
    expect(useLibrary.getState().albums).toHaveLength(1);
    expect(useLibrary.getState().artists).toHaveLength(1);
    expect(useLibrary.getState().loaded).toBe(true);
    expect(useLibrary.getState().loading).toBe(false);

    api.get.mockResolvedValueOnce({});
    await useLibrary.getState().loadLibrary();
    expect(useLibrary.getState().albums).toEqual([]);
    expect(useLibrary.getState().artists).toEqual([]);
  });

  it("loadLibrary 失败记录错误并结束 loading，旧请求不覆盖新响应", async () => {
    api.get.mockRejectedValueOnce(new Error("曲库接口失败"));
    await useLibrary.getState().loadLibrary();
    expect(useLibrary.getState().error).toBe("曲库接口失败");
    expect(useLibrary.getState().loading).toBe(false);
    expect(useLibrary.getState().loaded).toBe(false);

    const first = deferred();
    const second = deferred();
    api.get.mockImplementationOnce(() => first.promise).mockImplementationOnce(() => second.promise);
    const p1 = useLibrary.getState().loadLibrary();
    const p2 = useLibrary.getState().loadLibrary();
    second.resolve({ albums: [{ id: "new" }], artists: [] });
    await p2;
    first.resolve({ albums: [{ id: "old" }], artists: [] });
    await p1;
    expect(useLibrary.getState().albums[0]).toEqual({ id: "new" });
    expect(useLibrary.getState().loading).toBe(false);

    const staleErr = deferred();
    const latest = deferred();
    api.get.mockImplementationOnce(() => staleErr.promise).mockImplementationOnce(() => latest.promise);
    const q1 = useLibrary.getState().loadLibrary();
    const q2 = useLibrary.getState().loadLibrary();
    latest.resolve({ albums: [], artists: [] });
    await q2;
    staleErr.reject(new Error("旧请求错误"));
    await q1;
    expect(useLibrary.getState().error).toBeNull();
  });

  it("loadConfig 成功写入配置，失败保留原因并允许重试", async () => {
    const config = { rename_audio_with_lrc: true } as never;
    api.get.mockResolvedValueOnce(config);
    await useLibrary.getState().loadConfig();
    expect(api.get).toHaveBeenCalledWith("/api/config");
    expect(useLibrary.getState().config).toBe(config);
    expect(useLibrary.getState().configLoading).toBe(false);
    expect(useLibrary.getState().configError).toBeNull();

    api.get.mockRejectedValueOnce(new Error("配置读取失败"));
    await useLibrary.getState().loadConfig();
    expect(useLibrary.getState().configError).toBe("配置读取失败");
    expect(useLibrary.getState().configLoading).toBe(false);
  });

  it("refresh 拉曲库与统计并递增 revision，状态接口失败时保留曲库错误", async () => {
    api.get.mockImplementation(async (url: string) => {
      if (url === "/api/library?skeleton=1&compact=1") return { albums: [{ id: "a1" }], artists: [] };
      if (url === "/api/status") return { stats: { tracks: 5 } };
      return {};
    });
    await useLibrary.getState().refresh();
    expect(useLibrary.getState().stats).toEqual({ tracks: 5 });
    expect(useLibrary.getState().revision).toBe(1);
    expect(useLibrary.getState().error).toBeNull();

    api.get.mockImplementation(async (url: string) => {
      if (url === "/api/library?skeleton=1&compact=1") return { albums: [], artists: [] };
      throw new Error("状态接口失败");
    });
    await useLibrary.getState().refresh();
    expect(useLibrary.getState().error).toBe("状态接口失败");
    expect(useLibrary.getState().revision).toBe(1);
  });

  it("并发 refresh 只采用最后一次的状态统计与 revision", async () => {
    const statusResolvers: Resolver[] = [];
    api.get.mockImplementation((url: string) => {
      if (url === "/api/library?skeleton=1&compact=1") return Promise.resolve({ albums: [], artists: [] });
      return new Promise((res) => statusResolvers.push(res as Resolver));
    });
    const p1 = useLibrary.getState().refresh();
    const p2 = useLibrary.getState().refresh();
    await vi.waitFor(() => expect(statusResolvers.length).toBe(2));
    statusResolvers[1]({ stats: { tracks: 2 } });
    await p2;
    expect(useLibrary.getState().stats).toEqual({ tracks: 2 });
    expect(useLibrary.getState().revision).toBe(1);

    statusResolvers[0]({ stats: { tracks: 1 } });
    await p1;
    expect(useLibrary.getState().stats).toEqual({ tracks: 2 });
    expect(useLibrary.getState().revision).toBe(1);
  });

  it("refresh 传入已有统计时复用该统计，不再重复请求 /api/status", async () => {
    api.get.mockResolvedValue({ albums: [{ id: "a1" }], artists: [] });
    await useLibrary.getState().refresh({ tracks: 8, missing: 2 });
    expect(api.get).toHaveBeenCalledTimes(1);
    expect(api.get).toHaveBeenCalledWith("/api/library?skeleton=1&compact=1");
    expect(useLibrary.getState().stats).toEqual({ tracks: 8, missing: 2 });
    expect(useLibrary.getState().revision).toBe(1);
    expect(useLibrary.getState().albums[0]).toEqual({ id: "a1" });

    // 曲库骨架读取失败时保留错误，但仍采用传入的统计并推进版本。
    api.get.mockRejectedValueOnce(new Error("骨架失败"));
    await useLibrary.getState().refresh({ tracks: 9 });
    expect(useLibrary.getState().error).toBe("骨架失败");
    expect(useLibrary.getState().stats).toEqual({ tracks: 9 });
    expect(useLibrary.getState().revision).toBe(2);
  });
});

describe("buildDirTree 乐库目录树", () => {
  const al = (id: string, dir: string, tracks: number) =>
    ({ id, dir, stats: { tracks } }) as unknown as Album;

  const albums = [
    al("1", "/vol2/music/pop/a", 3),
    al("2", "vol2/music/pop/b/", 2),
    al("3", "\\vol2\\music\\rock\\c", 4),
    al("4", "", 0),
    al("5", "/other/x", 7),
  ];

  it("按路径聚合父子节点并汇总专辑数与曲目数，忽略空目录", () => {
    const tree = buildDirTree([...albums, al("empty", "/", 0)]);
    expect(tree.map((n) => n.path)).toEqual(["vol2", "other"]);
    const vol2 = tree[0];
    expect(vol2.albumCount).toBe(3);
    expect(vol2.trackCount).toBe(9);
    expect(vol2.children.map((n) => n.name)).toEqual(["music"]);
    const music = vol2.children[0];
    expect(music.children.map((n) => n.name)).toEqual(["pop", "rock"]);
    const pop = music.children.find((n) => n.name === "pop")!;
    expect(pop.albumCount).toBe(2);
    expect(pop.trackCount).toBe(5);
    expect(pop.children.map((n) => n.albums[0].id)).toEqual(["1", "2"]);
  });

  it("配置音乐库根目录时从该层展示，相对路径按后缀匹配", () => {
    const absolute = buildDirTree(albums, ["/vol2/music/"]);
    expect(absolute[0].path).toBe("vol2/music");
    expect(absolute[0].albumCount).toBe(3);
    expect(absolute.some((n) => n.path === "other")).toBe(true);

    const relative = buildDirTree(albums, ["music"]);
    expect(relative[0].path).toBe("vol2/music");

    const single = buildDirTree(albums, ["\\vol2\\music\\pop\\"]);
    expect(single.map((n) => n.path)).toEqual(["vol2/music/pop", "other"]);
  });

  it("多个音乐库有包含关系时只保留最外层，未知根目录回落到全部顶层", () => {
    const nested = buildDirTree(albums, ["/vol2/music", "/vol2/music/pop"]);
    expect(nested.filter((n) => n.path !== "other").map((n) => n.path)).toEqual(["vol2/music"]);

    const fallback = buildDirTree(albums, ["/不存在"]);
    expect(fallback.map((n) => n.path)).toEqual(["vol2", "other"]);
    expect(buildDirTree(albums, ["", "/"])).toHaveLength(2);
    expect(buildDirTree([])).toEqual([]);
  });
});