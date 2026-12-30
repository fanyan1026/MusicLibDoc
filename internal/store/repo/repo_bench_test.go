package repo

// 存储层基准：量化 SQLite 全量写、增量写与 JSON 全量写的差距，
// 用来判断「6000 首库保存一首歌要多久」，也给迁移耗时一个参考值。

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func buildBenchDB(n int) *model.Library {
	tr := make(map[string]any, n)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("%06d", i)
		tr[id] = map[string]any{
			"id": id, "path": "/music/artist/album/" + id + ".flac",
			"title": "歌曲" + id, "artist": "艺人", "album": "专辑",
			"album_artist": "专辑艺人", "duration": 245,
			"lrc_path": "", "sig": []interface{}{123456, 1700000000}, "rules": "2026.3",
		}
	}
	return codec.LibraryFromObj(map[string]any{"updated": 1, "tracks": tr, "albums": map[string]any{}, "album_meta": map[string]any{}})
}

func benchRepo(b *testing.B, mode string) {
	oldMode := os.Getenv("MUSICLIB_STORE")
	_ = os.Setenv("MUSICLIB_STORE", mode)
	dir := b.TempDir()
	old := dbFile
	dbFile = filepath.Join(dir, "tracks.json")
	ResetRepo()
	b.Cleanup(func() {
		ResetRepo()
		dbFile = old
		if oldMode == "" {
			_ = os.Unsetenv("MUSICLIB_STORE")
		} else {
			_ = os.Setenv("MUSICLIB_STORE", oldMode)
		}
	})
}

func BenchmarkSQLiteFullWrite6000(b *testing.B) {
	benchRepo(b, "sqlite")
	db := buildBenchDB(6000)
	if err := activeRepo().Save(nil, db); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := activeRepo().Save(nil, db); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSQLiteIncremental1of6000(b *testing.B) {
	benchRepo(b, "sqlite")
	base := buildBenchDB(6000)
	if err := activeRepo().Save(nil, base); err != nil {
		b.Fatal(err)
	}
	// 模拟 UpdateTracks 的真实路径：只替换一首，其余 5999 首与写前共享同一个
	// Track 值（结构体拷贝），差集只对一首产生实际 diff。
	next := *base
	next.Tracks = make(map[string]model.Track, len(base.Tracks))
	for k, v := range base.Tracks {
		next.Tracks[k] = v
	}
	one := codec.Obj(base.Tracks["000001"])
	one["title"] = "改过的标题"
	next.Tracks["000001"] = codec.TrackFromObj(one)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		from, to := base, &next
		if i%2 == 1 {
			from, to = &next, base
		}
		if err := activeRepo().Save(from, to); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkJSONFullWrite6000(b *testing.B) {
	benchRepo(b, "json")
	db := buildBenchDB(6000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := activeRepo().Save(nil, db); err != nil {
			b.Fatal(err)
		}
	}
}
