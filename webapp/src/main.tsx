import React from "react";
import { createRoot } from "react-dom/client";
import { HashRouter } from "react-router-dom";
import App from "./App";
import Login from "./login/Login";
import { initTheme } from "./stores/ui";
import { useLibrary } from "./stores/library";
import { useStatus } from "./stores/status";
import { useAuth } from "./stores/auth";
import { initI18n } from "./i18n";
import "./styles.css";
import "./login/login.css";

initTheme();
initI18n();

const root = createRoot(document.getElementById("root")!);

// 单入口 SPA：服务端把 / 与 /login.html 都指向同一份 index.html，
// 这里按路径决定渲染登录页（登录/首次设置/首次改密）还是主应用，
// 两者共用 styles.css 的皮肤变量、主题切换与 i18n。
const isLogin = /\/login(?:\.html)?\/?$/.test(window.location.pathname);

if (isLogin) {
  document.body.classList.add("login-body");
  root.render(
    <React.StrictMode>
      <Login />
    </React.StrictMode>,
  );
} else {
  // 首屏只拉配置、曲库专辑骨架与状态；曲目列表由各页面按需分页请求。
  // 任何一个失败都不阻塞界面：页面各自会显示自己的错误提示。
  void useLibrary.getState().loadConfig().catch(() => undefined);
  void useLibrary.getState().loadLibrary();
  void useAuth.getState().loadViewer();
  // 断网/网关临时不可用导致首次 health 失败时，网络恢复后立刻再探测一次。
  window.addEventListener("online", () => {
    void useAuth.getState().loadViewer();
  });
  useStatus.getState().start();

  root.render(
    <React.StrictMode>
      <HashRouter>
        <App />
      </HashRouter>
    </React.StrictMode>,
  );
}