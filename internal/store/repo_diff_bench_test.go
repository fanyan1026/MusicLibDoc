package store

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func BenchmarkDiffDB6000(b *testing.B) {
	base := buildBenchDB(6000)
	changed := buildBenchDB(6000)
	rec := changed.Tracks["000001"].Obj()
	rec["title"] = "改过的标题"
	changed.Tracks["000001"] = model.TrackFromObj(rec)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = diffDB(base, changed)
	}
}
