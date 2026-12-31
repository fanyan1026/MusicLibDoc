// Package scanstats 记录扫描运行累计计数与最近一次摘要，供扫描流程与 /debug/metrics 观测。
// 纯叶子包，只依赖标准库；扫描流程写入，传输层只读快照。
package scanstats

import (
	"sync/atomic"
	"time"
)

// RuntimeStats 是扫描运行的累计计数与最近一次摘要，JSON 字段保持历史协议不变。
type RuntimeStats struct {
	Runs            uint64 `json:"runs"`
	Incomplete      uint64 `json:"incomplete"`
	Stopped         uint64 `json:"stopped"`
	LastDurationMS  uint64 `json:"last_duration_ms"`
	LastTracks      uint64 `json:"last_tracks"`
	LastBadRoots    uint64 `json:"last_bad_roots"`
	LastSkippedDirs uint64 `json:"last_skipped_dirs"`
	TotalDurationMS uint64 `json:"total_duration_ms"`
}

type counters struct {
	runs            atomic.Uint64
	incomplete      atomic.Uint64
	stopped         atomic.Uint64
	lastDurationMS  atomic.Uint64
	lastTracks      atomic.Uint64
	lastBadRoots    atomic.Uint64
	lastSkippedDirs atomic.Uint64
	totalDurationMS atomic.Uint64
}

var runtime counters

// Record 记录一次扫描结束摘要。
func Record(incomplete, stopped bool, elapsed time.Duration, tracks, badRoots, skippedDirs int) {
	ms := uint64(elapsed.Milliseconds()) // #nosec G115 -- elapsed 为扫描耗时，正常非负
	runtime.runs.Add(1)
	runtime.totalDurationMS.Add(ms)
	runtime.lastDurationMS.Store(ms)
	runtime.lastTracks.Store(uint64(tracks))           // #nosec G115 -- 统计计数由扫描流程传入，非负
	runtime.lastBadRoots.Store(uint64(badRoots))       // #nosec G115 -- 同上
	runtime.lastSkippedDirs.Store(uint64(skippedDirs)) // #nosec G115 -- 同上
	if incomplete {
		runtime.incomplete.Add(1)
	}
	if stopped {
		runtime.stopped.Add(1)
	}
}

// Stats 返回扫描计数快照。
func Stats() RuntimeStats {
	return RuntimeStats{
		Runs:            runtime.runs.Load(),
		Incomplete:      runtime.incomplete.Load(),
		Stopped:         runtime.stopped.Load(),
		LastDurationMS:  runtime.lastDurationMS.Load(),
		LastTracks:      runtime.lastTracks.Load(),
		LastBadRoots:    runtime.lastBadRoots.Load(),
		LastSkippedDirs: runtime.lastSkippedDirs.Load(),
		TotalDurationMS: runtime.totalDurationMS.Load(),
	}
}
