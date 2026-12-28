import js from "@eslint/js";
import globals from "globals";

// 生成的旧前端分段与独立 i18n.js 已删除；React 前端（webapp/）没有接 ESLint，
// 由 tsc（noUnusedLocals）+ tools/check_i18n.py（AST 门禁）+ tools/check_dead_exports.py 把关。
// 这个配置只自查自身，保证 `npm run lint` 不会因为空目录而报错。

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
    files: ["eslint.config.mjs"],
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
