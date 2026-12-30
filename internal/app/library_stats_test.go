package app

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/seed"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 地区识别任务写入磁盘缓存不会改动配置或曲库版本，统计缓存键必须包含
// 地区缓存版本，否则分类统计会一直返回识别前的旧结果。
func TestLibraryStatsCacheKeyTracksRegionCache(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	before := libraryStatsCacheKey()
	if _, err := organize.UpdateRegionCache(func(cur map[string]seed.RegionEntry) {
		cur["test-cache-version-artist"] = seed.RegionEntry{Code: "CN", Source: "musicbrainz"}
	}); err != nil {
		t.Fatal(err)
	}
	after := libraryStatsCacheKey()
	if before == after {
		t.Fatalf("地区缓存更新后统计缓存键未变化：%s", before)
	}
}
