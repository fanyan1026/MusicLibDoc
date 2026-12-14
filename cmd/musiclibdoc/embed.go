package main

import "embed"

// 静态资源仍留在 cmd/musiclibdoc 下，通过 fs.FS 交给 httpapi.Handler，
// 避免 go:embed 因包目录变化而失效。
//
// 只嵌发布需要的形态：web/index.html（默认入口，指向 native/app.mjs）、
// web/login.html、web/i18n.js（两个页面共用）、web/style.css 与 web/ui-icon.png，
// 以及 web/native/（每段一个真模块）。拼接形态 web/app.js / web/classic.html 已退场，
// 不在这里——它们由 `python tools/build_web.py --classic` 按需生成，只用于本地对照，
// 不进二进制。
//
//go:embed web/index.html web/login.html web/i18n.js web/style.css web/ui-icon.png web/native/* ui/*
var webFS embed.FS
