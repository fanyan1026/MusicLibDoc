package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestTrackForViewerStripsAbsolutePaths(t *testing.T) {
	in := core.Obj{
		"title":               "song",
		"path":                "/music/song.flac",
		"lrc_path":            "/music/song.lrc",
		"album_dir":           "/music/album",
		"cover_embedded_path": "/cache/cover.jpg",
	}
	out := trackForViewer(in)
	for _, k := range []string{"path", "lrc_path", "album_dir", "cover_embedded_path"} {
		if _, ok := out[k]; ok {
			t.Fatalf("访客投影仍包含 %s", k)
		}
	}
	if out["title"] != "song" {
		t.Fatalf("访客投影丢失标题：%v", out)
	}
	if in["path"] != "/music/song.flac" {
		t.Fatal("访客投影不应修改原记录")
	}
}

func TestLibraryForViewerStripsAlbumPaths(t *testing.T) {
	album := core.Obj{"id": "a1", "name": "专辑", "dir": "/music/a1", "path": "/music/a1"}
	lib := core.Obj{
		"albums": []core.Obj{album},
		"artists": []core.Obj{{
			"id": "ar1", "name": "歌手",
			"albums": []core.Obj{album},
		}},
		"orphans": []interface{}{core.Obj{"name": "x.flac", "path": "/music/x.flac"}},
	}
	out := libraryForViewer(lib)
	checkNoPath := func(label string, a core.Obj) {
		if _, ok := a["dir"]; ok {
			t.Fatalf("%s 仍包含 dir", label)
		}
		if _, ok := a["path"]; ok {
			t.Fatalf("%s 仍包含 path", label)
		}
	}
	albs, _ := out["albums"].([]core.Obj)
	checkNoPath("albums[0]", albs[0])
	artists, _ := out["artists"].([]core.Obj)
	nested, _ := artists[0]["albums"].([]core.Obj)
	checkNoPath("artists[0].albums[0]", nested[0])
	orphans, _ := out["orphans"].([]interface{})
	checkNoPath("orphans[0]", orphans[0].(core.Obj))
	if _, ok := lib["albums"].([]core.Obj)[0]["dir"]; !ok {
		t.Fatal("访客投影不应修改原曲库缓存")
	}
}

func TestConfigForViewerStripsMusicDirs(t *testing.T) {
	cfg := core.Obj{"music_dirs": []interface{}{"/vol2/音乐", "/vol1/备份"}, "username": "admin"}
	out := ConfigForViewer(cfg)
	if _, ok := out["music_dirs"].([]interface{}); !ok || len(out["music_dirs"].([]interface{})) != 0 {
		t.Fatalf("访客配置仍下发音乐目录：%v", out["music_dirs"])
	}
	if out["music_dirs_redacted"] != 2 {
		t.Fatalf("访客配置缺少音乐目录数量：%v", out["music_dirs_redacted"])
	}
}

func TestConfigForViewerStripsProxy(t *testing.T) {
	cfg := core.Obj{
		"net":        core.Obj{"proxy": "http://user:pass@10.0.0.5:3128", "prefer_ipv4": true},
		"music_dirs": []interface{}{"/vol2/音乐"},
	}
	out := ConfigForViewer(cfg)
	n, ok := out["net"].(core.Obj)
	if !ok {
		t.Fatalf("访客配置丢失 net 段：%v", out["net"])
	}
	if _, has := n["proxy"]; has {
		t.Fatalf("访客配置仍下发代理地址：%v", n["proxy"])
	}
	if n["proxy_set"] != true {
		t.Fatalf("访客配置缺少代理已配置标记：%v", n["proxy_set"])
	}
	if n["prefer_ipv4"] != true {
		t.Fatalf("访客配置不应影响 prefer_ipv4：%v", n["prefer_ipv4"])
	}
	if orig, ok := cfg["net"].(core.Obj); !ok || core.Str(orig["proxy"]) == "" {
		t.Fatal("不应修改原配置对象")
	}
}

func TestAlbumMetaEditIsPostOnly(t *testing.T) {
	if !postOnlyAPIs["/api/album/meta/edit"] {
		t.Fatal("/api/album/meta/edit 必须限制为 POST，避免 GET 触发写标签")
	}
	if !postOnlyAPIs["/api/job/retry"] {
		t.Fatal("失败重试必须限制为 POST")
	}
}

func TestViewerCannotReadAudit(t *testing.T) {
	for _, p := range []string{"/api/audit"} {
		r := httptest.NewRequest(http.MethodGet, p, nil)
		if ViewerReadOnly(r) {
			t.Fatalf("只读访客不应能读取 %s", p)
		}
	}
}

func TestTrimSessionsCapsAtLimit(t *testing.T) {
	sessMu.Lock()
	old := sessions
	sessions = map[string]session{}
	now := time.Now()
	for i := 0; i < maxSessions; i++ {
		sessions["s"+strconv.Itoa(i)] = session{
			User:     "u",
			Expire:   now.Add(time.Hour),
			LastSeen: now.Add(time.Duration(i) * time.Second),
		}
	}
	sessions["oldest"] = session{User: "u", Expire: now.Add(time.Hour), LastSeen: now.Add(-time.Hour)}
	trimSessionsLocked()
	l := len(sessions)
	_, hadOldest := sessions["oldest"]
	sessions = old
	sessMu.Unlock()
	if l != maxSessions {
		t.Fatalf("会话上限后 len=%d，应为 %d（淘汰最旧一条）", l, maxSessions)
	}
	if hadOldest {
		t.Fatal("最旧会话没有被淘汰")
	}
}
