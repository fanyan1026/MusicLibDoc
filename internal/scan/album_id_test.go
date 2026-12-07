package scan

import "testing"

// AlbumIDOf 必须与扫描时的分组口径完全一致（artist_main + 专辑显示名 → shortHash），
// 否则标签编辑重算的 id 与下一次扫描重算的 id 不同，同一目录会裂成两张卡。
func TestAlbumIDOfMatchesScanFormula(t *testing.T) {
	cases := []struct {
		artist, album string
	}{
		{"Taylor Swift", "1989"},
		{"S.H.E", "Forever 新歌+精选"},
		{"周杰伦", "叶惠美"},
		{"Various Artists", "群星合辑"},
	}
	for _, c := range cases {
		want := shortHash(ArtistNormKey(c.artist) + "|" + groupKey(c.album))
		if got := AlbumIDOf(c.artist, c.album); got != want {
			t.Fatalf("AlbumIDOf(%q,%q)=%s，与扫描口径 %s 不一致", c.artist, c.album, got, want)
		}
	}
}
