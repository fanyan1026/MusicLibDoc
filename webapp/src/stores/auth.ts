/**
 * 只读访客身份状态：来自 /api/health 的 viewer 标志。
 * 后端在网关普通用户（非管理员/白名单）下返回 viewer=true；本机直连、会话登录与
 * 网关管理员均为 false。访客不能触发写操作，目录页这类依赖本地路径的导航入口也不展示。
 */
import { create } from "zustand";
import { get } from "../api/client";

type AuthState = {
  /** 当前是否为只读访客；未知（尚未拉取 health）时按非访客处理，避免首屏闪隐藏。 */
  viewer: boolean;
  /** 已完成首次 health 探测。 */
  loaded: boolean;
  loadViewer: () => Promise<void>;
};

export const useAuth = create<AuthState>((set) => ({
  viewer: false,
  loaded: false,
  loadViewer: async () => {
    try {
      const h = await get<{ viewer?: boolean }>("/api/health");
      set({ viewer: !!h.viewer, loaded: true });
    } catch {
      // 探测失败不影响普通浏览：保持 viewer=false，写操作仍以后端 RequireWrite 兜底拦截。
      set({ loaded: true });
    }
  },
}));
