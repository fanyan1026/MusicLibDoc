import js from "@eslint/js";
import globals from "globals";

const generatedWeb = "cmd/musiclibdoc/web";
const crossScriptGlobals = {
  MLD: "readonly",
  apiErrTexts: "readonly",
  applyI18nDOM: "readonly",
  currentLang: "readonly",
  setLang: "readonly",
  tr: "readonly",
  trAction: "readonly",
  trApi: "readonly",
  trApiItem: "readonly",
  trAuditAction: "readonly",
  trAutoScrapeSummary: "readonly",
  trFixDetails: "readonly",
  trId: "readonly",
  trIssueLabel: "readonly",
  trJobLog: "readonly",
  trJobMessage: "readonly",
  trJobResult: "readonly",
  trJobTitle: "readonly",
  trLyricReview: "readonly",
  trOrganizeNote: "readonly",
  trResponseWarning: "readonly",
  trServer: "readonly",
};
const webRules = {
  ...js.configs.recommended.rules,
  // 巨石脚本里的跨文件函数和暂存变量很多，先启用其余推荐规则。
  "no-unused-vars": "off",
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
    ],
  },
  {
    files: [`${generatedWeb}/i18n.js`],
    ...js.configs.recommended,
    languageOptions: {
      ecmaVersion: "latest",
      sourceType: "script",
      globals: globals.browser,
    },
    rules: webRules,
  },
  {
    files: [`${generatedWeb}/app.js`],
    ...js.configs.recommended,
    languageOptions: {
      ecmaVersion: "latest",
      sourceType: "script",
      globals: {
        ...globals.browser,
        ...crossScriptGlobals,
      },
    },
    rules: webRules,
  },
  {
    files: [
      "eslint.config.mjs",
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
        S: "readonly",
      },
    },
  },
];
