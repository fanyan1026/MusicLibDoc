import { defineConfig, mergeConfig } from "vitest/config";
import viteConfig from "./vite.config";

// 覆盖率门禁：在 2026-12-27 补齐核心视图、专辑弹窗、试听组件、待整理项、
// 状态层与设置/登录流程行为测试后的基线（行/语句 90%、分支 79.44%、函数 59.32%）上
// 留出少量余量，低于阈值直接失败，防止覆盖率回退。
// 测试环境继续由各个用例文件头 // @vitest-environment jsdom 决定，这里不配置
// 全局 environment，避免原本跑在 node 环境的纯函数/请求层测试被统一切到 jsdom。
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
        thresholds: {
          lines: 89,
          statements: 89,
          branches: 78,
          functions: 58,
        },
      },
    },
  }),
);