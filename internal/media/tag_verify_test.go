package media

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
)

// 回读校验不能只看容器能解析：字段值或歌词内容不一致时必须拒绝提交。
func TestVerifyTagReadbackRejectsDriftedValues(t *testing.T) {
	lyrics := "[00:01.00]新歌词"
	plan := tagPlan{
		updates: map[string]string{
			"title": "新标题", "artist": "新歌手", "track": "7",
			"disc": "1", "year": "2024", "genre": "流行",
		},
		lyrics: &lyrics,
	}
	good := &AudioInfo{
		Title:  "新标题",
		Artist: "新歌手",
		Track:  "7",
		Disc:   "1",
		Year:   "2024",
		Genre:  "流行",
		Lyrics: []InlineLyric{{Key: "LYRICS", Text: lyrics}},
	}
	if err := verifyTagReadback(good, plan); err != nil {
		t.Fatalf("一致的回读应通过：%v", err)
	}
	for _, tc := range []struct {
		name  string
		drift func(*AudioInfo)
	}{
		{"track", func(a *AudioInfo) { a.Track = "6" }},
		{"disc", func(a *AudioInfo) { a.Disc = "2" }},
		{"year", func(a *AudioInfo) { a.Year = "2023" }},
		{"genre", func(a *AudioInfo) { a.Genre = "摇滚" }},
	} {
		drifted := *good
		tc.drift(&drifted)
		if err := verifyTagReadback(&drifted, plan); err == nil {
			t.Fatalf("回读 %s 与写入不一致时必须报错", tc.name)
		}
	}

	wrongTitle := *good
	wrongTitle.Title = "旧标题"
	if err := verifyTagReadback(&wrongTitle, plan); err == nil {
		t.Fatal("回读标题与写入不一致时必须报错")
	}

	wrongLyrics := *good
	wrongLyrics.Lyrics = []InlineLyric{{Key: "LYRICS", Text: "旧歌词"}}
	if err := verifyTagReadback(&wrongLyrics, plan); err == nil {
		t.Fatal("回读歌词与写入不一致时必须报错")
	}

	extraAlias := *good
	extraAlias.Lyrics = []InlineLyric{
		{Key: "LYRICS", Text: lyrics},
		{Key: "UNSYNCEDLYRICS", Text: "残留旧歌词"},
	}
	if err := verifyTagReadback(&extraAlias, plan); err == nil {
		t.Fatal("回读发现多份歌词时必须报错")
	}

	clearPlan := tagPlan{clearLyricLike: true}
	leftover := &AudioInfo{Lyrics: []InlineLyric{{Key: "UNSYNCEDLYRICS", Text: "没清掉"}}}
	if err := verifyTagReadback(leftover, clearPlan); err == nil {
		t.Fatal("清除歌词后仍有残留时必须报错")
	}
	if err := verifyTagReadback(&AudioInfo{}, clearPlan); err != nil {
		t.Fatalf("歌词清干净后应通过：%v", err)
	}
}

// 回读校验不能只看写入字段：plan.clear 中的字段回读仍有残留时也必须拒绝提交。
func TestVerifyTagReadbackRejectsUnclearedFields(t *testing.T) {
	plan := tagPlan{clear: []string{"title", "artist", "track", "disc"}}
	if err := verifyTagReadback(&AudioInfo{Title: "残留标题"}, plan); err == nil {
		t.Fatal("清空标题后回读仍有标题必须报错")
	}
	if err := verifyTagReadback(&AudioInfo{Artist: "残留歌手"}, plan); err == nil {
		t.Fatal("清空歌手后回读仍有歌手必须报错")
	}
	if err := verifyTagReadback(&AudioInfo{Track: "3"}, plan); err == nil {
		t.Fatal("清空曲号后回读仍有曲号必须报错")
	}
	if err := verifyTagReadback(&AudioInfo{Track: "0", Disc: "0"}, plan); err != nil {
		t.Fatalf("数字字段回读为 0 应视作已清空: %v", err)
	}
	if err := verifyTagReadback(&AudioInfo{Track: "0/0", Disc: "0/"}, plan); err != nil {
		t.Fatalf("数字字段回读为 0/0 应视作已清空: %v", err)
	}
	if err := verifyTagReadback(&AudioInfo{}, plan); err != nil {
		t.Fatalf("字段已清空时应通过: %v", err)
	}
}

func TestTagPlanResolvesAliasUpdateClearConflict(t *testing.T) {
	for _, tc := range []struct {
		name        string
		updates     map[string]string
		wantUpdate  map[string]string
		wantCleared []string
	}{
		{
			name:        "clear alias plus exact update",
			updates:     map[string]string{"album_artist": "", "albumartist": "新歌手"},
			wantUpdate:  map[string]string{"albumartist": "新歌手"},
			wantCleared: nil,
		},
		{
			name:        "empty exact plus nonempty alias",
			updates:     map[string]string{"albumartist": "", "album_artist": "别名歌手"},
			wantUpdate:  map[string]string{"albumartist": "别名歌手"},
			wantCleared: nil,
		},
		{
			name:        "only clear via alias",
			updates:     map[string]string{"album_artist": ""},
			wantUpdate:  map[string]string{},
			wantCleared: []string{"albumartist"},
		},
		{
			name:        "deterministic exact wins among nonempty",
			updates:     map[string]string{"album_artist": "别名歌手", "albumartist": "本名歌手"},
			wantUpdate:  map[string]string{"albumartist": "本名歌手"},
			wantCleared: nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := tagPlan{updates: map[string]string{}}
			plan.normalize(tc.updates)
			for k, want := range tc.wantUpdate {
				if got := plan.updates[k]; got != want {
					t.Fatalf("updates[%s] = %q, want %q", k, got, want)
				}
			}
			if len(plan.updates) != len(tc.wantUpdate) {
				t.Fatalf("updates = %v, want %v", plan.updates, tc.wantUpdate)
			}
			for _, key := range tc.wantCleared {
				if !containsString(plan.clear, key) {
					t.Fatalf("clear = %v, 应包含 %q", plan.clear, key)
				}
			}
			for key := range plan.updates {
				if containsString(plan.clear, key) {
					t.Fatalf("字段 %q 同时出现在 updates 与 clear: %v", key, plan.clear)
				}
			}
		})
	}
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestWriteAudioTagsClearsCoreFields(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{"flac", flacFixture},
		{"mp3", mp3Fixture},
		{"m4a", m4aFixture},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := seedTagFixture(t, "song."+tc.name, tc.data, tagio.WriteOptions{
				Title:       "旧标题",
				Artist:      "旧歌手",
				Album:       "旧专辑",
				AlbumArtist: "旧专辑歌手",
				Genre:       "旧流派",
				Year:        2020,
				Track:       "2/10",
				Disc:        "1/2",
			})
			if err := WriteAudioTags(path, map[string]string{
				"title": "", "artist": "", "album": "", "albumartist": "",
				"genre": "", "year": "", "track": "", "disc": "",
			}, nil, false); err != nil {
				t.Fatalf("清空核心字段失败: %v", err)
			}
			info, err := ReadAudio(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Title != "" || info.Artist != "" || info.Album != "" ||
				info.AlbumArtist != "" || info.Genre != "" || info.Year != "" ||
				info.Track != "" || info.Disc != "" {
				t.Fatalf("核心字段未清空: %+v", info)
			}
		})
	}
}

func TestClearLyricAliasesReturnsReadError(t *testing.T) {
	opts := tagio.WriteOptions{}
	if err := clearLyricAliases(filepath.Join(t.TempDir(), "missing.flac"), &opts); err == nil {
		t.Fatal("读取标签失败时必须返回错误，不能静默继续")
	}
}

// 模拟写入后旧别名没清掉：真实写盘链路必须失败，而不是报成功。
func TestWriteLyricsRejectsLeftoverAliases(t *testing.T) {
	path := seedTagFixture(t, "song.flac", flacFixture, tagio.WriteOptions{
		Incremental: true,
		Lyrics:      "旧歌词",
		CustomTags:  map[string]string{"UNSYNCEDLYRICS": "stale-unsynced"},
	})
	newLyrics := "[00:01.00]新歌词"
	plan, err := buildTagPlan(path, nil, nil, &newLyrics, true)
	if err != nil {
		t.Fatal(err)
	}
	info, err := ReadAudio(path)
	if err != nil {
		t.Fatal(err)
	}
	// 故意模拟「新歌词已写入、旧别名仍在」的回读结果，确认 verifyTagReadback 会拦截。
	info.Lyrics = []InlineLyric{
		{Key: "LYRICS", Text: newLyrics},
		{Key: "UNSYNCEDLYRICS", Text: "stale-unsynced"},
	}
	if err := verifyTagReadback(info, plan); err == nil || !strings.Contains(err.Error(), "份歌词") {
		t.Fatalf("残留别名必须被回读校验拦截，实际 err=%v", err)
	}
}
