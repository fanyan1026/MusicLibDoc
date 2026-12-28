package scan

import (
	"reflect"
	"testing"
)

func TestParseArtistSimpleMatchesFullParse(t *testing.T) {
	for _, raw := range []string{"周杰伦", "Artist 01", "Adele", "群星"} {
		fast, ok := parseArtistSimple(raw)
		if !ok {
			t.Fatalf("parseArtistSimple(%q) 不应回退正则", raw)
		}
		if full := parseArtist(raw); !reflect.DeepEqual(fast, full) {
			t.Fatalf("parseArtistSimple(%q)=%+v，与完整解析 %+v 不一致", raw, fast, full)
		}
	}
	for _, raw := range []string{"A & B", "周杰伦 feat. 蔡依林", "A x B", "Taylor Swift"} {
		if _, ok := parseArtistSimple(raw); ok {
			t.Fatalf("%q 可能命中分隔/合作规则，不应走快速路径", raw)
		}
	}
}