package organize

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestRegionMapRejectsPlaceholderDefault(t *testing.T) {
	cfg := core.Obj{"organize": core.Obj{"regions": core.Obj{"default": "群星"}}}
	_, def, _ := RegionMapFromConfig(cfg)
	if def != "其它" {
		t.Fatalf("群星是占位艺人名，兜底类别应为其它，实际 %q", def)
	}
}

func TestCategoryForArtistRegionChinesePriority(t *testing.T) {
	m := map[string]string{"CN": "中文歌手", "JP": "日韩歌手", "KR": "日韩歌手", "US": "欧美歌手"}
	cases := []struct {
		name string
		code string
		want string
	}{
		{"周杰伦", "CN", "中文歌手"},
		{"乔浚丞&王宇佳Leto", "", "中文歌手"},
		{"黄霄云", "US", "中文歌手"},
		{"米津玄師", "JP", "日韩歌手"},
		{"BTS", "KR", "日韩歌手"},
		{"Taylor Swift", "US", "欧美歌手"},
		{"Zed", "", "欧美"},
	}
	for _, c := range cases {
		if got := CategoryForArtistRegion(c.name, c.code, m, "欧美"); got != c.want {
			t.Errorf("CategoryForArtistRegion(%q,%q)=%q want %q", c.name, c.code, got, c.want)
		}
	}
}
