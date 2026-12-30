package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestTrackForViewerStripsAbsolutePaths(t *testing.T) {
	in := map[string]any{
		"title":               "song",
		"path":                "/music/song.flac",
		"lrc_path":            "/music/song.lrc",
		"album_dir":           "/music/album",
		"cover_embedded_path": "/cache/cover.jpg",
	}
	out := app.TrackForViewer(codec.TrackFromObj(in))
	if out.Path != "" || out.LrcPath != "" || out.AlbumDir != "" || out.CoverEmbeddedPath != "" {
		t.Fatalf("访客投影仍包含敏感字段：%+v", out)
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"path", "lrc_path", "album_dir", "cover_embedded_path"} {
		if strings.Contains(string(b), `"`+k+`"`) {
			t.Fatalf("访客投影 JSON 仍包含 %s：%s", k, b)
		}
	}
	if out.Title != "song" {
		t.Fatalf("访客投影丢失标题：%+v", out)
	}
	if in["path"] != "/music/song.flac" {
		t.Fatal("访客投影不应修改原记录")
	}
}

func withLibraryView(t *testing.T, lib map[string]any) {
	t.Helper()
	old := store.LibraryBuilder
	store.LibraryBuilder = func() store.LibraryPayload { return store.LibraryPayload(lib) }
	store.LibraryCache().Reset()
	t.Cleanup(func() {
		store.LibraryBuilder = old
		store.LibraryCache().Reset()
	})
}

func TestLibraryForViewerStripsAlbumPaths(t *testing.T) {
	album := map[string]any{"id": "a1", "name": "专辑", "dir": "/music/a1", "path": "/music/a1"}
	lib := map[string]any{
		"albums": []map[string]any{album},
		"artists": []map[string]any{{
			"id": "ar1", "name": "歌手",
			"albums": []map[string]any{album},
		}},
		"orphans": []interface{}{map[string]any{"name": "x.flac", "path": "/music/x.flac"}},
	}
	withLibraryView(t, lib)
	out := app.New().LibrarySnapshot(true, false)
	if len(out.Albums) != 1 || len(out.Artists) != 1 || len(out.Artists[0].Albums) != 1 || len(out.Orphans) != 1 {
		t.Fatalf("投影后条目数不对：%+v", out)
	}
	checkNoPath := func(label string, a app.AlbumView) {
		if a.Dir != "" || a.Path != "" {
			t.Fatalf("%s 仍包含 dir/path：%+v", label, a)
		}
	}
	checkNoPath("albums[0]", out.Albums[0])
	checkNoPath("artists[0].albums[0]", out.Artists[0].Albums[0])
	if out.Orphans[0].Path != "" {
		t.Fatalf("orphans[0] 仍包含 path：%+v", out.Orphans[0])
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `/music`) {
		t.Fatalf("访客投影 JSON 仍泄漏目录：%s", b)
	}
	if _, ok := lib["albums"].([]map[string]any)[0]["dir"]; !ok {
		t.Fatal("访客投影不应修改原曲库缓存")
	}
}

func TestConfigForViewerStripsMusicDirs(t *testing.T) {
	cfg := map[string]any{"music_dirs": []interface{}{"/vol2/音乐", "/vol1/备份"}, "username": "admin"}
	out := configForViewer(cfg)
	if _, ok := out["music_dirs"].([]interface{}); !ok || len(out["music_dirs"].([]interface{})) != 0 {
		t.Fatalf("访客配置仍下发音乐目录：%v", out["music_dirs"])
	}
	if out["music_dirs_redacted"] != 2 {
		t.Fatalf("访客配置缺少音乐目录数量：%v", out["music_dirs_redacted"])
	}
}

func TestConfigForViewerStripsProxy(t *testing.T) {
	cfg := map[string]any{
		"net":        map[string]any{"proxy": "http://user:pass@10.0.0.5:3128", "prefer_ipv4": true},
		"music_dirs": []interface{}{"/vol2/音乐"},
	}
	out := configForViewer(cfg)
	n, ok := out["net"].(map[string]any)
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
	if orig, ok := cfg["net"].(map[string]any); !ok || core.Str(orig["proxy"]) == "" {
		t.Fatal("不应修改原配置对象")
	}
}

func TestAlbumDirInside(t *testing.T) {
	sep := string(filepath.Separator)
	dir := filepath.Join(string(sep), "music", "Taylor Swift")
	cases := []struct {
		ad   string
		want bool
	}{
		// 目录自身
		{dir, true},
		// 子目录
		{filepath.Join(dir, "2021 - Red"), true},
		// 更深层
		{filepath.Join(dir, "CD1"), true},
		// 前缀同名但不是子目录
		{filepath.Join(string(sep), "music", "Taylor Swift 2"), false},
		// 父目录
		{filepath.Join(string(sep), "music"), false},
		// 无关
		{filepath.Join(string(sep), "other", "x"), false},
	}
	for _, c := range cases {
		if got := albumDirInside(c.ad, dir); got != c.want {
			t.Fatalf("albumDirInside(%q, %q)=%v，期望 %v", c.ad, dir, got, c.want)
		}
	}
}

func TestTracksTagsEditIsPostOnly(t *testing.T) {
	if !postOnlyAPIs["/api/tracks/tags/edit"] {
		t.Fatal("/api/tracks/tags/edit 必须限制为 POST，避免 GET 触发批量写标签")
	}
}

func TestSelectTagEditTargetsRespectsSelectedIDsAndDirBoundary(t *testing.T) {
	sep := string(filepath.Separator)
	dir := filepath.Join(string(sep), "music", "albumA")
	all := []model.Track{
		{ID: "t1", AlbumDir: dir},                                             // 目录内，选中
		{ID: "t2", AlbumDir: filepath.Join(dir, "CD1")},                       // 子目录，选中
		{ID: "t3", AlbumDir: filepath.Join(string(sep), "music", "albumB")},   // 其它目录，即使 id 被伪造也不能写
		{ID: "t4", AlbumDir: filepath.Join(string(sep), "music", "albumA-2")}, // 前缀同名，边界外
		{ID: "t5", AlbumDir: ""},                                              // 无目录
	}
	idSet := map[string]bool{"t1": true, "t2": true, "t3": true, "t5": true} // t3 伪造混入
	got := selectTagEditTargets(all, dir, idSet)
	if len(got) != 2 {
		t.Fatalf("勾选过滤后应有 2 首（t1/t2），实际 %d 首：%v", len(got), got)
	}
	for _, rec := range got {
		if rec.ID != "t1" && rec.ID != "t2" {
			t.Fatalf("越界曲目 %s 不应入选", rec.ID)
		}
	}
	// 不传 ids：整目录（含子目录），仍受边界约束。
	allDir := selectTagEditTargets(all, dir, nil)
	if len(allDir) != 2 {
		t.Fatalf("无 ids 应按整目录取 2 首，实际 %d 首", len(allDir))
	}
	// 只勾目录外的曲目：结果为空，后端应返回 404 而不是写盘。
	none := selectTagEditTargets(all, dir, map[string]bool{"t3": true, "t4": true})
	if len(none) != 0 {
		t.Fatalf("只勾边界外曲目应无命中，实际 %d 首", len(none))
	}
}

func TestAlbumMetaEditIsPostOnly(t *testing.T) {
	if !postOnlyAPIs["/api/album/meta/edit"] {
		t.Fatal("/api/album/meta/edit 必须限制为 POST，避免 GET 触发写标签")
	}
	if !postOnlyAPIs["/api/job/retry"] {
		t.Fatal("失败重试必须限制为 POST")
	}
	// unmatch 会删曲库里的专辑映射（DeleteAlbumMeta），虽当前 GET 无 body 会
	// 在缺 album_id 处 400，但必须纳入强制 POST，避免日后支持 query 参数后
	// 变成顶层导航可触发的 CSRF 写操作。前端本就用 POST，不受影响。
	if !postOnlyAPIs["/api/album/unmatch"] {
		t.Fatal("/api/album/unmatch 必须限制为 POST，避免 GET 触发删除专辑映射")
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

// album_dir 为空的老曲目用 path 父目录兜底归属目录——与前端 buildDirTree /
// tracksInDir 同一套规则；否则树里可见、批量写标签永远选不中。
func TestSelectTagEditTargetsFallsBackToPathParent(t *testing.T) {
	sep := string(filepath.Separator)
	dir := filepath.Join(string(sep), "music", "albumA")
	all := []model.Track{
		// 无 album_dir，path 兜底命中
		{ID: "t1", Path: filepath.Join(dir, "01 song.flac")},
		// 正常命中
		{ID: "t2", AlbumDir: dir},
		// 兜底后在别的目录
		{ID: "t3", Path: filepath.Join(string(sep), "music", "albumB", "x.mp3")},
		// 两处都没有，跳过
		{ID: "t4"},
	}
	got := selectTagEditTargets(all, dir, nil)
	ids := map[string]bool{}
	for _, rec := range got {
		ids[rec.ID] = true
	}
	if !ids["t1"] || !ids["t2"] || ids["t3"] || ids["t4"] {
		t.Fatalf("path 兜底选择结果不符，期望 t1/t2 命中，实际 %v", ids)
	}
}

// 整理的目标目录与收件箱也是 NAS 绝对路径，访客配置里必须抹掉，只留是否已配置。
func TestConfigForViewerStripsOrganizePaths(t *testing.T) {
	cfg := map[string]any{
		"music_dirs": []interface{}{"/vol1/music"},
		"lrclib":     map[string]any{"contact": "owner@example.com", "app_id": "MusicLibDoc"},
		"organize": map[string]any{
			"root":        "/vol1/organized",
			"inbox":       "/vol1/inbox",
			"ffmpeg_path": "/usr/local/bin/ffmpeg",
		},
	}
	out := configForViewer(cfg)
	o, ok := out["organize"].(map[string]any)
	if !ok {
		t.Fatalf("organize 段应保留：%v", out)
	}
	if core.Str(o["root"]) != "" || core.Str(o["inbox"]) != "" || core.Str(o["ffmpeg_path"]) != "" {
		t.Fatalf("访客不该看到整理目录或 ffmpeg 绝对路径：%v", o)
	}
	if o["root_set"] != true || o["inbox_set"] != true || o["ffmpeg_path_set"] != true {
		t.Fatalf("应同时告诉前端「已配置」：%v", o)
	}
	lr, ok := out["lrclib"].(map[string]any)
	if !ok {
		t.Fatalf("lrclib 段应保留：%v", out)
	}
	if _, has := lr["contact"]; has {
		t.Fatalf("访客不该看到 LRCLIB 联系邮箱：%v", lr)
	}
	if core.Str(lr["app_id"]) != "MusicLibDoc" {
		t.Fatalf("非敏感 app_id 应保留：%v", lr)
	}
	// 原配置不能被就地改掉（ConfigForViewer 返回的是副本）
	if core.Str(cfg["organize"].(map[string]any)["root"]) != "/vol1/organized" ||
		core.Str(cfg["organize"].(map[string]any)["ffmpeg_path"]) != "/usr/local/bin/ffmpeg" {
		t.Fatal("不得修改传入配置的 organize")
	}
	if core.Str(cfg["lrclib"].(map[string]any)["contact"]) != "owner@example.com" {
		t.Fatal("不得修改传入配置的 lrclib")
	}
}

func TestConfigForViewerStripsExcludeAndSymlinkPaths(t *testing.T) {
	cfg := map[string]any{
		"exclude_dirs":         []interface{}{"@eaDir", "/vol1/private"},
		"allowed_symlink_dirs": []interface{}{"/vol1/link"},
		"organize":             map[string]any{"root": "/vol1/org", "ffprobe_path": "/usr/bin/ffprobe"},
	}
	out := configForViewer(cfg)
	if arr, ok := out["exclude_dirs"].([]interface{}); !ok || len(arr) != 0 {
		t.Fatalf("访客配置不应下发排除目录：%v", out["exclude_dirs"])
	}
	if arr, ok := out["allowed_symlink_dirs"].([]interface{}); !ok || len(arr) != 0 {
		t.Fatalf("访客配置不应下发软链目录：%v", out["allowed_symlink_dirs"])
	}
	o, ok := out["organize"].(map[string]any)
	if !ok || core.Str(o["ffprobe_path"]) != "" || o["ffprobe_path_set"] != true {
		t.Fatalf("访客配置应清空 ffprobe 路径并保留已配置标记：%v", out["organize"])
	}
	if orig, ok := cfg["exclude_dirs"].([]interface{}); !ok || len(orig) != 2 {
		t.Fatal("不得修改原配置对象")
	}
}

func TestRequireGetOnlyRejectsWriteMethods(t *testing.T) {
	rec := httptest.NewRecorder()
	if requireGetOnly(rec, httptest.NewRequest(http.MethodPost, "/api/logs", nil)) {
		t.Fatal("POST 不应通过只读方法守卫")
	}
	if rec.Code != http.StatusMethodNotAllowed || !strings.Contains(rec.Body.String(), "method_get_only") {
		t.Fatalf("应返回 405 method_get_only：%d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	if !requireGetOnly(rec, httptest.NewRequest(http.MethodGet, "/api/logs", nil)) {
		t.Fatal("GET 应通过只读方法守卫")
	}
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("GET 守卫不应写响应：%d %s", rec.Code, rec.Body.String())
	}
}
