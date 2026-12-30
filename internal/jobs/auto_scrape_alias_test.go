package jobs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// markAutoResult / markAutoSeen 在 DbTracksChange 回调里改曲目前必须 Clone：
// TrackList 返回浅拷贝，Extra 仍和活库共享。写盘失败时内存必须保持原样。
func TestAutoScrapeMarkWriteFailureKeepsMemoryClean(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	t.Setenv(envkeys.TrimPkgVar, dir)
	store.InitPathsForTest()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.SetTrack("t1", codec.TrackFromObj(map[string]any{"id": "t1", "path": "/music/a.flac", "status": "bad", "sig": "sig1"}))
	}); err != nil {
		t.Fatalf("seed track: %v", err)
	}

	// 关掉现有连接并删掉数据目录，下一次写库必失败。
	store.ResetRepo()
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}

	if err := markAutoResult([]string{"t1"}); err == nil {
		t.Fatal("数据目录不可写时 markAutoResult 应返回错误")
	}
	assertAutoStateClean(t, "markAutoResult")
	// 第二次重新打开 SQLite 也会失败；确保 markAutoSeen 同样没有污染活库。
	store.ResetRepo()
	if err := markAutoSeen([]string{"t1"}); err == nil {
		t.Fatal("数据目录不可写时 markAutoSeen 应返回错误")
	}
	assertAutoStateClean(t, "markAutoSeen")
}

func assertAutoStateClean(t *testing.T, op string) {
	t.Helper()
	store.DbRead(func(lib *model.Library) {
		tr, ok := lib.Tracks["t1"]
		if !ok {
			t.Fatalf("%s 后曲目丢失", op)
		}
		if tr.HasAutoSig() || tr.HasAutoAt() || tr.HasAutoTry() || tr.HasAutoTrySig() {
			t.Fatalf("%s 写盘失败后内存自动刮削字段被污染：sig=%q at=%d try=%d try_sig=%q",
				op, tr.AutoSig, tr.AutoAt, tr.AutoTry, tr.AutoTrySig)
		}
	})
}
