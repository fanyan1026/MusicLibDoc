package codec

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 状态字段物理分组后，三方合并仍必须按叶子字段判断，不能把整个嵌入组覆盖。
func TestMergeTrackKeepsIndependentFieldsWithinStateGroups(t *testing.T) {
	base := model.Track{ID: "t1"}
	base.Sig = "old-sig"
	base.Status = "old-status"
	base.AlbumName = "旧专辑名"
	base.ArtistMain = "旧歌手"

	next := base.Clone()
	next.Sig = "new-sig"
	next.AlbumName = "新专辑名"

	cur := base.Clone()
	cur.Status = "cur-status"
	cur.ArtistMain = "新歌手"

	got := MergeTrack(&base, next, &cur)
	if got.Sig != "new-sig" || got.Status != "cur-status" {
		t.Fatalf("Scan 分组内独立字段被整组覆盖：sig=%q status=%q", got.Sig, got.Status)
	}
	if got.AlbumName != "新专辑名" || got.ArtistMain != "新歌手" {
		t.Fatalf("Display 分组内独立字段被整组覆盖：album_name=%q artist_main=%q", got.AlbumName, got.ArtistMain)
	}
}
