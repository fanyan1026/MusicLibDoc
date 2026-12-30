package scanstats

import (
	"testing"
	"time"
)

func TestRecordAccumulatesCountersAndSnapshot(t *testing.T) {
	before := Stats()
	Record(false, false, 1500*time.Millisecond, 10, 1, 2)
	Record(true, true, 500*time.Millisecond, 3, 0, 4)
	after := Stats()
	if after.Runs != before.Runs+2 || after.Incomplete != before.Incomplete+1 || after.Stopped != before.Stopped+1 {
		t.Fatalf("运行计数异常: before=%+v after=%+v", before, after)
	}
	if after.LastDurationMS != 500 || after.LastTracks != 3 || after.LastBadRoots != 0 || after.LastSkippedDirs != 4 {
		t.Fatalf("最近一次摘要异常: %+v", after)
	}
	if after.TotalDurationMS != before.TotalDurationMS+2000 {
		t.Fatalf("累计耗时异常: before=%d after=%d", before.TotalDurationMS, after.TotalDurationMS)
	}
}
