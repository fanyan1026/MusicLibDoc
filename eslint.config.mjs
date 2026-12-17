import js from "@eslint/js";
import globals from "globals";

// 生成的旧前端分段与独立 i18n.js 已删除；React 前端的 TSX 由 webapp 自己的 tsc/eslint 管，
// 这里只检查根目录的 ESLint 配置与 E2E 脚本。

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
