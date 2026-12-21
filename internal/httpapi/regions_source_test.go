package httpapi

import (
	"net/http"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/seed"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 地区表要能区分来源，并把没有国家码、走默认兜底的条目标出来。
func TestRegionsSourceAndFallback(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	stubLibrary(t)

	onlineKey := organize.NormArtistKey("ZZZ Online Artist")
	fallbackKey := organize.NormArtistKey("ZZZ Unknown Artist")
	t.Cleanup(func() {
		_, _ = organize.UpdateRegionCache(func(cur map[string]seed.RegionEntry) {
			delete(cur, onlineKey)
			delete(cur, fallbackKey)
		})
	})
	if _, err := organize.UpdateRegionCache(func(cur map[string]seed.RegionEntry) {
		cur[onlineKey] = seed.RegionEntry{Name: "ZZZ Online Artist", Code: "JP", Area: "Japan", Source: "musicbrainz", At: 1}
		cur[fallbackKey] = seed.RegionEntry{Name: "ZZZ Unknown Artist", Source: "musicbrainz", At: 2}
	}); err != nil {
		t.Fatalf("写地区缓存失败：%v", err)
	}

	code, body := getJSON(t, "/api/artist-regions")
	if code != http.StatusOK {
		t.Fatalf("地区表应 200，实际 %d", code)
	}
	if int(core.NumOr(body["online"], 0)) < 1 {
		t.Fatalf("online 应至少为 1：%v", body["online"])
	}
	if int(core.NumOr(body["fallback"], 0)) < 1 {
		t.Fatalf("fallback 应至少为 1：%v", body["fallback"])
	}
	items, _ := body["items"].([]interface{})
	var online, fallback map[string]interface{}
	for _, it := range items {
		m, _ := it.(map[string]interface{})
		switch m["name"] {
		case "ZZZ Online Artist":
			online = m
		case "ZZZ Unknown Artist":
			fallback = m
		}
	}
	if online == nil || fallback == nil {
		t.Fatalf("条目应出现在列表里：%v", items)
	}
	if online["source"] != "musicbrainz" || online["fallback"] != false {
		t.Fatalf("联网命中条目字段不符：%v", online)
	}
	if fallback["source"] != "musicbrainz" || fallback["fallback"] != true {
		t.Fatalf("无国家码条目应标为 fallback：%v", fallback)
	}
}
