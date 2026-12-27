/**
 * 曲库共享数据层：专辑骨架、统计、配置从这里取。
 * 曲目列表由各页面按需请求服务端分页接口，刷新时不再下载全量曲目。
 * 刷新入口只有 `refresh()` 一个，避免各页面重复拉取 /api/library。
 */
import { create } from "zustand";
import { get } from "../api/client";
import type { Album, Config, Library, Stats } from "../api/types";

type LibraryState = {
  albums: Album[];
  artists: Library["artists"];
  stats: Stats;
  config: Config | null;
  configLoading: boolean;
  configError: string | null;
  loaded: boolean;
  loading: boolean;
  error: string | null;
  /** 每次曲库刷新递增，供详情页等组件在后台任务完成后重新取数。 */
  revision: number;
  loadLibrary: () => Promise<void>;
  loadConfig: () => Promise<void>;
  /** 扫描 / 整理 / 入库之后调用：重新拉曲库与统计。已有最新统计时可传入，避免重复请求 /api/status。 */
  refresh: (stats?: Stats) => Promise<void>;
};

// 模块级请求序号：并发刷新时只让最后一次请求写回 store，避免旧响应覆盖新数据。
let libReqSeq = 0;
let refreshReqSeq = 0;

export const useLibrary = create<LibraryState>((set, getState) => ({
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

  loadLibrary: async () => {
    const seq = ++libReqSeq;
    set({ loading: true, error: null });
    try {
      // skeleton=1：只拉专辑骨架，曲目列表由页面按需分页查询。
      const lib = await get<Library>("/api/library?skeleton=1&compact=1");
      if (seq !== libReqSeq) return;
      set({ albums: lib.albums || [], artists: lib.artists || [], loaded: true });
    } catch (e) {
      if (seq === libReqSeq) set({ error: (e as Error).message });
    } finally {
      if (seq === libReqSeq) set({ loading: false });
    }
  },

  loadConfig: async () => {
    // 失败不能只吞掉：设置页靠 config 初始化草稿，失败一次就会永远停在
    // 「正在读取配置…」。记录失败原因，由设置页展示并允许手动重试。
    set({ configLoading: true, configError: null });
    try {
      const cfg = await get<Config>("/api/config");
      set({ config: cfg });
    } catch (e) {
      set({ configError: (e as Error).message });
    } finally {
      set({ configLoading: false });
    }
  },

  refresh: async (stats?: Stats) => {
    const seq = ++refreshReqSeq;
    const s = getState();
    await s.loadLibrary();
    // 任务收尾由状态轮询触发时，手里已经有同一拍 /api/status 的统计，直接复用，
    // 不再额外请求一次接口。
    if (stats) {
      if (seq !== refreshReqSeq) return;
      set((cur) => ({ stats, revision: cur.revision + 1 }));
      return;
    }
    try {
      const st = await get<{ stats: Stats }>("/api/status");
      if (seq !== refreshReqSeq) return;
      // 用函数式 set 基于当前 revision 递增，避免并发刷新拿到旧快照把版本号写回去。
      set((cur) => ({ stats: st.stats || {}, revision: cur.revision + 1 }));
    } catch (e) {
      if (seq === refreshReqSeq) set({ error: (e as Error).message });
    }
  },
}));

/** 目录树：按专辑的 dir 逐层拆开，用于「乐库目录」页。 */
type DirNode = {
  path: string;
  name: string;
  albums: Album[];
  children: DirNode[];
  albumCount: number;
  trackCount: number;
};

export function buildDirTree(albums: Album[], rootDirs: string[] = []): DirNode[] {
  const roots = new Map<string, DirNode>();
  const nodes = new Map<string, DirNode>();

  const ensureNode = (path: string): DirNode => {
    const existing = nodes.get(path);
    if (existing) return existing;
    const name = path.split("/").pop() || path;
    const node: DirNode = { path, name, albums: [], children: [], albumCount: 0, trackCount: 0 };
    nodes.set(path, node);
    const parentPath = path.includes("/") ? path.slice(0, path.lastIndexOf("/")) : "";
    if (parentPath) ensureNode(parentPath).children.push(node);
    else roots.set(path, node);
    return node;
  };

  albums.forEach((al) => {
    const dir = (al.dir || "").replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
    if (!dir) return;
    ensureNode(dir).albums.push(al);
  });

  const aggregate = (n: DirNode): { albums: number; tracks: number } => {
    let a = n.albums.length;
    let t = n.albums.reduce((sum, al) => sum + (al.stats?.tracks || 0), 0);
    n.children.forEach((c) => {
      const sub = aggregate(c);
      a += sub.albums;
      t += sub.tracks;
    });
    n.albumCount = a;
    n.trackCount = t;
    return { albums: a, tracks: t };
  };
  roots.forEach((r) => aggregate(r));

  // 音乐库根目录通常是 /vol2/1000/影视库2 这类深层路径；目录树直接从配置的音乐库
  // 文件夹开始，不把 vol2、用户 id 这些盘符/账号前缀当成一层目录。根节点保留
  // 真实 path，点进去过滤曲目时仍然按完整路径匹配。
  if (!rootDirs.length) return Array.from(roots.values());

  const picked: DirNode[] = [];
  for (const raw of rootDirs) {
    const norm = (raw || "").replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
    if (!norm) continue;
    let node = nodes.get(norm);
    if (!node) {
      // 配置里写的是相对路径时，按后缀匹配实际入库的绝对路径。
      for (const [path, n] of nodes) {
        if (path.endsWith(`/${norm}`) && (!node || path.length < node.path.length)) node = n;
      }
    }
    if (node && !picked.includes(node)) picked.push(node);
  }

  if (!picked.length) return Array.from(roots.values());

  // 多个音乐库有包含关系时只留最外层；音乐库之外的历史目录仍然保留，避免突然消失。
  const top = picked.filter((n) => !picked.some((m) => m !== n && n.path.startsWith(`${m.path}/`)));
  const covered = (path: string) =>
    top.some((n) => path === n.path || path.startsWith(`${n.path}/`) || n.path.startsWith(`${path}/`));
  const extra = Array.from(roots.values()).filter((r) => !covered(r.path));
  return [...top, ...extra];
}
