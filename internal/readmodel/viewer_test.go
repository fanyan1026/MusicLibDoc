package readmodel

// 只读访客脱敏的回归测试：顶层键删掉不等于脱敏完成——
// issues[].detail 里带着绝对路径，专辑里内嵌的 tracks 也带着整份曲目记录。

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func viewJSONMap(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("序列化视图失败：%v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("反序列化视图失败：%v", err)
	}
	return out
}

func TestMaskPathTokensKeepsSlashText(t *testing.T) {
	cases := []string{
		"曲风 Pop/Rock、7/12 拍与 1/2 拍",
		"AC/DC、R&B/Soul",
		"评分 10/10，覆盖率 3/4",
	}
	for _, in := range cases {
		if got := maskPathTokens(in); got != in {
			t.Fatalf("普通含斜杠文本不应被当路径脱敏：%q -> %q", in, got)
		}
	}
}

func TestMaskPathTokensHidesAbsolutePaths(t *testing.T) {
	cases := []struct{ in, want string }{
		{"/data/music/周杰伦/叶惠美/01.flac 读取失败", "…/01.flac 读取失败"},
		{`C:\Music\Album\cover.jpg 太大`, "…/cover.jpg 太大"},
		{"没有路径的问题描述", "没有路径的问题描述"},
		{"两个:/a/b.mp3 与 C:/c/d.lrc", "两个:…/b.mp3 与 …/d.lrc"},
	}
	for _, c := range cases {
		if got := maskPathTokens(c.in); got != c.want {
			t.Fatalf("maskPathTokens(%q) = %q，期望 %q", c.in, got, c.want)
		}
	}
}

func TestMaskPathTokensHandlesSpacesURLsAndUNC(t *testing.T) {
	cases := []struct{ in, want string }{
		{"/vol1/1000/My Music/Album/01.flac 读取失败", "…/01.flac 读取失败"},
		{"目录 /vol1/1000/My Music/My Song.flac，歌词不一致", "目录 …/My Song.flac，歌词不一致"},
		{`C:\Music\My Album\cover.jpg 太大`, "…/cover.jpg 太大"},
		{`\\nas\share\My Music\Album\01.flac`, "…/01.flac"},
		{"见/vol1/My Music/a.flac 与 /vol1/Other Album/b.flac 两处", "见…/a.flac 与 …/b.flac 两处"},
		{"参考 https://example.com/vol1/1000/MyMusic/a.flac 保持原样", "参考 https://example.com/vol1/1000/MyMusic/a.flac 保持原样"},
	}
	for _, c := range cases {
		if got := maskPathTokens(c.in); got != c.want {
			t.Fatalf("maskPathTokens(%q) = %q，期望 %q", c.in, got, c.want)
		}
	}
}

func TestTrackForViewerMasksIssueDetails(t *testing.T) {
	track := map[string]any{
		"name": "夜曲",
		"path": "/data/music/a/01.flac",
		"issues": []interface{}{
			map[string]any{"label": "封面缺失", "level": "warn",
				"detail": "/data/music/a/cover.jpg 读不出"},
		},
	}
	got := TrackForViewer(codec.TrackFromObj(track))
	if got.Path != "" {
		t.Fatal("TrackForViewer 必须清空顶层 path")
	}
	if _, ok := viewJSONMap(t, got)["path"]; ok {
		t.Fatal("TrackForViewer 必须从 JSON 中删掉顶层 path")
	}
	if len(got.Issues) != 1 {
		t.Fatalf("issues 应仍为 1 条，实际 %v", got.Issues)
	}
	detail := got.Issues[0].Detail
	if strings.Contains(detail, "/data/music") {
		t.Fatalf("issue detail 里的绝对路径没被脱敏：%q", detail)
	}
	if !strings.Contains(detail, "cover.jpg") {
		t.Fatalf("脱敏不该把文件名一起抹掉：%q", detail)
	}
	// 原始对象不能被就地改掉：曲库缓存是共享的。
	orig, _ := track["issues"].([]interface{})
	if core.Str(orig[0].(map[string]any)["detail"]) != "/data/music/a/cover.jpg 读不出" {
		t.Fatal("TrackForViewer 改到了原始曲目对象")
	}
}

func TestViewerAlbumMasksEmbeddedTracks(t *testing.T) {
	album := map[string]any{
		"id":   "a1",
		"name": "叶惠美",
		"dir":  "/data/music/叶惠美",
		"tracks": []interface{}{
			map[string]any{"name": "以父之名", "path": "/data/music/叶惠美/01.flac"},
		},
	}
	got := albumViewFromObj(viewerAlbumObj(album))
	if got.Dir != "" {
		t.Fatal("viewerAlbum 必须清空 dir")
	}
	if _, ok := viewJSONMap(t, got)["dir"]; ok {
		t.Fatal("viewerAlbum 必须从 JSON 中删掉 dir")
	}
	if len(got.Tracks) != 1 {
		t.Fatalf("tracks 应保留 1 条，实际 %v", got.Tracks)
	}
	if got.Tracks[0].Path != "" {
		t.Fatal("专辑内嵌曲目也必须脱敏 path")
	}
	if _, ok := album["dir"]; !ok {
		t.Fatal("albumViewFromObj 不应修改入参")
	}
}

func TestTrackForViewerMasksVerifyAndComparePaths(t *testing.T) {
	track := map[string]any{
		"name": "夜曲",
		"verify": map[string]any{
			"status": "warn",
			"detail": "歌词文件 /data/music/a/01.lrc 与平台版本不一致",
			"extra": map[string]any{
				"target_lrc": "/data/music/a/01.lrc",
				"nested":     []any{map[string]any{"backup": `C:\Music\a\01.flac`}},
				"spaced":     "/vol1/1000/My Music/Album/01.lrc",
			},
		},
		"compare": map[string]any{
			"verdict": "diff",
			"detail":  "比对 /data/music/a/01.flac 失败",
			"extra":   map[string]any{"path": "/data/music/a/01.flac"},
		},
	}
	got := TrackForViewer(codec.TrackFromObj(track))
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("序列化视图失败：%v", err)
	}
	text := string(b)
	if strings.Contains(text, "/data/music") || strings.Contains(text, `C:\\Music`) || strings.Contains(text, "My Music") {
		t.Fatalf("verify/compare 里的绝对路径没被脱敏：%s", text)
	}
	if !strings.Contains(text, "01.lrc") || !strings.Contains(text, "01.flac") {
		t.Fatalf("脱敏应保留文件名：%s", text)
	}
	origVerify := track["verify"].(map[string]any)
	if core.Str(origVerify["detail"]) != "歌词文件 /data/music/a/01.lrc 与平台版本不一致" {
		t.Fatal("TrackForViewer 改到了原始 verify 对象")
	}
}

func TestTrackForViewerMasksNestedIssueExtra(t *testing.T) {
	track := map[string]any{
		"name": "夜曲",
		"issues": []interface{}{
			map[string]any{
				"label":  "歌词路径问题",
				"detail": "/data/music/a/01.flac 读取失败",
				"extra": map[string]any{
					"target_lrc": "/data/music/a/01.lrc",
					"nested": []interface{}{
						map[string]any{"backup": `C:\Music\a\01.flac`},
						"/data/music/a/cover.jpg",
					},
				},
			},
		},
	}
	got := TrackForViewer(codec.TrackFromObj(track))
	if len(got.Issues) != 1 {
		t.Fatalf("issues 应保留 1 条：%v", got.Issues)
	}
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("序列化视图失败：%v", err)
	}
	text := string(b)
	if strings.Contains(text, "/data/music") || strings.Contains(text, `C:\\Music`) {
		t.Fatalf("嵌套 issue extra 里的绝对路径没被脱敏：%s", text)
	}
	if !strings.Contains(text, "01.lrc") || !strings.Contains(text, "01.flac") {
		t.Fatalf("脱敏应保留文件名：%s", text)
	}
}

func TestTrackForViewerMasksUnknownExtraFields(t *testing.T) {
	track := map[string]any{
		"name":  "AC/DC",
		"title": "Back in Black / AC/DC",
		"fixed_actions": []interface{}{
			"已处理 /vol1/1000/My Music/Album/01.flac",
			`C:\Music\Album\01.lrc`,
		},
		"plugin_info": map[string]any{
			"backup": "/data/music/a/01.flac",
			"note":   "keep me",
		},
	}
	got := TrackForViewer(codec.TrackFromObj(track))
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("序列化视图失败：%v", err)
	}
	text := string(b)
	if strings.Contains(text, "/vol1") || strings.Contains(text, `/data/music`) || strings.Contains(text, `C:\\Music`) {
		t.Fatalf("未知/插件字段里的绝对路径没被脱敏：%s", text)
	}
	if !strings.Contains(text, "01.flac") || !strings.Contains(text, "keep me") {
		t.Fatalf("脱敏应保留文件名和非路径内容：%s", text)
	}
	if !strings.Contains(text, "AC/DC") || !strings.Contains(text, "Back in Black / AC/DC") {
		t.Fatalf("标题里的正常斜杠不应被当成路径脱敏：%s", text)
	}
}

func TestTrackForViewerMasksLrcWriteError(t *testing.T) {
	track := map[string]any{
		"name":            "纯音乐",
		"adopt_path":      "/vol1/1000/Music/Album/01.lrc",
		"lrc_write_error": `写入失败：open /vol1/1000/My Music/Album/01.lrc: permission denied；C:\Music\a\01.lrc`,
	}
	got := TrackForViewer(codec.TrackFromObj(track))
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("序列化视图失败：%v", err)
	}
	text := string(b)
	if strings.Contains(text, `/vol1`) || strings.Contains(text, "My Music") || strings.Contains(text, `C:\\Music`) {
		t.Fatalf("lrc_write_error 里的绝对路径没被脱敏：%s", text)
	}
	if strings.Contains(text, "adopt_path") {
		t.Fatalf("未知的 *_path 字段应从访客视图移除：%s", text)
	}
	if !strings.Contains(text, "01.lrc") {
		t.Fatalf("脱敏应保留文件名：%s", text)
	}
	if core.Str(track["lrc_write_error"]) == "" || !strings.Contains(core.Str(track["lrc_write_error"]), "/vol1") {
		t.Fatal("TrackForViewer 改到了原始 lrc_write_error")
	}
}

func TestSkeletonObjSupportsInterfaceSlices(t *testing.T) {
	al := map[string]any{"id": "a1", "name": "专辑", "tracks": []any{map[string]any{"id": "t1"}}}
	lib := map[string]any{
		"albums": []any{al},
		"artists": []any{
			map[string]any{"id": "ar1", "name": "歌手", "albums": []any{al}},
		},
	}
	sk := skeletonObj(lib)
	albums, ok := sk["albums"].([]any)
	if !ok || len(albums) != 1 {
		t.Fatalf("[]any 专辑列表不应被清空：%#v", sk["albums"])
	}
	gotAlbum, _ := albums[0].(map[string]any)
	if gotAlbum == nil || core.Str(gotAlbum["name"]) != "专辑" {
		t.Fatalf("[]any 专辑骨架字段丢失：%#v", albums[0])
	}
	if _, ok := gotAlbum["tracks"]; ok {
		t.Fatal("[]any 专辑骨架仍带 tracks")
	}
	artists, ok := sk["artists"].([]any)
	if !ok || len(artists) != 1 {
		t.Fatalf("[]any 艺人列表不应被清空：%#v", sk["artists"])
	}
	gotArtist := artists[0].(map[string]any)
	sub, ok := gotArtist["albums"].([]any)
	if !ok || len(sub) != 1 {
		t.Fatalf("[]any 艺人名下专辑应保留：%#v", gotArtist["albums"])
	}
	if _, ok := sub[0].(map[string]any)["tracks"]; ok {
		t.Fatal("[]any 艺人名下专辑仍带 tracks")
	}
	if _, ok := al["tracks"]; !ok {
		t.Fatal("skeletonObj 不应修改原始 []any 曲库对象")
	}
}

func TestSkeletonStripsTracks(t *testing.T) {
	al := map[string]any{"id": "a1", "name": "专辑", "tracks": []interface{}{map[string]any{"id": "t1"}}}
	lib := map[string]any{
		"albums":  []map[string]any{al},
		"artists": []map[string]any{{"id": "ar1", "name": "歌手", "albums": []map[string]any{al}}},
	}
	sk := skeletonObj(lib)
	albums := sk["albums"].([]map[string]any)
	if len(albums) != 1 {
		t.Fatalf("专辑数不对：%d", len(albums))
	}
	if _, ok := albums[0]["tracks"]; ok {
		t.Fatal("骨架里不应再有 tracks")
	}
	if core.Str(albums[0]["name"]) != "专辑" {
		t.Fatalf("专辑名丢了：%q", core.Str(albums[0]["name"]))
	}
	arts := sk["artists"].([]map[string]any)
	ab := arts[0]["albums"].([]map[string]any)
	if _, ok := ab[0]["tracks"]; ok {
		t.Fatal("artists 下的专辑也应去掉 tracks")
	}
	// 原始视图必须原样保留：缓存里那份是完整数据，别被骨架改坏。
	if _, ok := al["tracks"]; !ok {
		t.Fatal("skeletonObj 不应修改传入的曲库视图")
	}
}

func TestSkeletonCompactStripsListFields(t *testing.T) {
	al := map[string]any{
		"id": "a1", "name": "专辑", "dir": "/m/a1", "path": "/m/a1",
		"tracks":    []interface{}{map[string]any{"id": "t1"}},
		"track_ids": []string{"t1"}, "merged_ids": []string{"m1"},
	}
	ar := map[string]any{
		"id": "ar1", "name": "歌手", "album_count": 1,
		"album_ids": []string{"a1"}, "albums": []map[string]any{al},
	}
	lib := map[string]any{"albums": []map[string]any{al}, "artists": []map[string]any{ar}}

	full := skeletonObj(lib)
	fullAlbum := full["albums"].([]map[string]any)[0]
	if _, ok := fullAlbum["dir"]; !ok {
		t.Fatal("管理端普通骨架应保留 dir 供目录树使用")
	}
	if _, ok := fullAlbum["track_ids"]; !ok {
		t.Fatal("普通骨架应保留 track_ids 以兼容旧接口")
	}
	if _, ok := fullAlbum["merged_ids"]; !ok {
		t.Fatal("普通骨架应保留 merged_ids 以兼容旧接口")
	}
	fullArtist := full["artists"].([]map[string]any)[0]
	if _, ok := fullArtist["album_ids"]; !ok {
		t.Fatal("普通骨架应保留艺人 album_ids")
	}
	if _, ok := fullArtist["albums"]; !ok {
		t.Fatal("普通骨架应保留艺人 albums")
	}

	compact := skeletonObj(lib, true)
	compactAlbum := compact["albums"].([]map[string]any)[0]
	for _, k := range []string{"tracks", "track_ids", "merged_ids"} {
		if _, ok := compactAlbum[k]; ok {
			t.Fatalf("compact 骨架不应保留专辑字段 %s", k)
		}
	}
	if core.Str(compactAlbum["dir"]) != "/m/a1" {
		t.Fatalf("管理端 compact 骨架仍应保留 dir：%q", core.Str(compactAlbum["dir"]))
	}
	if core.Str(compactAlbum["name"]) != "专辑" {
		t.Fatalf("compact 骨架应保留专辑名：%q", core.Str(compactAlbum["name"]))
	}
	compactArtist := compact["artists"].([]map[string]any)[0]
	for _, k := range []string{"albums", "album_ids"} {
		if _, ok := compactArtist[k]; ok {
			t.Fatalf("compact 骨架不应保留艺人字段 %s", k)
		}
	}
	// 访客 compact 还要额外脱敏掉 dir/path。
	viewerCompact := viewerSkeletonObj(lib, true)
	viewerAlbum := viewerCompact["albums"].([]map[string]any)[0]
	for _, k := range []string{"dir", "path", "tracks", "track_ids", "merged_ids"} {
		if _, ok := viewerAlbum[k]; ok {
			t.Fatalf("访客 compact 骨架不应保留专辑字段 %s", k)
		}
	}
	if _, ok := viewerCompact["artists"].([]map[string]any)[0]["albums"]; ok {
		t.Fatal("访客 compact 骨架不应保留艺人 albums")
	}
	if core.Str(compactArtist["name"]) != "歌手" {
		t.Fatalf("compact 骨架应保留歌手名：%q", core.Str(compactArtist["name"]))
	}
	if _, ok := al["track_ids"]; !ok || len(ar["albums"].([]map[string]any)) != 1 {
		t.Fatal("compact 骨架不应修改原始曲库对象")
	}
}

func TestAlbumByIDFindsFullAlbum(t *testing.T) {
	al := map[string]any{"id": "a1", "tracks": []interface{}{map[string]any{"id": "t1"}}}
	lib := map[string]any{"albums": []map[string]any{al}}
	got := albumByIDObj(lib, "a1")
	if got == nil {
		t.Fatal("应找到专辑")
	}
	if _, ok := got["tracks"]; !ok {
		t.Fatal("按 id 取的应是带曲目的完整专辑")
	}
	if albumByIDObj(lib, "nope") != nil {
		t.Fatal("不存在的 id 应返回 nil")
	}
}

func TestViewerProjectionFailsClosedOnUnexpectedTypes(t *testing.T) {
	secret := "/vol1/1000/secret/path.flac"
	lib := map[string]any{
		"albums":  map[string]any{"dir": secret},
		"artists": map[string]any{"tracks": []any{map[string]any{"path": secret}}},
		"orphans": secret,
	}
	for name, got := range map[string]map[string]any{
		"library":  LibraryForViewerObj(lib),
		"skeleton": ViewerSkeletonObj(lib),
	} {
		b, err := json.Marshal(got)
		if err != nil {
			t.Fatalf("%s 序列化失败：%v", name, err)
		}
		if strings.Contains(string(b), secret) {
			t.Fatalf("%s 对非预期类型保留了原始对象并泄露路径：%s", name, b)
		}
		if _, ok := got["artists"]; ok {
			if name == "library" {
				t.Fatalf("library 对非预期 artists 应删除对应 key：%v", got["artists"])
			}
		}
	}

	album := map[string]any{
		"id": "a1", "dir": secret,
		"tracks": []interface{}{
			secret,
			map[string]any{"name": "曲目", "path": secret},
		},
	}
	proj := ViewerAlbumObj(album)
	tracks, ok := proj["tracks"].([]interface{})
	if !ok || len(tracks) != 1 {
		t.Fatalf("数组内非 map 元素应丢弃，仅保留投影后的 map：%#v", proj["tracks"])
	}
	if strings.Contains(string(mustJSON(t, proj)), secret) {
		t.Fatalf("专辑投影泄露路径：%s", mustJSON(t, proj))
	}

	badTracks := ViewerAlbumObj(map[string]any{"tracks": map[string]any{"path": secret}})
	if strings.Contains(string(mustJSON(t, badTracks)), secret) {
		t.Fatalf("未知 tracks 类型应 fail-closed：%s", mustJSON(t, badTracks))
	}
	badAlbumList := LibraryForViewerObj(map[string]any{
		"albums":  []interface{}{secret, map[string]any{"id": "a1", "dir": secret}},
		"artists": []interface{}{secret, map[string]any{"id": "ar1", "albums": []interface{}{secret}}},
	})
	if strings.Contains(string(mustJSON(t, badAlbumList)), secret) {
		t.Fatalf("数组内非法元素或嵌套非法 albums 不应泄露：%s", mustJSON(t, badAlbumList))
	}
	badAlbums, ok := badAlbumList["albums"].([]interface{})
	if !ok || len(badAlbums) != 1 {
		t.Fatalf("非法数组元素应被丢弃：%#v", badAlbumList["albums"])
	}
	badArtists, ok := badAlbumList["artists"].([]interface{})
	if !ok || len(badArtists) != 1 {
		t.Fatalf("非法艺人元素应被丢弃：%#v", badAlbumList["artists"])
	}
}
