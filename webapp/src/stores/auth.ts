/**
 * 只读访客身份状态：来自 /api/health 的 viewer 标志。
 * 后端在网关普通用户（非管理员/白名单）下返回 viewer=true；本机直连、会话登录与
 * 网关管理员均为 false。
 *
 * 三态：unknown（尚未探测成功）/ viewer（只读访客）/ admin（可写管理员）。
 * 探测失败时保持 unknown 并指数退避重试，绝不按管理员渲染写操作界面；
 * 兼容字段 viewer 在 unknown 时也为 true（未确认管理员前按只读处理，fail-closed）。
 */
import { create } from "zustand";
import { get } from "../api/client";

type AuthRole = "unknown" | "viewer" | "admin";

type AuthState = {
  /** 权限状态真源。 */
  role: AuthRole;
  /** 兼容旧界面的只读标志：仅 role === "admin" 时为 false。 */
  viewer: boolean;
  /** 已完成一次成功的 health 探测（role 已确定）。 */
  loaded: boolean;
  /** 仅当已确认是管理员时返回 true。 */
  canWrite: () => boolean;
  loadViewer: () => Promise<void>;
};

const RETRY_BASE_MS = 1000;
const RETRY_MAX_MS = 30000;
let retryTimer: ReturnType<typeof setTimeout> | null = null;
let retryDelay = RETRY_BASE_MS;
let probing: Promise<void> | null = null;

function clearRetry() {
  if (retryTimer !== null) {
    clearTimeout(retryTimer);
    retryTimer = null;
  }
}

function scheduleRetry() {
  if (retryTimer !== null) return;
  const delay = retryDelay;
  retryDelay = Math.min(RETRY_MAX_MS, retryDelay * 2);
  retryTimer = setTimeout(() => {
    retryTimer = null;
    void useAuth.getState().loadViewer();
  }, delay);
}

export const useAuth = create<AuthState>((set, getState) => ({
  role: "unknown",
  viewer: true,
  loaded: false,
  canWrite: () => getState().role === "admin",
  loadViewer: () => {
    if (probing) return probing;
    probing = (async () => {
      try {
        const h = await get<{ viewer?: boolean }>("/api/health");
        clearRetry();
        retryDelay = RETRY_BASE_MS;
        const role: AuthRole = h.viewer ? "viewer" : "admin";
        set({ role, viewer: role !== "admin", loaded: true });
      } catch {
        // 探测失败时 role 保持/回到 unknown：按钮继续隐藏，稍后自动重试，
        // 写操作仍以后端 RequireWrite 兜底拦截。
        set({ role: "unknown", viewer: true, loaded: false });
        scheduleRetry();
      }
    })().finally(() => {
      probing = null;
    });
    return probing;
  },
}));

/** 统一写操作门控：只有健康探测明确返回非访客后才允许渲染/触发写入口。 */
export function useCanWrite(): boolean {
  return useAuth((s) => s.role === "admin");
}