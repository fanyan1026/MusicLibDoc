import { defineConfig, mergeConfig } from "vitest/config";
import viteConfig from "./vite.config";

// 覆盖率先只出报告、不设阈值。测试环境继续由各个用例文件头
// // @vitest-environment jsdom 决定，这里不配置全局 environment，避免原本跑在
// node 环境的纯函数/请求层测试被统一切到 jsdom。
export default mergeConfig(
  viteConfig,
  defineConfig({
    test: {
      coverage: {
        provider: "v8",
        reporter: ["text", "json-summary"],
        reportsDirectory: "./coverage",
        include: ["src/**/*.{ts,tsx}"],
        exclude: ["src/**/*.test.{ts,tsx}", "src/**/*.d.ts", "src/main.tsx"],
      },
    },
  }),
);