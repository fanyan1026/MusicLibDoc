package httpapi

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// 预检（dry_run）允许只传 has_cover 表达「会改封面」，不用把 12MB 图的 base64 传一遍；
// 但实写必须真有字节，避免凭意图写空封面。
func TestTagEditCoverIntent(t *testing.T) {
	cases := []struct {
		name     string
		hasCover bool
		dryRun   bool
		bytes    int
		want     bool
	}{
		{"实写带真实字节", false, false, 100, true},
		{"实写只有意图位", true, false, 0, false},
		{"预检只有意图位", true, true, 0, true},
		{"预检两者都没有", false, true, 0, false},
		{"预检带真实字节", false, true, 100, true},
	}
	for _, c := range cases {
		body := core.Obj{}
		if c.hasCover {
			body["has_cover"] = true
		}
		var cover []byte
		if c.bytes > 0 {
			cover = make([]byte, c.bytes)
		}
		if got := tagEditCoverIntent(body, cover, c.dryRun); got != c.want {
			t.Fatalf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
