package httpapi

// 试听缓存清理与「库内路径失效后按文件名自愈」的回归测试。
//
// handleCacheClear / ensureAudioIndex / audioIndexFresh / buildAudioIndex /
// relocateAudioPath 此前整段 0%：它们一个会真删磁盘文件，四个决定「文件被移动
// 后还能不能点播放」。判错的代价分别是「误删用户数据」和「明明在库里的歌放不出来」，
// 都属于测不出来就等着用户在 NAS 上发现的那类路径。
//
// 唯一没有构造的是 handleCacheClear 的「有文件删不掉」分支：它只在真实删除失败时
// 触发，而测试里造不出这种状态——Windows 上 os.Remove 会先清只读属性再重试，
// Linux 上以 root 跑测试时目录权限也拦不住 unlink。这里守的是「删什么」，比文案分支重要。

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// jsonListLen 取 JSON 数组响应的长度，不是数组时返回 -1（便于断言「字段类型也对」）。
func jsonListLen(v interface{}) int {
	if l, ok := v.([]interface{}); ok {
		return len(l)
	}
	return -1
}

// 清理试听缓存只动 data/playcache 里的普通文件：曲库、备份、缓存子目录都必须留下。
// 这个接口是「一按就删盘」，多删一个层级就是丢用户数据。
func TestCacheClearHandlerRemovesOnlyPlayCache(t *testing.T) {
	cacheDir := initPlayCacheTest(t)
	writeFile(t, filepath.Join(cacheDir, "a.nopic.flac"), strings.Repeat("a", 100))
	writeFile(t, filepath.Join(cacheDir, "b.mp3"), strings.Repeat("b", 50))
	// 子目录不是缓存产物：playCache.Clear 只删普通文件，里面的内容必须原样保留。
	writeFile(t, filepath.Join(cacheDir, "sub", "keep.mp3"), "keep")
	// 与 playcache 同级的数据目录里放着曲库/备份，误删等于丢库。
	keepOutside := filepath.Join(store.DataDir(), "tracks.json.keep")
	writeFile(t, keepOutside, "{}")

	rec := serveAdmin(t, http.MethodPost, "/api/cache/clear", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("清理缓存应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if !core.Truthy(body["ok"]) {
		t.Fatalf("成功响应应 ok=true：%v", body)
	}
	if got := core.NumOr(body["files"], -1); got != 2 {
		t.Fatalf("应清理 2 个缓存文件，实际 %v", body["files"])
	}
	if got := core.NumOr(body["bytes"], -1); got != 150 {
		t.Fatalf("释放字节数应为 150，实际 %v", body["bytes"])
	}
	if n := jsonListLen(body["failed"]); n != 0 {
		t.Fatalf("不该有删除失败项：%v", body["failed"])
	}
	if code := core.Str(body["message_code"]); code != "play_cache_clear_done" {
		t.Fatalf("message_code 应为 play_cache_clear_done，实际 %q", code)
	}
	// 正文要给前端可直接显示的中文，不能只回数字。
	if msg := core.Str(body["message"]); !strings.Contains(msg, "150 B") {
		t.Fatalf("正文应带人性化容量：%q", msg)
	}
	params, _ := body["message_params"].(map[string]any)
	if params == nil || core.NumOr(params["failed"], -1) != 0 {
		t.Fatalf("message_params 应带 failed=0：%v", body["message_params"])
	}

	for _, name := range []string{"a.nopic.flac", "b.mp3"} {
		if _, err := os.Stat(filepath.Join(cacheDir, name)); !os.IsNotExist(err) {
			t.Errorf("缓存文件 %s 应被删除，err=%v", name, err)
		}
	}
	for _, p := range []string{filepath.Join(cacheDir, "sub", "keep.mp3"), keepOutside} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("不该删除 %s：%v", p, err)
		}
	}
}

// 缓存目录还不存在（从没试听过）时是正常空状态，不是失败。
func TestCacheClearHandlerWithoutCacheDir(t *testing.T) {
	httpapiEnv(t)
	rec := serveAdmin(t, http.MethodPost, "/api/cache/clear", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("空缓存应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if got := core.NumOr(body["files"], -1); got != 0 {
		t.Fatalf("空缓存应回 files=0，实际 %v", body["files"])
	}
	// 目录不存在时 playCache.Clear 返回 nil 切片，JSON 里是 null：前端按「没有失败」
	// 处理即可，这里只要求不是失败列表。
	if n := jsonListLen(body["failed"]); n > 0 {
		t.Fatalf("空缓存不该有失败项：%v", body["failed"])
	}
	if code := core.Str(body["message_code"]); code != "play_cache_clear_done" {
		t.Fatalf("空缓存应回成功码，实际 %q", code)
	}
}

// 写接口双保险：路由层的 postOnlyAPIs 与处理器自身的 Method 检查都要拦住非 POST。
// 后者只有直接调用处理器才走得到（中间件先返回了），因此在这里单测。
func TestCacheClearRejectsNonPost(t *testing.T) {
	httpapiEnv(t)

	rec := serveAdmin(t, http.MethodGet, "/api/cache/clear", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET 应 405，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "method_post_only" {
		t.Fatalf("GET 的 code 应为 method_post_only，实际 %q", code)
	}
	if allow := rec.Header().Get("Allow"); allow != "POST" {
		t.Errorf("405 必须声明 Allow: POST，实际 %q", allow)
	}

	hr := httptest.NewRecorder()
	httpkit.Handle(NewServer().cacheClear)(hr, httptest.NewRequest(http.MethodGet, "/api/cache/clear", nil))
	if hr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("处理器自身也必须拒绝非 POST，实际 %d：%s", hr.Code, hr.Body.String())
	}
}

// 端到端自愈：库里 path 失效（文件被移动/改名），点播放仍应按文件名找到并播出；
// 这条链路断了就是用户侧「明明文件在，却说路径已失效」。
func TestAudioSelfHealByFileName(t *testing.T) {
	httpapiEnv(t)
	stubLibrary(t)
	root := t.TempDir()
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []interface{}{root}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}
	waitDirCheckIdle(t)

	albumDir := filepath.Join(root, "专辑A")
	realPath := filepath.Join(albumDir, "歌曲.wav")
	if err := os.MkdirAll(albumDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wav := minimalWAVBytes()
	if err := os.WriteFile(realPath, wav, 0o644); err != nil {
		t.Fatal(err)
	}
	// 曲库里的旧路径已不存在，但文件名与专辑目录仍在。
	stalePath := filepath.Join(root, "旧目录", "歌曲.wav")
	rec := map[string]any{
		"id": scan.TrackID(stalePath), "name": "歌曲.wav", "title": "歌曲",
		"path": stalePath, "album_dir": albumDir, "album_id": "alb-selfheal",
	}
	if err := saveHTTPTestTracks([]map[string]any{rec}, nil); err != nil {
		t.Fatalf("造曲库失败：%v", err)
	}
	// 内存曲库跨用例共享，用完删掉，别把临时路径留给后面的用例。
	t.Cleanup(func() {
		_ = store.UpdateTracksChange(func(_ map[string]model.Track, ch *store.Change) { ch.DelTrack(core.Str(rec["id"])) })
	})
	library.DefaultRelocator.Reset()

	got := serveAdmin(t, http.MethodGet, "/api/audio?track="+core.Str(rec["id"]), "")
	if got.Code != http.StatusOK {
		t.Fatalf("自愈后应正常播出，实际 %d：%s", got.Code, got.Body.String())
	}
	if ct := got.Header().Get("Content-Type"); ct != "audio/wav" {
		t.Fatalf("Content-Type 应为 audio/wav，实际 %q", ct)
	}
	if got.Body.Len() != len(wav) {
		t.Fatalf("应完整返回重定位后的文件：%d vs %d", got.Body.Len(), len(wav))
	}
}
