package scan

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func albumTracksForTest(n int, artist string) []map[string]any {
	out := make([]map[string]any, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, map[string]any{
			"album_dir":   "/music/周杰伦/范特西",
			"album_name":  "范特西",
			"artist":      artist,
			"artist_main": artist,
		})
	}
	return out
}

// 第三份审计 major 2：单首残留的 AlbumArtist 标签不能劫持整张专辑。
func TestAlbumArtistOfIgnoresMinorityTag(t *testing.T) {
	tracks := albumTracksForTest(5, "周杰伦")
	tracks[2]["album_artist_tag"] = "Various Artists"
	got := AlbumArtistOf(codec.TracksFromObj(tracks), nil)
	if got.Main != "周杰伦" {
		t.Fatalf("单首残留标签不应决定整张专辑，得到 %q", got.Main)
	}
}

// 占多数的 AlbumArtist 标签仍然采信（≥60%）。
func TestAlbumArtistOfMajorityTagWins(t *testing.T) {
	tracks := albumTracksForTest(5, "周杰伦")
	for i := 0; i < 4; i++ {
		tracks[i]["album_artist_tag"] = "周杰伦"
	}
	tracks[4]["album_artist_tag"] = "别人"
	got := AlbumArtistOf(codec.TracksFromObj(tracks), nil)
	if got.Main != "周杰伦" || got.Kind != "normal" {
		t.Fatalf("多数标签应被采信，得到 %q/%q", got.Main, got.Kind)
	}
}

// 「群星」是弱证据：只在压倒性多数（≥90%）时才把整张专辑归到群星。
func TestAlbumArtistOfVariousNeedsStrongMajority(t *testing.T) {
	tracks := albumTracksForTest(5, "周杰伦")
	tracks[0]["album_artist_tag"] = "群星"
	if got := AlbumArtistOf(codec.TracksFromObj(tracks), nil); got.Main != "周杰伦" {
		t.Fatalf("一首「群星」不该把专辑挪到群星，得到 %q", got.Main)
	}
	for i := 0; i < 5; i++ {
		tracks[i]["album_artist_tag"] = "群星"
	}
	if got := AlbumArtistOf(codec.TracksFromObj(tracks), nil); got.Kind != "various" {
		t.Fatalf("全部「群星」时应识别为群星，得到 %q/%q", got.Main, got.Kind)
	}
}
