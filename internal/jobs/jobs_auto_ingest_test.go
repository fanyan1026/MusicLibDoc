package jobs

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
)

// 自动入库的闸门：缺标签/冲突/刚写完的文件一律不能进库。
func TestAutoIngestReadyGates(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "old.flac")
	if err := os.WriteFile(old, []byte("not a real flac"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-10 * time.Minute)
	if err := os.Chtimes(old, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	base := organize.Item{Src: old, Dst: filepath.Join(dir, "lib", "x.flac")}

	if !autoIngestReady(base, time.Minute) {
		t.Fatal("静置够久的正常条目应放行")
	}
	if autoIngestReady(base, time.Hour) {
		t.Fatal("未达到静置时间不应放行")
	}

	blocked := base
	blocked.Blocked = true
	if autoIngestReady(blocked, time.Minute) {
		t.Fatal("缺标签被 Blocked 的条目不应放行")
	}
	conflict := base
	conflict.Conflict = "exists"
	if autoIngestReady(conflict, time.Minute) {
		t.Fatal("同名冲突条目不应放行")
	}
	emptyDst := base
	emptyDst.Dst = ""
	if autoIngestReady(emptyDst, time.Minute) {
		t.Fatal("目标路径为空不应放行")
	}
}

func TestAutoIngestDelayBounds(t *testing.T) {
	cases := []struct {
		in   interface{}
		want int
	}{
		{float64(10), 30},
		{float64(120), 120},
		{float64(99999), 3600},
		{nil, 120},
	}
	for _, c := range cases {
		org := core.Obj{}
		if c.in != nil {
			org["auto_ingest_delay"] = c.in
		}
		if got := int(autoIngestDelay(org).Seconds()); got != c.want {
			t.Errorf("delay(%v) = %d, want %d", c.in, got, c.want)
		}
	}
}
