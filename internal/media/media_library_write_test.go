package media

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	mltag "github.com/hanxi/tag"
)

func seedTagFixture(t *testing.T, name string, data []byte, opts mltag.WriteOptions) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := mltag.WriteTag(path, opts); err != nil {
		t.Fatalf("准备 fixture 标签失败: %v", err)
	}
	return path
}

func rawTagKeys(t *testing.T, path string) map[string]any {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	meta, err := mltag.ReadFrom(f)
	if err != nil {
		t.Fatal(err)
	}
	return meta.Raw()
}

// 用成熟库写入后，项目再改标题/歌手/专辑时，库必须保留文件里原有的未知字段。
func TestLibraryWritePreservesUnknownFields(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		keys []string
	}{
		{"mp3", mp3Fixture, []string{"txxx", "txxx_0"}},
		{"flac", flacFixture, []string{"comment", "customkey"}},
		{"m4a", m4aFixture, []string{"COMMENT", "CUSTOMKEY"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := seedTagFixture(t, "song."+tc.name, tc.data, mltag.WriteOptions{
				Title:       "旧标题",
				Incremental: true,
				CustomTags:  map[string]string{"COMMENT": "keep-me", "CUSTOMKEY": "keep-value"},
			})
			if err := WriteAudioTags(path, map[string]string{"title": "新标题"}, nil, false); err != nil {
				t.Fatal(err)
			}
			raw := rawTagKeys(t, path)
			lowered := make(map[string]any, len(raw))
			for k, v := range raw {
				lowered[strings.ToLower(k)] = v
			}
			for _, key := range tc.keys {
				if _, ok := lowered[strings.ToLower(key)]; !ok {
					t.Fatalf("未知字段 %q 被写丢，现有键: %v", key, lowered)
				}
			}
			info, err := ReadAudio(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Title != "新标题" {
				t.Fatalf("标题未更新: %q", info.Title)
			}
		})
	}
}

// 切换库以后，仍要满足“只留一份歌词”：历史 UNSYNCEDLYRICS/SYNCLYRICS 必须清掉。
func TestWriteLyricsClearsLegacyAliases(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{"mp3", mp3Fixture},
		{"flac", flacFixture},
		{"m4a", m4aFixture},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := seedTagFixture(t, "song."+tc.name, tc.data, mltag.WriteOptions{
				Incremental: true,
				Lyrics:      "旧歌词",
				CustomTags: map[string]string{
					"UNSYNCEDLYRICS": "stale-unsynced",
					"SYNCLYRICS":     "stale-synced",
				},
			})
			newLyrics := "[00:01.00]新歌词"
			if err := WriteAudioTags(path, nil, &newLyrics, true); err != nil {
				t.Fatal(err)
			}
			info, err := ReadAudio(path)
			if err != nil {
				t.Fatal(err)
			}
			if len(info.Lyrics) != 1 {
				t.Fatalf("应只留一份歌词，实际 %d 份: %+v", len(info.Lyrics), info.Lyrics)
			}
			if !strings.Contains(info.Lyrics[0].Text, "新歌词") {
				t.Fatalf("保留的不是新歌词: %+v", info.Lyrics)
			}
		})
	}
}

// 只清歌词、不写新歌词时，也必须把 USLT/TXXX/历史别名一起清掉。
func TestClearLyricsWithoutNewText(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
	}{{"mp3", mp3Fixture}, {"flac", flacFixture}, {"m4a", m4aFixture}} {
		t.Run(tc.name, func(t *testing.T) {
			path := seedTagFixture(t, "song."+tc.name, tc.data, mltag.WriteOptions{
				Incremental: true,
				Lyrics:      "旧歌词",
				CustomTags:  map[string]string{"UNSYNCEDLYRICS": "stale"},
			})
			if err := WriteAudioTags(path, nil, nil, true); err != nil {
				t.Fatal(err)
			}
			info, err := ReadAudio(path)
			if err != nil {
				t.Fatal(err)
			}
			if len(info.Lyrics) != 0 {
				t.Fatalf("歌词未清干净: %+v", info.Lyrics)
			}
		})
	}
}

// 写入失败必须停在 staging，原文件一个字节都不能变。
func TestWriteAudioTagsStagingFailureLeavesOriginal(t *testing.T) {
	src := filepath.Join("testdata", "tone.mp3")
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "tone.mp3")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	err = WriteAudioTags(path, map[string]string{"year": "not-a-year"}, nil, false)
	if err == nil {
		t.Fatal("非法年份必须返回错误")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("写入失败后原文件被修改")
	}
}

// 只改文本、不传封面时，库的增量写不能把原封面清掉。
func TestLibraryTextWriteKeepsCover(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
	}{{"mp3", mp3Fixture}, {"flac", flacFixture}, {"m4a", m4aFixture}} {
		t.Run(tc.name, func(t *testing.T) {
			path := seedTagFixture(t, "song."+tc.name, tc.data, mltag.WriteOptions{
				Title:       "旧标题",
				Incremental: true,
				Picture:     &mltag.Picture{MIMEType: "image/jpeg", Data: coverFixture},
			})
			if err := WriteAudioTags(path, map[string]string{"artist": "新歌手"}, nil, false); err != nil {
				t.Fatal(err)
			}
			info, err := ReadAudio(path)
			if err != nil {
				t.Fatal(err)
			}
			if len(info.Cover) == 0 {
				t.Fatal("增量改文本后封面丢了")
			}
			if info.Artist != "新歌手" {
				t.Fatalf("歌手未更新: %q", info.Artist)
			}
		})
	}
}
