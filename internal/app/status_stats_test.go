package app

import (
	"os"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 缺歌词的曲目已计入 missing，不能再进 ok，否则前端「正常 + 缺歌词」会超过总数。
func TestComputeStatusStatsOKExcludesMissing(t *testing.T) {
	db := map[string]any{"tracks": map[string]any{
		"a": map[string]any{"lrc_path": "/l/a.lrc", "status": "ok"},
		"b": map[string]any{"status": "ok"},
		"c": map[string]any{"status": "warn"},
		"d": map[string]any{"status": "ok", "instrumental": true},
	}}
	st := computeStatusStats(codec.LibraryFromObj(db))
	if st.Tracks != 4 {
		t.Fatalf("tracks=%d", st.Tracks)
	}
	missing, okCnt, warn := st.Missing, st.OK, st.Warn
	if missing != 2 || okCnt != 2 || warn != 1 {
		t.Fatalf("missing=%d ok=%d warn=%d", missing, okCnt, warn)
	}
	if okCnt+missing > 4 {
		t.Fatalf("ok+missing 超过总数：%d+%d>4", okCnt, missing)
	}
}

// StatusStats 必须随曲库版本失效，命中缓存时返回互不共享的副本。
func TestStatusStatsCachedByVersion(t *testing.T) {
	old, had := os.LookupEnv("TRIM_PKGVAR")
	if err := os.Setenv("TRIM_PKGVAR", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	store.InitPathsForTest()
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("TRIM_PKGVAR", old)
		} else {
			_ = os.Unsetenv("TRIM_PKGVAR")
		}
		store.InitPathsForTest()
	})

	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.DropTable("tracks")
		ch.SetTrack("a", codec.TrackFromObj(map[string]any{"id": "a"}))
	}); err != nil {
		t.Fatal(err)
	}
	svc := New()
	if got := svc.Catalog.StatusStats().Tracks; got != 1 {
		t.Fatalf("首次统计 tracks=%d", got)
	}
	// 返回值是值拷贝，调用方修改后下一次仍返回原值。
	first := svc.Catalog.StatusStats()
	first.Tracks = 999
	if got := svc.Catalog.StatusStats().Tracks; got != 1 {
		t.Fatalf("缓存被调用方污染：tracks=%d", got)
	}

	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.DropTable("tracks")
		ch.SetTrack("a", codec.TrackFromObj(map[string]any{"id": "a"}))
		ch.SetTrack("b", codec.TrackFromObj(map[string]any{"id": "b"}))
	}); err != nil {
		t.Fatal(err)
	}
	if got := svc.Catalog.StatusStats().Tracks; got != 2 {
		t.Fatalf("写库后统计未失效：tracks=%d", got)
	}
}

// trackHasInfo：只有 info 级问题才算「有提示」，warn/error 不算。
func TestTrackHasInfo(t *testing.T) {
	rec := map[string]any{"id": "t1"}
	if trackHasInfo(codec.TrackFromObj(rec)) {
		t.Fatal("没有问题不该算有提示")
	}
	rec["issues"] = []map[string]any{{"level": "warn", "code": "x"}}
	if trackHasInfo(codec.TrackFromObj(rec)) {
		t.Fatal("warn 不该算 info")
	}
	rec["issues"] = []map[string]any{{"level": "warn", "code": "x"}, {"level": "info", "code": "y"}}
	if !trackHasInfo(codec.TrackFromObj(rec)) {
		t.Fatal("有 info 应返回 true")
	}
}
