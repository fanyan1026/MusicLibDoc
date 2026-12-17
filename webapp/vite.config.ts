import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// 产物直接落到 Go 的嵌入目录：cmd/musiclibdoc/web/dist，`go:embed` 后再由 server_static 提供。
// 单入口 SPA：只有 index.html 一份壳，登录页（/login.html）与主界面共用同一构建产物，
// 由 src/main.tsx 按路径决定渲染 Login 还是 App。i18n 词典作为普通 ES 模块打进 bundle。
export default defineConfig({
  plugins: [react()],
  base: "./",
  build: {
    outDir: "../cmd/musiclibdoc/web/dist",
    emptyOutDir: true,
    assetsDir: "assets",
    sourcemap: false,
    rollupOptions: {
      output: {
        // 词典独立成 chunk，避免单文件过大，也便于语言资源单独缓存。
        manualChunks(id) {
          if (id.includes("/src/i18n/")) return "i18n";
          if (id.includes("node_modules")) return "vendor";
        },
      },
    },
  },
  server: {
    proxy: { "/api": "http://127.0.0.1:8899" },
  },
});