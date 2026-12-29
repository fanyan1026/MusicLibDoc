package scan

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestScanLibraryDeferredResumesFromCheckpoint(t *testing.T) {
	wireScanHooks(t)
	scanEnv(t)
	root := t.TempDir()
	const total = 24
	for i := 0; i < total; i++ {
		writeFile(t, filepath.Join(root, "歌手", "专辑", fmt.Sprintf("%02d.flac", i+1)), "")
	}
	cfg := testScanConfig(map[string]any{"bi": "zh", "music_dirs": []string{root}, "scan_workers": float64(1)})

	var stop atomic.Bool
	res1 := ScanLibraryDeferred(cfg, nil, true, func(done, _ int, _ Progress) {
		if done >= 1 {
			stop.Store(true)
		}
	}, stop.Load)
	if !res1.Stopped {
		t.Fatalf("首次扫描应在中途停下，实际 stopped=%v tracks=%d", res1.Stopped, len(res1.Tracks))
	}
	if len(res1.Tracks) == 0 || len(res1.Tracks) >= total {
		t.Fatalf("首次扫描应只完成一部分，实际 %d / %d", len(res1.Tracks), total)
	}

	sawResume := false
	res2 := ScanLibraryDeferred(cfg, nil, true, func(done, n int, p Progress) {
		if done > 0 && done < n && strings.Contains(p.Text, "继续上次扫描") {
			sawResume = true
		}
	}, nil)
	if !sawResume {
		t.Fatalf("第二次扫描应提示从断点恢复，进度回调未收到恢复提示")
	}
	if res2.Stopped || len(res2.Tracks) != total {
		t.Fatalf("续扫应完成全部 %d 首，实际 tracks=%d stopped=%v", total, len(res2.Tracks), res2.Stopped)
	}
	if err := store.ClearScanCheckpoint(); err != nil {
		t.Fatalf("清理断点失败: %v", err)
	}
}

func TestScanCheckpointFingerprintChangeStartsFresh(t *testing.T) {
	wireScanHooks(t)
	scanEnv(t)
	root := t.TempDir()
	const total = 12
	for i := 0; i < total; i++ {
		writeFile(t, filepath.Join(root, fmt.Sprintf("%02d.flac", i+1)), "")
	}
	cfg1 := testScanConfig(map[string]any{"bi": "zh", "music_dirs": []string{root}, "scan_workers": float64(1)})
	var stop atomic.Bool
	_ = ScanLibraryDeferred(cfg1, nil, true, func(done, _ int, _ Progress) {
		if done >= 1 {
			stop.Store(true)
		}
	}, stop.Load)
	cfg2 := testScanConfig(map[string]any{"bi": "zh-Hans", "music_dirs": []string{root}, "scan_workers": float64(1)})
	sawResume := false
	res := ScanLibraryDeferred(cfg2, nil, true, func(done, n int, p Progress) {
		if done > 0 && done < n && strings.Contains(p.Text, "继续上次扫描") {
			sawResume = true
		}
	}, nil)
	if sawResume {
		t.Fatalf("配置变化后不应复用旧断点")
	}
	if len(res.Tracks) != total {
		t.Fatalf("配置变化后应完整扫描 %d 首，实际 %d", total, len(res.Tracks))
	}
}
