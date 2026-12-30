package app

// 曲库视图的 JSON 契约锁：后续把 viewer.go 的 map 投影改成类型化视图时，
// 管理员/只读访客/完整/骨架四种组合的 JSON 形状必须保持不变。
// 有意调整响应字段时设置 UPDATE_GOLDEN=1 重新生成并检查 diff。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func contractLibraryFixture() map[string]any {
	track := map[string]any{
		"id": "t1", "name": "童话", "title": "童话", "artist": "光良",
		"album": "童话", "album_id": "a1", "artist_id": "ar1",
		"path": "/vol1/music/光良/童话/01.flac", "rel": "光良/童话/01.flac",
		"lrc_path": "/vol1/music/光良/童话/01.lrc", "lrc_name": "01.lrc",
		"album_dir": "/vol1/music/光良/童话", "track_no": "01", "disc": "1",
		"year": 2005, "duration": 240.5, "lrc_lines": 24, "status": "ok",
		"manual": map[string]any{"perfect": true},
		"issues": []interface{}{
			map[string]any{
				"code": "cover_missing", "label": "封面缺失", "level": "warn",
				"detail": "/vol1/music/光良/童话/cover.jpg 读不出",
				"extra": map[string]any{
					"target_lrc": "/vol1/music/光良/童话/01.lrc",
					"path":       "/vol1/music/光良/童话/01.flac",
				},
			},
		},
	}
	album := map[string]any{
		"id": "a1", "name": "童话", "artist": "光良", "artist_id": "ar1",
		"dir": "/vol1/music/光良/童话", "path": "/vol1/music/光良/童话",
		"year": 2005, "state": "auto", "source": "netease", "platform_id": "123",
		"stats":     map[string]any{"tracks": 1, "lossless": 1},
		"track_ids": []interface{}{"t1"},
		"tracks":    []interface{}{track},
	}
	return map[string]any{
		"albums":       []map[string]any{album},
		"artists":      []map[string]any{{"id": "ar1", "name": "光良", "albums": []map[string]any{album}, "cover": ""}},
		"orphans":      []map[string]any{{"path": "/vol1/music/orphan.flac", "name": "孤儿曲目"}},
		"orphan_count": 1,
	}
}

func TestLibrarySnapshotJSONContract(t *testing.T) {
	withLibrary(t, contractLibraryFixture())
	s := New()
	cases := []struct {
		name   string
		viewer bool
		skel   bool
	}{
		{"admin_full", false, false},
		{"viewer_full", true, false},
		{"admin_skeleton", false, true},
		{"viewer_skeleton", true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := json.MarshalIndent(s.Catalog.LibrarySnapshot(tc.viewer, tc.skel), "", "  ")
			if err != nil {
				t.Fatalf("序列化曲库视图失败：%v", err)
			}
			got = append(got, '\n')
			path := filepath.Join("testdata", "library_"+tc.name+".golden.json")
			if os.Getenv("UPDATE_GOLDEN") == "1" {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("读取视图快照失败（首次生成请设置 UPDATE_GOLDEN=1）：%v", err)
			}
			if string(got) != string(want) {
				t.Fatalf("曲库视图 JSON 形状发生变化，禁止悄悄改前端协议。\n实际：\n%s\n期望：\n%s", got, want)
			}
		})
	}
}

// 类型化字段要能从 raw 快照读出来，未知字段必须继续保留在 JSON 里。
func TestLibraryViewTypedFieldsAndUnknownFields(t *testing.T) {
	fixture := contractLibraryFixture()
	fixture["future_top"] = "keep"
	withLibrary(t, fixture)
	out := New().Catalog.LibrarySnapshot(true, false)
	if len(out.Albums) != 1 || len(out.Artists) != 1 || len(out.Orphans) != 1 {
		t.Fatalf("视图条目数不对：%+v", out)
	}
	album := out.Albums[0]
	if album.ID != "a1" || album.Name != "童话" || album.Artist != "光良" {
		t.Fatalf("专辑类型化字段缺失：%+v", album)
	}
	if album.Dir != "" || album.Path != "" {
		t.Fatalf("访客视图不应保留目录字段：%+v", album)
	}
	if album.Stats.Tracks != 1 || album.Stats.Extra["lossless"] == nil {
		t.Fatalf("统计字段或未知统计项丢失：%+v", album.Stats)
	}
	if len(album.Tracks) != 1 {
		t.Fatalf("专辑下曲目数不对：%+v", album.Tracks)
	}
	track := album.Tracks[0]
	if track.ID != "t1" || track.Title != "童话" || track.Artist != "光良" {
		t.Fatalf("曲目类型化字段缺失：%+v", track)
	}
	if track.Path != "" || track.LrcPath != "" || track.AlbumDir != "" {
		t.Fatalf("访客曲目视图不应保留路径字段：%+v", track)
	}
	if len(track.Issues) != 1 || strings.Contains(track.Issues[0].Detail, "/vol1/music") {
		t.Fatalf("issue 脱敏或类型化不对：%+v", track.Issues)
	}
	if out.Extra["future_top"] != "keep" {
		t.Fatalf("未知顶层字段没进 Extra：%+v", out.Extra)
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"future_top":"keep"`) {
		t.Fatalf("未知字段没保留在 JSON 输出里：%s", b)
	}
}
