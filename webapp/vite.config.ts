import { createLogger, defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// i18n.js 是保留给旧页面/登录页共用的全局脚本（非 ES module），有意不经 Vite 打包；
// 过滤这条已知提示，其它构建警告照常输出。
const logger = createLogger();
const rawWarn = logger.warn;
logger.warn = (msg, options) => {
  if (msg.includes(`can't be bundled without type="module"`)) return;
  rawWarn(msg, options);
};

// 产物直接落到 Go 的嵌入目录：cmd/musiclibdoc/web/dist，`go:embed` 后再由 server_static 提供。
// 单入口 SPA：只有 index.html 一份壳，登录页（/login.html）与主界面共用同一构建产物，
// 由 src/main.tsx 按路径决定渲染 Login 还是 App。
export default defineConfig({
  customLogger: logger,
  plugins: [react()],
  base: "./",
  build: {
    outDir: "../cmd/musiclibdoc/web/dist",
    emptyOutDir: true,
    assetsDir: "assets",
    sourcemap: false,
  },
  server: {
    proxy: { "/api": "http://127.0.0.1:8899" },
  },
});