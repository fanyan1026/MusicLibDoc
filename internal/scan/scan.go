// Package scan 实现曲库扫描、元数据检查与封面缓存。
package scan

import (
	"github.com/fanyan1026/MusicLibDoc/internal/naming"
	"github.com/fanyan1026/MusicLibDoc/internal/tracksig"
)

// 扫描：音频与 LRC 配对、逐曲检测、专辑艺人裁定、离线判重。
// 检测规则版本保持稳定，旧曲库缓存可以直接复用。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type Entry = core.Entry
type pair = core.Pair

const RulesVer = tracksig.RulesVer

const InstrumentalLrc = naming.InstrumentalLrc

// logFallback 写入运行日志；默认直接写 store 日志，测试可在同包内替换以捕获日志。
var logFallback = store.Logf

// manualOf 读取曲目上的人工标记；默认直接读取记录内的手动覆盖，测试可在同包内替换。
var manualOf = func(rec model.Track) *model.Manual { return rec.LoadManual() }

// trackList 默认直接读曲库仓储；测试可在同包内替换以隔离数据库。
var trackList = func() []model.Track {
	var out []model.Track
	library.Tracks.Each(func(t model.Track) { out = append(out, t) })
	return out
}

// loadAlbumMeta 默认直接读 store；测试可在同包内替换以隔离数据库。
var loadAlbumMeta = store.LoadAlbumMeta

// scanLogf 把日志发给本次调用注入的日志钩子；未注入时回退包级 logFallback。
func scanLogf(hook func(level, msg string), level, msg string) {
	if hook != nil {
		hook(level, msg)
		return
	}
	logFallback(level, msg)
}

func pickScanLogf(hooks []func(level, msg string)) func(level, msg string) {
	if len(hooks) > 0 && hooks[0] != nil {
		return hooks[0]
	}
	return logFallback
}

func isInstrumentalName(texts ...string) (bool, string) {
	for _, t := range texts {
		if t == "" {
			continue
		}
		if m := instRe.FindStringSubmatch(t); m != nil {
			return true, m[1]
		}
	}
	return false, ""
}

// ---------------- 遍历与扫描 ----------------
