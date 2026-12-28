/**
 * 运行状态层：轮询 /api/status，把「当前任务」和统计数字放进一份状态里。
 *
 * 任务条、任务列表页、顶栏统计都读它；轮询只有这里一份，避免每个组件各自 setInterval。
 * 任务从 running 变成结束时自动通知曲库层刷新。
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

function sameJSON(a: unknown, b: unknown): boolean {
  if (a === b) return true;
  try {
    return JSON.stringify(a ?? null) === JSON.stringify(b ?? null);
  } catch {
    return false;
  }
}

// 轮询每 6 秒一拍，空库或空闲时大部分响应完全一样。逐字段比较后再决定是否 set，
// 避免顶栏、任务条等订阅者因为新对象/新数组引用被无意义地重渲染。
function sameJob(a: Job | null, b: Job | null): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  if (
    a.id !== b.id ||
    a.status !== b.status ||
    a.kind !== b.kind ||
    a.title !== b.title ||
    a.stage !== b.stage ||
    a.progress !== b.progress ||
    a.total !== b.total ||
    a.message !== b.message ||
    a.message_code !== b.message_code ||
    a.title_code !== b.title_code ||
    a.full !== b.full ||
    a.queue_pos !== b.queue_pos ||
    a.log_seq !== b.log_seq
  ) {
    return false;
  }
  // 已结束的快照不会再变：大日志/失败明细不必每拍重新序列化比较。
  if (a.status !== "running" && a.status !== "cancelling" && a.status !== "queued") return true;
  return (
    a.event_seq === b.event_seq &&
    sameJSON(a.summary, b.summary) &&
    sameJSON(a.message_params, b.message_params) &&
    sameJSON(a.title_params, b.title_params)
  );
}

function sameJobList(a: Job[], b: Job[]): boolean {
  if (a === b) return true;
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) {
    if (!sameJob(a[i], b[i])) return false;
  }
  return true;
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
      const next = {
        stats: st.stats || {},
        job,
        running: st.running || [],
        queued: st.queued || [],
      };
      const cur = getState();
      if (
        !cur.online ||
        !sameJSON(cur.stats, next.stats) ||
        !sameJob(cur.job, next.job) ||
        !sameJobList(cur.running, next.running) ||
        !sameJobList(cur.queued, next.queued)
      ) {
        set({ ...next, online: true });
      }
      // 任务收尾时刷一次曲库：扫描/整理/入库/检测都会改数据。
      // /api/status 的 job 是最近一次结束的快照：它的 id 变化就代表有任务刚结束，
      // 旧逻辑比较同一个 id 的 running→终态，而快照永远已是终态，分支从不触发。
      if (job && job.id && job.id !== lastJobId && job.status !== "running") {
        lastJobId = job.id;
        // 统一失效：曲库和已加载的工具数据都可能被后台任务改过。
        // 统计已经在这一拍 /api/status 里拿到了，直接复用，避免再请求一次。
        void useLibrary.getState().refresh(st.stats || {});
        const tools = useTools.getState();
        // /api/organize/preview 会遍历待整理目录并读标签；没打开过待整理页时
        // pending 还是 null，不要凭空触发一次全目录扫描。
        if (tools.pending) void tools.loadPending();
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
