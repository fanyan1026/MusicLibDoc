/**
 * 三个工作台页面共用的数据层：待整理、音轨分割、最近入库。
 *
 * 左侧列表面板和右侧内容区读的是同一份数据，所以拉取放在 store 里，
 * 页面之间切换不会重复请求，也不会出现两边状态不一致。
 */
import { create } from "zustand";
import { get } from "../api/client";
import type { CueItem, IntakeItem, IntakePayload, OrganizePreview } from "../api/types";

/** 最近入库条目的去重/列表 key：优先 id，历史无 id 条目降级用 src/dst/at，避免全落到空字符串。 */
export function intakeItemKey(it: Partial<Pick<IntakeItem, "id" | "src" | "dst" | "at">>): string {
  if (it.id) return String(it.id);
  const parts = [it.src, it.dst, it.at].map((v) => (v == null ? "" : String(v)));
  return parts.some(Boolean) ? parts.join("|") : "";
}

type ToolsState = {
  pending: OrganizePreview | null;
  pendingError: string;
  pendingLoading: boolean;
  loadPending: () => Promise<void>;

  cueItems: CueItem[];
  cueDir: string;
  cueError: string;
  cueLoading: boolean;
  loadCue: () => Promise<void>;

  intake: IntakePayload | null;
  intakeScope: "pending" | "confirmed";
  intakeError: string;
  intakeLoading: boolean;
  loadIntake: (scope?: "pending" | "confirmed") => Promise<void>;
  loadMoreIntake: () => Promise<void>;

  /** 待整理页当前选中的源目录（空 = 全部）。 */
  folder: string;
  setFolder: (dir: string) => void;
};

// 三个面板各自独立计数：旧请求晚到不能覆盖新结果（尤其是切换入库范围/重复点刷新时）。
let pendingSeq = 0;
let cueSeq = 0;
let intakeSeq = 0;

export const useTools = create<ToolsState>((set, getState) => ({
  pending: null as OrganizePreview | null,
  pendingError: "",
  pendingLoading: false,

  loadPending: async () => {
    const seq = ++pendingSeq;
    set({ pendingLoading: true, pendingError: "" });
    try {
      const data = await get<OrganizePreview>("/api/organize/preview");
      if (seq !== pendingSeq) return;
      set({ pending: data, pendingLoading: false });
    } catch (e) {
      if (seq !== pendingSeq) return;
      // 预览失败保留上一次成功结果，只显示错误；清空旧列表会让用户误以为待整理文件消失。
      set({ pendingError: (e as Error).message, pendingLoading: false });
    }
  },

  cueItems: [],
  cueDir: "",
  cueError: "",
  cueLoading: false,

  loadCue: async () => {
    const seq = ++cueSeq;
    set({ cueLoading: true, cueError: "" });
    try {
      const data = await get<{ items: CueItem[]; dir?: string }>("/api/cue/list");
      if (seq !== cueSeq) return;
      set({ cueItems: data.items || [], cueDir: data.dir || "", cueLoading: false });
    } catch (e) {
      if (seq !== cueSeq) return;
      set({ cueItems: [], cueError: (e as Error).message, cueLoading: false });
    }
  },

  intake: null,
  intakeScope: "pending",
  intakeError: "",
  intakeLoading: false,

  loadIntake: async (scope) => {
    const useScope = scope || getState().intakeScope;
    const seq = ++intakeSeq;
    set({ intakeLoading: true, intakeError: "", intakeScope: useScope });
    try {
      const data = await get<IntakePayload>(`/api/intake/recent?scope=${useScope}&limit=200`);
      if (seq !== intakeSeq || useScope !== getState().intakeScope) return;
      set({ intake: data, intakeLoading: false });
    } catch (e) {
      if (seq !== intakeSeq || useScope !== getState().intakeScope) return;
      set({ intake: null, intakeError: (e as Error).message, intakeLoading: false });
    }
  },

  loadMoreIntake: async () => {
    const cur = getState().intake;
    const scope = getState().intakeScope;
    if (!cur || !cur.has_more || getState().intakeLoading) return;
    const seq = intakeSeq;
    set({ intakeLoading: true });
    try {
      const data = await get<IntakePayload>(`/api/intake/recent?scope=${scope}&limit=200&offset=${cur.items.length}`);
      if (seq !== intakeSeq || scope !== getState().intakeScope) return;
      const prev = getState().intake;
      if (!prev) return;
      const seen = new Set(prev.items.map((it) => intakeItemKey(it)).filter(Boolean));
      const fresh = (data.items || []).filter((it) => {
        const key = intakeItemKey(it);
        return !key || !seen.has(key);
      });
      set({
        intake: { ...prev, ...data, items: [...prev.items, ...fresh], has_more: !!data.has_more && fresh.length > 0 },
        intakeLoading: false,
      });
    } catch (e) {
      if (seq !== intakeSeq || scope !== getState().intakeScope) return;
      set({ intakeLoading: false });
      throw e;
    }
  },

  folder: "",
  setFolder: (dir) => set({ folder: dir }),
}));

/** 待整理的源目录分组，左侧列表面板与内容区都用它。 */
export function pendingFolders(preview: OrganizePreview | null): Array<{ dir: string; count: number }> {
  const map = new Map<string, number>();
  (preview?.items || []).forEach((it) => {
    const src = (it.src || "").replace(/\\/g, "/");
    const dir = src.includes("/") ? src.slice(0, src.lastIndexOf("/")) : src;
    map.set(dir, (map.get(dir) || 0) + 1);
  });
  return Array.from(map, ([dir, count]) => ({ dir, count })).sort((a, b) => a.dir.localeCompare(b.dir));
}
