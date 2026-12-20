package main

// 仅供 main 包测试使用的短名别名。文件名以 _test.go 结尾，生产构建不含。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

type Candidate = core.Candidate
type LrcInfo = core.LrcInfo
type Parsed = core.Parsed
type Quality = core.Quality
type LyricWriteOptions = core.LyricWriteOptions

// 个别测试仍用这个短名读取双语间隔阈值。
var bilingualGap = core.BilingualGap
