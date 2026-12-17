package store

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func BenchmarkDiffDB6000(b *testing.B) {
	base := buildBenchDB(6000)
	changed := buildBenchDB(6000)
	rec := changed["tracks"].(core.Obj)["000001"].(core.Obj)
	rec["title"] = "改过的标题"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = diffDB(base, changed)
	}
}
