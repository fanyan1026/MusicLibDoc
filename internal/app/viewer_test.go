package app

// 只读访客脱敏的回归测试（r23 P2-06）：顶层键删掉不等于脱敏完成——
// issues[].detail 里带着绝对路径，专辑里内嵌的 tracks 也带着整份曲目记录。

import (
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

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

func TestTrackForViewerMasksIssueDetails(t *testing.T) {
	track := core.Obj{
		"name": "夜曲",
		"path": "/data/music/a/01.flac",
		"issues": []interface{}{
			core.Obj{"label": "封面缺失", "level": "warn",
				"detail": "/data/music/a/cover.jpg 读不出"},
		},
	}
	got := TrackForViewer(track)
	if _, ok := got["path"]; ok {
		t.Fatal("TrackForViewer 必须删掉顶层 path")
	}
	issues := asObjs(t, got["issues"])
	if len(issues) != 1 {
		t.Fatalf("issues 应仍为 1 条，实际 %v", got["issues"])
	}
	detail := core.Str(issues[0]["detail"])
	if strings.Contains(detail, "/data/music") {
		t.Fatalf("issue detail 里的绝对路径没被脱敏：%q", detail)
	}
	if !strings.Contains(detail, "cover.jpg") {
		t.Fatalf("脱敏不该把文件名一起抹掉：%q", detail)
	}
	// 原始对象不能被就地改掉：曲库缓存是共享的。
	orig, _ := track["issues"].([]interface{})
	if core.Str(orig[0].(core.Obj)["detail"]) != "/data/music/a/cover.jpg 读不出" {
		t.Fatal("TrackForViewer 改到了原始曲目对象")
	}
}

func TestViewerAlbumMasksEmbeddedTracks(t *testing.T) {
	album := core.Obj{
		"id":   "a1",
		"name": "叶惠美",
		"dir":  "/data/music/叶惠美",
		"tracks": []interface{}{
			core.Obj{"name": "以父之名", "path": "/data/music/叶惠美/01.flac"},
		},
	}
	got := ViewerAlbum(album)
	if _, ok := got["dir"]; ok {
		t.Fatal("ViewerAlbum 必须删掉 dir")
	}
	tracks := asObjs(t, got["tracks"])
	if len(tracks) != 1 {
		t.Fatalf("tracks 应保留 1 条，实际 %v", got["tracks"])
	}
	if _, ok := tracks[0]["path"]; ok {
		t.Fatal("专辑内嵌曲目也必须脱敏 path")
	}
}

// asObjs 把 []core.Obj / []interface{} 统一成 []core.Obj：曲库对象在深拷贝前后
// 这两种容器都会出现，断言不该关心是哪一种。
func asObjs(t *testing.T, v interface{}) []core.Obj {
	t.Helper()
	switch list := v.(type) {
	case []core.Obj:
		return list
	case []interface{}:
		out := make([]core.Obj, 0, len(list))
		for _, it := range list {
			o, ok := it.(core.Obj)
			if !ok {
				t.Fatalf("列表里有非 Obj 元素：%T", it)
			}
			out = append(out, o)
		}
		return out
	}
	t.Fatalf("不是对象列表：%T", v)
	return nil
}

func TestTrackForViewerMasksNestedIssueExtra(t *testing.T) {
	track := core.Obj{
		"name": "夜曲",
		"issues": []interface{}{
			core.Obj{
				"label":  "歌词路径问题",
				"detail": "/data/music/a/01.flac 读取失败",
				"extra": core.Obj{
					"target_lrc": "/data/music/a/01.lrc",
					"nested": []interface{}{
						core.Obj{"backup": `C:\Music\a\01.flac`},
						"/data/music/a/cover.jpg",
					},
				},
			},
		},
	}
	got := TrackForViewer(track)
	text := ""
	for _, it := range asObjs(t, got["issues"]) {
		text += core.Str(it["detail"])
		if extra, ok := it["extra"].(core.Obj); ok {
			text += core.Str(extra["target_lrc"])
			text += core.Str(extra["nested"])
		}
	}
	if strings.Contains(text, "/data/music") || strings.Contains(text, `C:\Music`) {
		t.Fatalf("嵌套 issue extra 里的绝对路径没被脱敏：%q", text)
	}
	if !strings.Contains(text, "01.lrc") || !strings.Contains(text, "01.flac") {
		t.Fatalf("脱敏应保留文件名：%q", text)
	}
}
