package fix_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 这些回调在 cmd 装配层注入；测试迁到包内后需要自己接上同一套实现。
func init() {
	albummeta.RecheckTrack = jobs.RecheckTrack
	albummeta.ApplyManual = func(rec *model.Track, manual, recManual *model.Manual) {
		fix.ApplyManual(rec, manual, recManual)
	}
	albummeta.ManualOf = func(rec model.Track) *model.Manual {
		return fix.ManualOf(&rec)
	}
	albummeta.SaveTrackBatch = library.Tracks.SaveTracks
}

func mp3ID3v23(body []byte) []byte {
	hdr := []byte{'I', 'D', '3', 3, 0, 0,
		byte((len(body) >> 21) & 0x7f),
		byte((len(body) >> 14) & 0x7f),
		byte((len(body) >> 7) & 0x7f),
		byte(len(body) & 0x7f)}
	// 末尾补合法 MPEG 帧头：ReadMP3/写入回读会校验容器，纯 ID3 夹具不再算 MP3。
	return append(append(hdr, body...), 0xFF, 0xFB, 0x90, 0x64, 0, 0)
}

// 标过纯音乐/已处理的曲目（lyricLocked）只是歌词被人工锁定，
// 标签与封面刮削不碰歌词，不应因此整首跳过。
func TestScrapeTagsDoesNotSkipLyricLockedTracks(t *testing.T) {
	initFixTagsTestDB(t)
	p := filepath.Join(t.TempDir(), "song.mp3")
	body := append(media.TextFrameVersion(3, "TIT2", "无度"), media.TextFrameVersion(3, "TPE1", "旧歌手")...)
	body = append(body, media.TextFrameVersion(3, "TALB", "旧专辑")...)
	if err := os.WriteFile(p, mp3ID3v23(body), 0o600); err != nil {
		t.Fatal(err)
	}

	aid := "album-locked"
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.SetAlbum(aid, codec.AlbumFromObj(map[string]any{"name": "平台专辑", "artist": "平台歌手"}))
	}); err != nil {
		t.Fatal(err)
	}

	track := codec.TrackFromObj(map[string]any{"id": "t1", "album_id": aid, "name": "song.mp3", "path": p,
		"tag_writable": true, "title": "无度", "artist": "旧歌手", "album_name": "旧专辑",
		"instrumental": true, "manual": map[string]any{"instrumental": true}})
	if !testLyricLocked(codec.Obj(track)) {
		t.Fatal("前置条件：该曲目应处于歌词锁定状态")
	}

	tagged, _, failed, cancelled := albummeta.ScrapeAudioTagsRange(nil, provider.NewRuntime(store.ConfigFromObj(nil)), model.LyricConfig{}, []model.Track{track},
		func(model.Track) bool { return true }, nil, false, 0, 100)
	if cancelled || failed > 0 {
		t.Fatalf("刮削异常：failed=%d cancelled=%v", failed, cancelled)
	}
	if tagged != 1 {
		t.Fatalf("歌词锁定曲目仍应刮削标签，tagged=%d", tagged)
	}
	info, err := media.ReadMP3(p)
	if err != nil {
		t.Fatal(err)
	}
	// 专辑艺人只写 albumartist：曲目级 artist 不能被专辑艺人覆盖，
	// 否则多艺人专辑/合集的演唱者（含 feat./客串）会被永久改掉。
	if info.Artist != "旧歌手" {
		t.Fatalf("曲目 artist 不应被覆盖：artist=%q", info.Artist)
	}
	if info.AlbumArtist != "平台歌手" || info.Album != "平台专辑" {
		t.Fatalf("标签未被刮削写入：albumartist=%q album=%q", info.AlbumArtist, info.Album)
	}
}

// dryRun 预检同样不能因歌词锁定而漏报可写标签。
func TestScrapeTagsDryRunCountsLockedTrack(t *testing.T) {
	initFixTagsTestDB(t)
	aid := "album-locked-dry"
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.SetAlbum(aid, codec.AlbumFromObj(map[string]any{"name": "平台专辑", "artist": "平台歌手"}))
	}); err != nil {
		t.Fatal(err)
	}
	track := codec.TrackFromObj(map[string]any{"id": "t2", "album_id": aid, "name": "song.mp3", "path": "/nonexist/song.mp3",
		"tag_writable": true, "title": "无度", "artist": "旧歌手", "album_name": "旧专辑",
		"instrumental": true, "manual": map[string]any{"instrumental": true}})
	tagged, _, failed, _ := albummeta.ScrapeAudioTagsRange(nil, provider.NewRuntime(store.ConfigFromObj(nil)), model.LyricConfig{}, []model.Track{track},
		func(model.Track) bool { return true }, nil, true, 0, 100)
	if failed > 0 || tagged != 1 {
		t.Fatalf("预检应计入歌词锁定曲目，tagged=%d failed=%d", tagged, failed)
	}
}
