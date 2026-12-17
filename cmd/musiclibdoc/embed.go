package main

import "embed"

// 静态资源仍留在 cmd/musiclibdoc 下，通过 fs.FS 交给 httpapi.Handler，
// 避免 go:embed 因包目录变化而失效。
//
// 前端全部由 webapp/ 的 Vite 工程产出到 web/dist：主界面 index.html 与登录页
// 登录页与主界面同属单入口 SPA（/login.html 也返回同一份 web/dist/index.html）；共用的语言字典仍是
// web/i18n.js。旧的 web/login.html、web/index.html、web/style.css 与
// web/native/ 分段模块已全部删除，不再进二进制。
// 应用图标在 ui/ 下，由 /ui-icon.png 直接读取。
//
//go:embed web/i18n.js web/dist ui/*
var webFS embed.FS
