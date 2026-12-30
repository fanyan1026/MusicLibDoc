package fix_test

import (
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func initFixTagsTestDB(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
	// SaveConfig 触发的后台目录探测可能落在 t.TempDir 清理窗口里，先等它收敛。
	t.Cleanup(func() {
		if !store.WaitDirCheckIdle(5 * time.Second) {
			t.Errorf("后台目录探测未在 5s 内收敛")
		}
	})
}

// 标签不符的修复必须以平台刮削的真实值为准，不能拿文件夹名覆盖。
func TestFixTagsUsesPlatformMetaNotFolderName(t *testing.T) {
	initFixTagsTestDB(t)
	aid := "album-real"
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.SetAlbum(aid, codec.AlbumFromObj(map[string]any{"name": "真实专辑名", "artist": "真实歌手", "state": "auto",
			"songs": []interface{}{map[string]any{"title": "无度"}}}))
	}); err != nil {
		t.Fatal(err)
	}

	track := map[string]any{"album_id": aid, "tag_writable": true, "name": "07 - 无度.flac",
		"artist": "旧标签歌手", "album": "旧标签专辑", "path": "fake.flac"}

	for _, tc := range []struct {
		field, want string
	}{
		{"artist", "真实歌手"},
		{"album", "真实专辑名"},
	} {
		// expected 是旧版塞进来的文件夹名，必须被忽略。
		issue := map[string]any{"extra": map[string]any{"field": tc.field, "expected": "文件夹名干扰项"}}
		msg, err := testActFixTags(track, issue, true)
		if err != nil {
			t.Fatalf("预检 field=%s 失败：%v", tc.field, err)
		}
		if !strings.Contains(msg, tc.want) {
			t.Fatalf("预检 field=%s 应用平台真实值「%s」，得到 %s", tc.field, tc.want, msg)
		}
		if strings.Contains(msg, "文件夹名") {
			t.Fatalf("预检不应出现文件夹名：%s", msg)
		}
	}
}

// 没有平台刮削数据时，修复必须拒绝，而不是退化成写文件夹名。
func TestFixTagsRefusesWithoutPlatformMeta(t *testing.T) {
	initFixTagsTestDB(t)
	issue := map[string]any{"extra": map[string]any{"field": "artist", "expected": "文件夹名歌手"}}
	track := map[string]any{"album_id": "never-scraped", "tag_writable": true, "name": "x.flac"}

	if _, err := testActFixTags(track, issue, true); err == nil {
		t.Fatal("没有平台真实标签时修复应返回错误提示先刮削")
	}
}

func TestFixTagsWritesMetaArtistValue(t *testing.T) {
	initFixTagsTestDB(t)
	p := filepath.Join(t.TempDir(), "song.mp3")
	body := append(media.TextFrameVersion(3, "TIT2", "无度"), media.TextFrameVersion(3, "TPE1", "旧歌手")...)
	if err := os.WriteFile(p, mp3ID3v23(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []string{filepath.Dir(p)}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	aid := "album-write"
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.SetAlbum(aid, codec.AlbumFromObj(map[string]any{"name": "真实专辑", "artist": "平台歌手"}))
	}); err != nil {
		t.Fatal(err)
	}

	track := map[string]any{"album_id": aid, "tag_writable": true, "name": "song.mp3", "path": p}
	issue := map[string]any{"extra": map[string]any{"field": "artist"}}
	if _, err := testActFixTags(track, issue, false); err != nil {
		t.Fatal(err)
	}
	info, err := media.ReadMP3(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Artist != "平台歌手" {
		t.Fatalf("应写入平台真实歌手，得到 %q", info.Artist)
	}
}
