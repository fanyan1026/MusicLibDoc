package codec

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

var trackBenchSink model.Track

func BenchmarkTrackFromObj(b *testing.B) {
	src := map[string]any{
		"id": "t1", "path": "/music/artist/album/01.flac", "rel": "artist/album/01.flac",
		"name": "01.flac", "title": "晴天", "artist": "周杰伦", "album": "叶惠美",
		"album_artist": "周杰伦", "album_id": "a1", "artist_id": "ar1",
		"album_dir": "/music/artist/album", "track_no": "1", "disc": "1",
		"lrc_path": "/music/artist/album/01.lrc", "lrc_name": "01.lrc",
		"status": "ok", "duration": 269.5, "lrc_lines": 40,
		"year": 2003, "mtime": int64(1700000000), "size": int64(30000000),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		trackBenchSink = TrackFromObj(src)
	}
}
