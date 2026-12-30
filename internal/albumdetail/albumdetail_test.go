package albumdetail

import "testing"

func TestAlbumDetailForNilWithoutAlbumID(t *testing.T) {
	if got := AlbumDetailFor(nil, "netease", ""); got != nil {
		t.Fatalf("没有专辑 ID 时不应发请求，实际 %v", got)
	}
	if got := AlbumDetailFor(nil, "qq", "   "); got != nil {
		t.Fatalf("空白专辑 ID 应视为缺失，实际 %v", got)
	}
}
