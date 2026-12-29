package scan

import (
	"sync/atomic"
	"time"
)

// RuntimeStats 是扫描运行的累计计数与最近一次摘要，供 /debug/metrics 观测。
// 只统计扫描入口实际执行的次数；测试进程内会累计。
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

type scanRuntimeCounters struct {
	runs            atomic.Uint64
	incomplete      atomic.Uint64
	stopped         atomic.Uint64
	lastDurationMS  atomic.Uint64
	lastTracks      atomic.Uint64
	lastBadRoots    atomic.Uint64
	lastSkippedDirs atomic.Uint64
	totalDurationMS atomic.Uint64
}

var scanRuntime scanRuntimeCounters

// ScanRuntimeStats 返回扫描计数快照。
func ScanRuntimeStats() RuntimeStats {
	return RuntimeStats{
		Runs:            scanRuntime.runs.Load(),
		Incomplete:      scanRuntime.incomplete.Load(),
		Stopped:         scanRuntime.stopped.Load(),
		LastDurationMS:  scanRuntime.lastDurationMS.Load(),
		LastTracks:      scanRuntime.lastTracks.Load(),
		LastBadRoots:    scanRuntime.lastBadRoots.Load(),
		LastSkippedDirs: scanRuntime.lastSkippedDirs.Load(),
		TotalDurationMS: scanRuntime.totalDurationMS.Load(),
	}
}

func recordScanRuntime(res ScanResult, elapsed time.Duration) {
	ms := uint64(elapsed.Milliseconds())
	scanRuntime.runs.Add(1)
	scanRuntime.totalDurationMS.Add(ms)
	scanRuntime.lastDurationMS.Store(ms)
	scanRuntime.lastTracks.Store(uint64(len(res.Tracks)))
	scanRuntime.lastBadRoots.Store(uint64(len(res.BadRoots)))
	scanRuntime.lastSkippedDirs.Store(uint64(len(res.SkippedDirs)))
	if res.Incomplete {
		scanRuntime.incomplete.Add(1)
	}
	if res.Stopped {
		scanRuntime.stopped.Add(1)
	}
}
