import js from "@eslint/js";
import globals from "globals";

// 生成的旧前端分段已删除；这里只剩登录页共用的 i18n.js（手写、非构建产物）
// 与 React 前端的 TSX（由 webapp 自己的 tsc/eslint 管，不在本配置范围内）。
const webRules = {
  ...js.configs.recommended.rules,
  // 未使用的局部变量/函数直接报错；函数参数和 catch 绑定允许忽略，
  // 下划线开头表示“明确保留但不使用”。
  "no-unused-vars": ["error", {
    args: "none",
    caughtErrors: "none",
    varsIgnorePattern: "^_",
  }],
  // 存量代码用空 catch 表示明确忽略本地存储、播放器等非致命失败。
  "no-empty": ["error", { allowEmptyCatch: true }],
};

export default [
  {
    ignores: [
      "node_modules/**",
      "playwright-report/**",
      "test-results/**",
      ".playwright/**",
      "cmd/musiclibdoc/web/dist/**",
      "webapp/**",
    ],
  },
  {
    files: ["cmd/musiclibdoc/web/i18n.js"],
    ...js.configs.recommended,
    languageOptions: {
      ecmaVersion: "latest",
      sourceType: "script",
      globals: globals.browser,
    },
    rules: webRules,
  },
  {
    files: ["eslint.config.mjs",
      "playwright.config.mjs",
      "tests/e2e/**/*.mjs",
    ],
    ...js.configs.recommended,
    languageOptions: {
      ecmaVersion: "latest",
      sourceType: "module",
      globals: {
        ...globals.node,
        ...globals.browser,
      },
    },
  },
];
