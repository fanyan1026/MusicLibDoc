package main

// 仅供 main 包（含测试）使用的短名类型别名与常量，减少测试代码噪音。
// 这些不是迁移兼容层；真正实现全部在 internal/* 包。
// 历史迁移兼容包装（compat_*.go）已删除，调用方直接引用 internal 导出函数。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

type Obj = core.Obj
type Candidate = core.Candidate
type LrcInfo = core.LrcInfo
type Parsed = core.Parsed
type Quality = core.Quality
type LyricWriteOptions = core.LyricWriteOptions

const VERSION = core.Version

// 个别测试仍用这个短名读取双语间隔阈值。
var bilingualGap = core.BilingualGap

// 生产装配：把 provider 的拉正文能力注入 core 打分路径，
// 把扫描层的艺人归一化注入 provider（避免 provider 反向依赖 scan）。
func init() {
	core.EnsureLyric = provider.EnsureLyric
	provider.ArtistNormKey = scan.ArtistNormKey
}
