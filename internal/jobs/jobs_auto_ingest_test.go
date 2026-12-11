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

func TestAutoIngestSkipsRevertedFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "undo.flac")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(src, old, old); err != nil {
		t.Fatal(err)
	}
	reverted := map[string]int64{filepath.Clean(src): time.Now().Unix()}
	if !autoIngestWasReverted(src, reverted) {
		t.Fatal("撤销后未变化的文件必须跳过，否则用户撤销会被自动重新入库")
	}

	// 用户重新放了一份更新的同名文件：应允许再次自动入库。
	fresh := time.Now().Add(time.Minute)
	if err := os.Chtimes(src, fresh, fresh); err != nil {
		t.Fatal(err)
	}
	if autoIngestWasReverted(src, reverted) {
		t.Fatal("更新的同名文件不应被旧撤销记录永久拦住")
	}
	if autoIngestWasReverted(filepath.Join(dir, "never.flac"), reverted) {
		t.Fatal("没有撤销记录的路径不应跳过")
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
