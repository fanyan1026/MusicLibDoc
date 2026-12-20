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
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// resetAudioRelocate 保存并清空「按文件名定位」的包级索引。
// 它是跨请求缓存（5 分钟），用例之间共享会让后面的断言读到上一个用例的目录。
func resetAudioRelocate(t *testing.T) {
	t.Helper()
	audioRelocate.Lock()
	oldName, oldKey, oldAt := audioRelocate.byName, audioRelocate.dirKey, audioRelocate.at
	audioRelocate.byName, audioRelocate.dirKey, audioRelocate.at = nil, "", time.Time{}
	audioRelocate.Unlock()
	t.Cleanup(func() {
		audioRelocate.Lock()
		audioRelocate.byName, audioRelocate.dirKey, audioRelocate.at = oldName, oldKey, oldAt
		audioRelocate.Unlock()
	})
}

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
	// 子目录不是缓存产物：ClearPlayCache 只删普通文件，里面的内容必须原样保留。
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
	params, _ := body["message_params"].(core.Obj)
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
	// 目录不存在时 ClearPlayCache 返回 nil 切片，JSON 里是 null：前端按「没有失败」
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
	NewServer().handleCacheClear(hr, httptest.NewRequest(http.MethodGet, "/api/cache/clear", nil))
	if hr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("处理器自身也必须拒绝非 POST，实际 %d：%s", hr.Code, hr.Body.String())
	}
}

// 索引要认全「能播的扩展名」：扫描准入名单之外，只读格式（.m4b）与历史格式（.aac）
// 同样要能被找回，否则这些曲目一旦移动就永远播不了。
func TestBuildAudioIndexCollectsPlayableFiles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "专辑A", "龙.flac"), "fLaC")
	writeFile(t, filepath.Join(root, "专辑B", "龙.flac"), "fLaC")
	writeFile(t, filepath.Join(root, "Song.MP3"), "ID3")
	writeFile(t, filepath.Join(root, "audiobook.m4b"), "M4B")
	writeFile(t, filepath.Join(root, "old.aac"), "AAC")
	writeFile(t, filepath.Join(root, "notes.txt"), "x")
	writeFile(t, filepath.Join(root, "cover.jpg"), "x")

	// 空目录与不可解析目录都要静默跳过，不能中断整次遍历。
	idx := buildAudioIndex([]string{"", filepath.Join(root, "不存在的目录"), root})

	cases := []struct {
		key  string
		want int
	}{
		{"龙.flac", 2},
		{"song.mp3", 1},      // 扩展名大小写归一
		{"audiobook.m4b", 1}, // 不在扫描准入名单，但可读
		{"old.aac", 1},       // 历史格式仍要能找回
		{"notes.txt", 0},
		{"cover.jpg", 0},
	}
	for _, c := range cases {
		if got := len(idx[c.key]); got != c.want {
			t.Errorf("索引键 %q 应有 %d 条，实际 %d（全部键：%v）", c.key, c.want, got, keysOf(idx))
		}
	}
	// 返回的必须是逻辑目录下的完整路径，前端拿到就能直接请求。
	for _, p := range idx["song.mp3"] {
		if !strings.HasPrefix(strings.ToLower(p), strings.ToLower(root)) {
			t.Errorf("索引路径应在音乐目录下：%q", p)
		}
	}
}

func keysOf(m map[string][]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// 按文件名定位：唯一命中直接返回；多份同名用专辑目录消歧；消歧不了宁可返回空，
// 也绝不能播错歌。繁简差异要走归一。
func TestRelocateAudioPathByFileNameAndAlbumDir(t *testing.T) {
	root := t.TempDir()
	dirA := filepath.Join(root, "专辑A")
	dirB := filepath.Join(root, "专辑B")
	writeFile(t, filepath.Join(dirA, "同名.flac"), "fLaC")
	writeFile(t, filepath.Join(dirB, "同名.flac"), "fLaC")
	unique := filepath.Join(dirA, "唯一.flac")
	writeFile(t, unique, "fLaC")
	traditional := filepath.Join(dirA, "龍的傳人.flac")
	writeFile(t, traditional, "fLaC")

	resetAudioRelocate(t)
	dirs := []string{root}

	if got := relocateAudioPath("唯一.flac", "", dirs); got != unique {
		t.Errorf("唯一同名应直接命中：得到 %q，应为 %q", got, unique)
	}
	if got := relocateAudioPath("同名.flac", dirA, dirs); got != filepath.Join(dirA, "同名.flac") {
		t.Errorf("应按专辑目录选中 A 下的同名文件：得到 %q", got)
	}
	if got := relocateAudioPath("同名.flac", dirB, dirs); got != filepath.Join(dirB, "同名.flac") {
		t.Errorf("应按专辑目录选中 B 下的同名文件：得到 %q", got)
	}
	if got := relocateAudioPath("同名.flac", "", dirs); got != "" {
		t.Errorf("多份同名且无法消歧时必须返回空（宁可不播也不播错），实际 %q", got)
	}
	// 库里记的是简体名、磁盘是繁体文件名：必须归一后仍能找到。
	if got := relocateAudioPath("龙的传人.flac", "", dirs); got != traditional {
		t.Errorf("繁简归一后应命中 %q，实际 %q", traditional, got)
	}
	if got := relocateAudioPath("", "", dirs); got != "" {
		t.Errorf("空文件名应返回空，实际 %q", got)
	}
	if got := relocateAudioPath("唯一.flac", "", nil); got != "" {
		t.Errorf("没有音乐目录时应返回空，实际 %q", got)
	}
	if got := relocateAudioPath("查无此歌.flac", "", dirs); got != "" {
		t.Errorf("索引里没有的文件应返回空，实际 %q", got)
	}
}

// 索引是 5 分钟缓存：大库遍历走 SMB/NFS，不能每次 404 都全盘重扫；
// 但目录配置变了或缓存到期必须重建，否则新移动进来的文件永远找不回。
func TestAudioIndexCacheUntilTTLOrDirChange(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "a.flac")
	writeFile(t, first, "fLaC")
	resetAudioRelocate(t)
	dirs := []string{root}
	key := strings.Join(dirs, "\x00")

	ensureAudioIndex(dirs)
	if !audioIndexFresh(key) {
		t.Fatal("建完索引后应判定为新鲜")
	}
	if got := relocateAudioPath("a.flac", "", dirs); got != first {
		t.Fatalf("建索引后应能定位：实际 %q", got)
	}

	// 有效期内新增的文件不会出现在索引里——这正是「只遍历一次」的代价，
	// 换来的是大库上不再每次 404 都全盘重扫。
	second := filepath.Join(root, "b.flac")
	writeFile(t, second, "fLaC")
	if got := relocateAudioPath("b.flac", "", dirs); got != "" {
		t.Fatalf("索引有效期内不该重新遍历磁盘，实际找到 %q", got)
	}

	// 到期后重建，新文件必须能被找回。
	audioRelocate.Lock()
	audioRelocate.at = time.Now().Add(-audioRelocateIndexTTL - time.Second)
	audioRelocate.Unlock()
	if audioIndexFresh(key) {
		t.Fatal("超过 TTL 后不该再判定为新鲜")
	}
	if got := relocateAudioPath("b.flac", "", dirs); got != second {
		t.Fatalf("重建索引后应定位到新文件：实际 %q，应为 %q", got, second)
	}

	// 音乐目录变了（用户改配置）必须立刻重建，不能把旧目录的索引当新目录的。
	other := t.TempDir()
	ensureAudioIndex([]string{other})
	if audioIndexFresh(key) {
		t.Fatal("目录键变了，旧索引不该再判定为新鲜")
	}
	if !audioIndexFresh(strings.Join([]string{other}, "\x00")) {
		t.Fatal("新目录应有一份新索引")
	}
}

// 端到端自愈：库里 path 失效（文件被移动/改名），点播放仍应按文件名找到并播出。
// 这条链路以前完全没测过，断了就是用户侧「明明文件在，却说路径已失效」。
func TestAudioSelfHealByFileName(t *testing.T) {
	httpapiEnv(t)
	stubLibrary(t)
	root := t.TempDir()
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []interface{}{root}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}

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
	rec := core.Obj{
		"id": scan.TrackID(stalePath), "name": "歌曲.wav", "title": "歌曲",
		"path": stalePath, "album_dir": albumDir, "album_id": "alb-selfheal",
	}
	if err := jobs.SaveTrackBatch([]core.Obj{rec}, nil); err != nil {
		t.Fatalf("造曲库失败：%v", err)
	}
	// 内存曲库跨用例共享，用完删掉，别把临时路径留给后面的用例。
	t.Cleanup(func() {
		_ = store.UpdateTracksChange(func(_ core.Obj, ch *store.Change) { ch.DelTrack(core.Str(rec["id"])) })
	})
	resetAudioRelocate(t)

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
