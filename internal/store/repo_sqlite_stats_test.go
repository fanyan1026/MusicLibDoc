package store

import (
	"errors"
	"testing"
	"time"
)

func TestSQLiteOpCounterRecordsCallsErrorsAndDuration(t *testing.T) {
	var c sqliteOpCounter
	c.record(time.Now().Add(-10*time.Millisecond), nil)
	c.record(time.Now().Add(-20*time.Millisecond), errors.New("boom"))
	got := c.snapshot()
	if got.Calls != 2 || got.Errors != 1 {
		t.Fatalf("计数异常：%+v", got)
	}
	if got.TotalMS < 30 || got.MaxMS < 20 || got.LastMS < 20 {
		t.Fatalf("耗时应累计并记录最大值：%+v", got)
	}
	if snapshot := SQLiteStatsSnapshot(); snapshot.TrackPage.TotalMS > 0 && snapshot.TrackPage.MaxMS == 0 {
		t.Fatalf("快照最大值异常：%+v", snapshot.TrackPage)
	}
}
