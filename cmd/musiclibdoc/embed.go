package main

import "embed"

// 静态资源仍留在 cmd/musiclibdoc 下，通过 fs.FS 交给 httpapi.Handler，
// 避免 go:embed 因包目录变化而失效。
//
//go:embed web/* web/native/* ui/*
var webFS embed.FS
