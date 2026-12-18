/**
 * 运行状态层：轮询 /api/status，把「当前任务」和统计数字放进一份状态里。
 *
 * 任务条、任务列表页、顶栏统计都读它；轮询只有这里一份，避免每个组件各自 setInterval。
 * 任务从 running 变成结束时自动通知曲库层刷新，这是旧版靠 job-watch 分段做的事情。
 */
import { create } from "zustand";
import { get } from "../api/client";
import type { Job, Stats } from "../api/types";
import { useLibrary } from "./library";
import { useTools } from "./tools";

type StatusState = {
  stats: Stats;
  job: Job | null;
  running: Job[];
  queued: Job[];
  online: boolean;
  start: () => void;
  stop: () => void;
  refresh: () => Promise<void>;
};

const POLL_ACTIVE_MS = 2000;
const POLL_IDLE_MS = 6000;
let timer: number | null = null;
let pollStarted = false;
let visibilityBound = false;
let lastJobId = "";
// 2 秒轮询可能叠加：只让最新一次请求更新在线状态、任务快照和收尾刷新。
let statusReqSeq = 0;

function needsFastPoll(s: StatusState): boolean {
  const running = s.running || [];
  return (
    !s.online ||
    (s.queued || []).length > 0 ||
    running.some((j) => j.status === "running" || j.status === "cancelling")
  );
}

function schedulePoll(): void {
  if (!pollStarted || document.hidden || timer !== null) return;
  const delay = needsFastPoll(useStatus.getState()) ? POLL_ACTIVE_MS : POLL_IDLE_MS;
  timer = window.setTimeout(() => {
    timer = null;
    if (document.hidden) return;
    void useStatus
      .getState()
      .refresh()
      .finally(schedulePoll);
  }, delay);
}

function onVisibilityChange(): void {
  if (document.hidden) {
    if (timer !== null) {
      window.clearTimeout(timer);
      timer = null;
    }
    return;
  }
  if (!pollStarted) return;
  void useStatus
    .getState()
    .refresh()
    .finally(schedulePoll);
}

/**
 * 当前应该展示的任务：正在跑的任务优先，其次才是 /api/status 里最近一次结束的任务。
 * `/api/status` 的 job 字段实际是 LastDoneSnapshot，只看它会漏掉正在跑的扫描，
 * 顶栏任务条和任务页都必须用这个选择器，否则扫描时看不到进度。
 */
export function liveJob(s: { job: Job | null; running: Job[] }): Job | null {
  const run = (s.running || []).filter((j) => j.status === "running" || j.status === "cancelling");
  if (run.length) return run[run.length - 1];
  return s.job || null;
}

/** 扫描类任务（扫描/全自动/监听扫描）共用一个后端槽位，进度条也按这一组判断。 */
export function isScanJob(j: Job | null | undefined): boolean {
  return !!j && ["scan", "auto", "watchscan"].includes(j.kind || "");
}

/**
 * 任务进度百分比。后端 progress 是「已处理条数」，不是 0-100：
 * 直接拿去渲染会看到「扫描中 1463%」，所以必须除以 total。
 */
export function jobPercent(j: Job | null | undefined): number {
  if (!j) return 0;
  if (j.status === "done") return 100;
  const total = Number(j.total || 0);
  const cur = Number(j.progress || 0);
  if (!total) return 0;
  return Math.min(100, Math.max(0, Math.round((cur / total) * 100)));
}

export const useStatus = create<StatusState>((set, getState) => ({
  stats: {},
  job: null,
  running: [],
  queued: [],
  online: true,

  refresh: async () => {
    const seq = ++statusReqSeq;
    try {
      const st = await get<{ stats: Stats; job?: Job | null; running?: Job[] | null; queued?: Job[] | null }>("/api/status");
      if (seq !== statusReqSeq) return;
      const job = st.job || null;
      set({
        stats: st.stats || {},
        job,
        running: st.running || [],
        queued: st.queued || [],
        online: true,
      });
      // 任务收尾时刷一次曲库：扫描/整理/入库/检测都会改数据。
      // /api/status 的 job 是最近一次结束的快照：它的 id 变化就代表有任务刚结束，
      // 旧逻辑比较同一个 id 的 running→终态，而快照永远已是终态，分支从不触发。
      if (job && job.id && job.id !== lastJobId && job.status !== "running") {
        lastJobId = job.id;
        // 统一失效：曲库、待整理预览、最近入库都可能被后台任务改过。
        void useLibrary.getState().refresh();
        const tools = useTools.getState();
        void tools.loadPending();
        if (tools.intake) void tools.loadIntake();
      } else if (job && job.id && job.id !== lastJobId) {
        lastJobId = job.id;
      }
    } catch {
      if (seq === statusReqSeq) set({ online: false });
    }
  },

  start: () => {
    if (pollStarted) return;
    pollStarted = true;
    if (!visibilityBound) {
      document.addEventListener("visibilitychange", onVisibilityChange);
      visibilityBound = true;
    }
    void getState()
      .refresh()
      .finally(schedulePoll);
  },

  stop: () => {
    pollStarted = false;
    if (timer !== null) {
      window.clearTimeout(timer);
      timer = null;
    }
    if (visibilityBound) {
      document.removeEventListener("visibilitychange", onVisibilityChange);
      visibilityBound = false;
    }
  },
}));
