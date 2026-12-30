package httpapi

import (
	"bytes"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 缺歌词的曲目已计入 missing，不能再进 ok，否则前端「正常 + 缺歌词」会超过总数。
func TestComputeStatsOKExcludesMissing(t *testing.T) {
	db := map[string]any{"tracks": map[string]any{
		"a": map[string]any{"lrc_path": "/l/a.lrc", "status": "ok"},
		"b": map[string]any{"status": "ok"},
		"c": map[string]any{"status": "warn"},
		"d": map[string]any{"status": "ok", "instrumental": true},
	}}
	st := ComputeStats(codec.LibraryFromObj(db))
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

// StatsSnapshot 必须随曲库版本失效，命中缓存时返回互不共享的副本。
func TestStatsSnapshotCachedByVersion(t *testing.T) {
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
	if got := StatsSnapshot().Tracks; got != 1 {
		t.Fatalf("首次统计 tracks=%d", got)
	}
	// 返回值是值拷贝，调用方修改后下一次仍返回原值。
	first := StatsSnapshot()
	first.Tracks = 999
	if got := StatsSnapshot().Tracks; got != 1 {
		t.Fatalf("缓存被调用方污染：tracks=%d", got)
	}

	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.DropTable("tracks")
		ch.SetTrack("a", codec.TrackFromObj(map[string]any{"id": "a"}))
		ch.SetTrack("b", codec.TrackFromObj(map[string]any{"id": "b"}))
	}); err != nil {
		t.Fatal(err)
	}
	if got := StatsSnapshot().Tracks; got != 2 {
		t.Fatalf("写库后统计未失效：tracks=%d", got)
	}
}

func TestCSVCellFormulaPrefix(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"=1+1", "\"'=1+1\""},
		{"＝1+1", "\"'＝1+1\""},
		{"－1", "\"'－1\""},
		{"+1", "\"'+1\""},
		{"@sum", "\"'@sum\""},
		{"中文名", "\"中文名\""},
		{"", "\"\""},
	}
	for _, c := range cases {
		if got := csvCell(c.in); got != c.want {
			t.Fatalf("csvCell(%q)=%s，期望 %s", c.in, got, c.want)
		}
	}
}

func TestWriteCSVRowDoesNotMutateCaller(t *testing.T) {
	fields := []string{"=x", `a"b`}
	var b bytes.Buffer
	writeCSVRow(&b, fields)
	if got, want := b.String(), "\"'=x\",\"a\"\"b\"\n"; got != want {
		t.Fatalf("writeCSVRow=%q，期望 %q", got, want)
	}
	if fields[0] != "=x" || fields[1] != `a"b` {
		t.Fatalf("调用方切片被改写：%#v", fields)
	}
}

// 包装器要在 Write 与 WriteHeader 上都补前缀，并透传 Flush / ReadFrom。
func TestGatewayLocationWriter(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &gatewayLocationWriter{ResponseWriter: rec, prefix: "/app/music"}
	w.Header().Set("Location", "/login")
	if _, err := w.Write([]byte("hi")); err != nil {
		t.Fatal(err)
	}
	if loc := rec.Header().Get("Location"); loc != "/app/music/login" {
		t.Fatalf("隐式 200 时未补前缀：%q", loc)
	}
	// 幂等：再写一次不会叠加前缀。
	if _, err := w.Write([]byte("hi")); err != nil {
		t.Fatal(err)
	}
	if loc := rec.Header().Get("Location"); loc != "/app/music/login" {
		t.Fatalf("前缀被叠加：%q", loc)
	}

	// ReadFrom 走 io.Copy 兜底（ResponseRecorder 不实现 ReaderFrom）。
	n, err := w.ReadFrom(strings.NewReader("abcdef"))
	if err != nil || n != 6 {
		t.Fatalf("ReadFrom n=%d err=%v", n, err)
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte("abcdef")) {
		t.Fatalf("ReadFrom 内容未写入：%q", rec.Body.String())
	}

	w.Flush()
	if !rec.Flushed {
		t.Fatal("Flush 未透传到下层")
	}
}
