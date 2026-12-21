package jobs

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/seed"
)

func TestArtistLookupCandidates(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"collab amp", "Avicii & Chris Martin", []string{"Avicii & Chris Martin", "Avicii", "Chris Martin"}},
		{"collab feat", "A feat. B", []string{"A feat. B", "A", "B"}},
		{"collab multi", "A feat. B & C", []string{"A feat. B & C", "A", "B", "C"}},
		{"collab cn", "周杰伦、费玉清", []string{"周杰伦、费玉清", "周杰伦", "费玉清"}},
		{"collab slash", "Edward Maya/Violet Light", []string{"Edward Maya/Violet Light", "Edward Maya", "Violet Light"}},
		{"collab amp tight", "乔浚丞&王宇佳Leto", []string{"乔浚丞&王宇佳Leto", "乔浚丞", "王宇佳Leto"}},
		{"collab feat tight", "Vicetone & William feat. 黄霄云", []string{"Vicetone & William feat. 黄霄云", "Vicetone", "William", "黄霄云"}},
		{"plain", "周杰伦", []string{"周杰伦"}},
		{"empty", "  ", nil},
	}
	for _, c := range cases {
		got := artistLookupCandidates(c.in)
		if len(got) != len(c.want) {
			t.Fatalf("%s: got %v want %v", c.name, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%s: got %v want %v", c.name, got, c.want)
			}
		}
	}
}

func TestRememberMissKeepsBuiltinFallback(t *testing.T) {
	key := "avicii"
	r := &regionRun{
		cache: map[string]seed.RegionEntry{
			key: {Name: "Avicii", Code: "SE", Area: "Sweden", Source: "local"},
		},
		delta: map[string]seed.RegionEntry{},
	}
	r.rememberMiss(key, "Avicii", provider.MBArtistInfo{})
	e := r.cache[key]
	if e.Code != "SE" || e.Source != organize.RegionSourceOnlineMiss {
		t.Fatalf("联网没查到时应保留内置国家码并标记来源：%+v", e)
	}
	if d := r.delta[key]; d.Code != "SE" || d.Source != organize.RegionSourceOnlineMiss {
		t.Fatalf("增量应为保留内置后的条目：%+v", d)
	}
}
