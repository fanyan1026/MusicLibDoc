package scan

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 复用曲目（签名未变）也会因为专辑重新归组而换歌手/专辑：
// 这类变化不在 status/issues 里，必须通过 mark 回调登记，否则不会落盘。
func TestAssignAlbumArtistsMarksChangedTracks(t *testing.T) {
	tracks := []model.Track{{
		ID: "t1", Path: "/m/a/01.flac", AlbumDir: "/m/a",
		Artist: "歌手", AlbumArtist: "歌手",
		// 故意写成过期值，模拟别名表/地区规则变动后的旧库状态。
		ArtistID: "stale", AlbumID: "stale",
		Extra: map[string]any{"album_name": "专辑"},
	}}
	marked := map[string]bool{}
	assignAlbumArtistsMark(tracks, func(id string) { marked[id] = true })
	if !marked["t1"] {
		t.Fatalf("归组字段被改写却没有登记脏标记：%#v", tracks[0])
	}

	// 同一份数据再跑一遍结果不变，不应重复标脏（避免每次扫描都全库重写）。
	again := map[string]bool{}
	assignAlbumArtistsMark(tracks, func(id string) { again[id] = true })
	if again["t1"] {
		t.Fatalf("归组结果未变却被重复标脏：%#v", tracks[0])
	}
}

// 没有回调时（测试/兼容入口）必须照旧完成归组，不能因为 mark 为 nil 就跳过。
func TestAssignAlbumArtistsWithoutMark(t *testing.T) {
	tracks := []model.Track{{
		ID: "t1", Path: "/m/a/01.flac", AlbumDir: "/m/a",
		Artist: "歌手", AlbumArtist: "歌手",
		Extra: map[string]any{"album_name": "专辑"},
	}}
	assignAlbumArtistsMark(tracks, nil)
	if tracks[0].AlbumArtist == "" {
		t.Fatalf("专辑艺人没有被推断出来：%#v", tracks[0])
	}
}

func core_Str(v interface{}) string {
	s, _ := v.(string)
	return s
}
