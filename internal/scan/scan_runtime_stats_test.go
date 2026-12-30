package scan

import (
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scanstats"
)

func TestRecordScanRuntimeCountsSummary(t *testing.T) {
	before := scanstats.Stats()
	recordScanRuntime(ScanResult{
		Tracks:      []model.Track{{ID: "a"}, {ID: "b"}},
		BadRoots:    []string{"/missing"},
		SkippedDirs: []string{"/denied", "/io"},
		Incomplete:  true,
	}, 25*time.Millisecond)
	after := scanstats.Stats()
	if after.Runs != before.Runs+1 {
		t.Fatalf("Runs 未递增：%+v -> %+v", before, after)
	}
	if after.Incomplete != before.Incomplete+1 {
		t.Fatalf("Incomplete 未递增：%+v -> %+v", before, after)
	}
	if after.LastTracks != 2 || after.LastBadRoots != 1 || after.LastSkippedDirs != 2 || after.LastDurationMS != 25 {
		t.Fatalf("最近一次扫描摘要异常：%+v", after)
	}
}
