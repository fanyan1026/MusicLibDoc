package repo

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func BenchmarkDiffDB6000(b *testing.B) {
	base := buildBenchDB(6000)
	changed := buildBenchDB(6000)
	rec := codec.Obj(changed.Tracks["000001"])
	rec["title"] = "改过的标题"
	changed.Tracks["000001"] = codec.TrackFromObj(rec)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = diffDB(base, changed)
	}
}
