package main

// 本轮审查修复的回归测试：通知开关、封面缓存口径、任务取消上下文、
// 路径锁回收、歌词签名健壮性、曲库缓存空注入兜底。

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/albumdetail"
	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/notify"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/tracksig"
)

// 失败任务不能因为「下载完成通知」没勾就被吞掉：on_error 必须独立放行。
func TestNotifyGateErrorBeatsDownloadSwitch(t *testing.T) {
	n := notify.ConfigFromSnapshot(store.ConfigFromObj(map[string]any{"notify": map[string]any{"on_error": true, "on_download": false, "on_auto": false}})).Notify
	if !notify.NotifyGate(n, "error", "download", notify.JobSummary{}) {
		t.Fatal("下载任务失败且开启 on_error 时必须发通知")
	}
	if !notify.NotifyGate(n, "error", "auto", notify.JobSummary{}) {
		t.Fatal("自动任务失败且开启 on_error 时必须发通知")
	}
	off := notify.ConfigFromSnapshot(store.ConfigFromObj(map[string]any{"notify": map[string]any{"on_download": false}})).Notify
	if notify.NotifyGate(off, "error", "download", notify.JobSummary{}) {
		t.Fatal("未开启 on_error 的失败任务不应发通知")
	}
}

// 只做了专辑匹配、没下载歌词，也算一次有效结果，不该被当成「无事可做」。
func TestNotifyGateAlbumResolvedCounts(t *testing.T) {
	n := notify.ConfigFromSnapshot(store.ConfigFromObj(map[string]any{"notify": map[string]any{"on_download": true}})).Notify
	if !notify.NotifyGate(n, "done", "download", notify.JobSummary{AlbumResolved: 3}) {
		t.Fatal("仅专辑匹配成功也应发通知")
	}
	if notify.NotifyGate(n, "done", "download", notify.JobSummary{}) {
		t.Fatal("没有任何结果时不应发通知")
	}
	if notify.NotifyGate(n, "done", "download", notify.JobSummary{DryRun: true, Downloaded: 5}) {
		t.Fatal("预检任务不应发通知")
	}
}

// 专辑页(top=true)与单曲页(top=false)不能用同一条封面缓存。
func TestCoverCacheSeparatesTop(t *testing.T) {
	scan.CoverClear()
	defer scan.CoverClear()
	dir := filepath.Join(t.TempDir(), "album")
	scan.CoverStore(dir, "/x/any-image.jpg", true)
	scan.CoverStore(dir, "/x/front.jpg", false)
	if p, ok := scan.CoverCached(dir, true); !ok || p != "/x/any-image.jpg" {
		t.Fatalf("top=true 缓存 = %q, ok=%v", p, ok)
	}
	if p, ok := scan.CoverCached(dir, false); !ok || p != "/x/front.jpg" {
		t.Fatalf("top=false 缓存 = %q, ok=%v", p, ok)
	}
}

// 取消任务要立刻关闭 context，才能中断在途的歌词源 HTTP 请求。
func TestJobContextCancelled(t *testing.T) {
	j := jobs.Default.NewJob("回归测试", "scan")
	ctx := j.Context()
	if ctx == nil {
		t.Fatal("任务上下文为空")
	}
	if !j.RequestCancel() {
		t.Fatal("取消失败")
	}
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("取消任务后 context 未关闭，在途 HTTP 请求无法中断")
	}
}

// postJSONCtx 在发起请求前就检查 ctx，取消后不应再发任何网络请求。
func TestPostJSONCtxHonoursCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := provider.PostJSONCtx(ctx, testRuntime(nil), "http://127.0.0.1:1/nope", []byte("{}"), nil, "")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消的 ctx 应返回 context.Canceled，实际 %v", err)
	}
}

// 路径锁条目在最后一个使用者释放后必须删除，否则长跑服务内存会无限增长。
func TestPathLockReleasesEntry(t *testing.T) {
	p := filepath.Join(t.TempDir(), "song.flac")
	unlock := store.LockPath(p)
	if !store.PathLockHeld(p) {
		unlock()
		t.Fatal("持锁期间条目应存在")
	}
	unlock()
	if store.PathLockHeld(p) {
		t.Fatal("最后一个使用者释放后条目应被删除")
	}
}

// 同一文件的不同写法必须归一到同一把锁，否则并发写入会互相覆盖。
func TestNormalizeLockKeyStable(t *testing.T) {
	p := filepath.Join(t.TempDir(), "Song.FLAC")
	a := store.NormalizeLockKey(p)
	b := store.NormalizeLockKey(strings.ToLower(p))
	c := store.NormalizeLockKey(p + string(filepath.Separator) + ".." + string(filepath.Separator) + filepath.Base(p))
	if a != c {
		t.Fatalf("带 .. 的等价路径应归一到同一锁键：%q vs %q", a, c)
	}
	if runtime.GOOS == "windows" && a != b {
		t.Fatalf("Windows 下大小写不同应归一到同一锁键：%q vs %q", a, b)
	}
}

// ReadFile 与 Stat 之间文件消失不能 panic；mtime 用 0 兜底即可。
func TestLrcSigArrNoPanic(t *testing.T) {
	if got := scan.LrcSigArr(""); len(got) != 3 {
		t.Fatalf("空路径签名 = %v", got)
	}
	f := filepath.Join(t.TempDir(), "a.lrc")
	if err := os.WriteFile(f, []byte("[00:00.00]hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := scan.LrcSigArr(f)
	if len(got) != 3 || core.Str(got[2]) == "" {
		t.Fatalf("正常歌词签名 = %v", got)
	}
}

func TestLrcSigArrCachedReusesOnlyUnchangedFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), "a.lrc")
	if err := os.WriteFile(f, []byte("[00:00.00]aa\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	first := scan.LrcSigArr(f)
	st, err := os.Stat(f)
	if err != nil {
		t.Fatal(err)
	}
	old := codec.TrackFromObj(map[string]any{"lrc_path": f, "sig": []interface{}{[]interface{}{0, 0}, first, scan.RulesVer}})

	// 同大小、同 mtime 时即使内容被替换也应复用旧 MD5，证明没有再次读取正文。
	if err := os.WriteFile(f, []byte("[00:00.00]bb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(f, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	if got := scan.LrcSigArrCached(f, old); !tracksig.SameSig(got, first) {
		t.Fatalf("文件属性未变时应复用旧签名，got=%v want=%v", got, first)
	}
	wrongPath := codec.TrackFromObj(map[string]any{"lrc_path": filepath.Join(filepath.Dir(f), "other.lrc"), "sig": old.Sig})
	if got := scan.LrcSigArrCached(f, wrongPath); tracksig.SameSig(got, first) {
		t.Fatal("歌词路径变化时不能复用旧签名")
	}

	changedTime := st.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(f, changedTime, changedTime); err != nil {
		t.Fatal(err)
	}
	if got := scan.LrcSigArrCached(f, old); tracksig.SameSig(got, first) {
		t.Fatal("mtime 变化后应重新读取歌词并计算签名")
	}
}

// 装配层还没注入 LibraryBuilder 时不能 panic。
func TestLibraryCacheNilBuilder(t *testing.T) {
	old := store.LibraryCache().SetLibraryBuilder(nil)
	defer func() { store.LibraryCache().SetLibraryBuilder(old) }()
	c := &store.LibraryCacheT{}
	if got := c.Get(); got == nil {
		t.Fatal("未注入 builder 时应返回空视图，而不是 panic")
	}
}

// 只写字段语义：留空 = 保留，填新值 = 覆盖，clear = 显式清除。
func TestSanitizeConfigPatchCookieWriteOnly(t *testing.T) {
	if p := store.SanitizeConfigPatch(map[string]any{"cookies": map[string]any{"netease": "", "qq": ""}}); p["cookies"] != nil {
		t.Fatalf("空 Cookie 不应进入补丁: %v", p["cookies"])
	}
	p := store.SanitizeConfigPatch(map[string]any{"cookies": map[string]any{"netease": "NEW", "qq": ""}})
	c, _ := p["cookies"].(map[string]any)
	if c["netease"] != "NEW" {
		t.Fatalf("新值未进入补丁: %v", c)
	}
	if _, ok := c["qq"]; ok {
		t.Fatal("空值不应进入补丁")
	}
	p = store.SanitizeConfigPatch(map[string]any{"cookies": map[string]any{"clear": []interface{}{"netease"}}})
	c, _ = p["cookies"].(map[string]any)
	if s, _ := c["netease"].(string); s != "" {
		t.Fatalf("clear 应写入空串，实际 %q", s)
	}
}

// 重新打开设置再保存（输入框为空）不能把已保存的 Cookie 抹掉。
func TestEmptyCookiePatchKeepsSavedValue(t *testing.T) {
	cfg := map[string]any{"cookies": map[string]any{"netease": "OLD", "qq": "QQOLD"}}
	patch := store.SanitizeConfigPatch(map[string]any{"music_dirs": []interface{}{}, "cookies": map[string]any{"netease": "", "qq": ""}})
	store.MergeObj(cfg, patch)
	c, _ := cfg["cookies"].(map[string]any)
	if c["netease"] != "OLD" || c["qq"] != "QQOLD" {
		t.Fatalf("空值保存把旧 Cookie 清掉了: %v", c)
	}
}

// clear 必须真的清掉指定平台，且不影响另一个平台。
func TestClearCookiePatchRemovesSavedValue(t *testing.T) {
	cfg := map[string]any{"cookies": map[string]any{"netease": "OLD", "qq": "QQOLD"}}
	patch := store.SanitizeConfigPatch(map[string]any{"cookies": map[string]any{"clear": []interface{}{"netease"}}})
	store.MergeObj(cfg, patch)
	c, _ := cfg["cookies"].(map[string]any)
	if c["netease"] != "" || c["qq"] != "QQOLD" {
		t.Fatalf("clear 结果 = %v", c)
	}
}

// NAS 挂载/存储池离线时，已保存的音乐目录即使当前 stat 不到也必须保留，
// 否则用户改一个通知设置就会把离线目录从 config.json 里静默删掉。
func TestSanitizeConfigPatchKeepsOfflineMusicDir(t *testing.T) {
	offline := filepath.Join(t.TempDir(), "offline-mount")
	p := store.SanitizeConfigPatch(map[string]any{"music_dirs": []interface{}{offline}})
	dirs, ok := p["music_dirs"].([]interface{})
	if !ok || len(dirs) != 1 || core.Str(dirs[0]) != filepath.Clean(offline) {
		t.Fatalf("离线目录应被保留，实际 %v", p["music_dirs"])
	}
	// 语法本身非法的路径仍要拒绝，不能因为不做 Stat 就放行。
	p = store.SanitizeConfigPatch(map[string]any{"music_dirs": []interface{}{"relative/path", ""}})
	dirs, _ = p["music_dirs"].([]interface{})
	if len(dirs) != 0 {
		t.Fatalf("相对路径 / 空串不应进入补丁：%v", dirs)
	}
}

func TestProviderRejectsOversizedResponses(t *testing.T) {
	payload := bytes.Repeat([]byte{'x'}, provider.CoverEmbedMax+1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	tests := []struct {
		name string
		call func() ([]byte, error)
	}{
		{name: "GET", call: func() ([]byte, error) {
			return provider.HttpGetCtx(context.Background(), testRuntime(nil), srv.URL+"/get", nil, "")
		}},
		{name: "POST", call: func() ([]byte, error) {
			return provider.PostJSONCtx(context.Background(), testRuntime(nil), srv.URL+"/post", []byte("{}"), nil, "")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, err := tt.call()
			if err == nil || body != nil {
				t.Fatalf("超过 %d 字节必须返回错误，body=%d err=%v", provider.CoverEmbedMax, len(body), err)
			}
		})
	}
}

func TestCancelledAlbumRequestsDoNotCacheFailures(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cfg := testRuntime(nil).WithContext(ctx)
	cancel()
	if !errors.Is(provider.ContextErr(cfg), context.Canceled) {
		t.Fatalf("ContextErr 未返回取消错误：%v", provider.ContextErr(cfg))
	}

	artist := "Cancelled Album Cache Regression"
	const limit = 7
	searchKey := fmt.Sprintf("%s\x00%s\x00%s\x00%d", provider.LabelNetease, artist, "", limit)
	const detailID = "cancelled-detail-cache-regression"
	const cachedID = "cancelled-detail-cached-regression"
	cachedKey := provider.SourceByAny("网易云").Name + "\x00" + cachedID
	defer func() {
		albummeta.AlbumSearchCacheMu.Lock()
		delete(albummeta.AlbumSearchCache, searchKey)
		albummeta.AlbumSearchCacheMu.Unlock()
		albumdetail.AlbumDetailCacheMu.Lock()
		delete(albumdetail.AlbumDetailCache, cachedKey)
		albumdetail.AlbumDetailCacheMu.Unlock()
	}()

	if got := albummeta.AlbumSearch(cfg, artist, "", limit); len(got) != 0 {
		t.Fatalf("取消后的搜索应无结果：%v", got)
	}
	albummeta.AlbumSearchCacheMu.Lock()
	_, cached := albummeta.AlbumSearchCache[searchKey]
	albummeta.AlbumSearchCacheMu.Unlock()
	if cached {
		t.Fatal("取消导致的空搜索结果不应写入负缓存")
	}

	if got := albumdetail.AlbumDetailNetease(cfg, detailID); got != nil {
		t.Fatalf("取消后的详情应为 nil：%+v", got)
	}
	albumdetail.AlbumDetailCacheMu.Lock()
	_, cached = albumdetail.AlbumDetailCache[provider.SourceByAny("网易云").Name+"\x00"+detailID]
	albumdetail.AlbumDetailCacheMu.Unlock()
	if cached {
		t.Fatal("取消导致的详情失败不应写入 albumdetail.AlbumDetailCache")
	}
	albumdetail.AlbumDetailCacheMu.Lock()
	delete(albumdetail.AlbumDetailCache, provider.SourceByAny("网易云").Name+"\x00"+detailID)
	albumdetail.AlbumDetailCacheMu.Unlock()

	if got := albumdetail.DetailCached(cfg, "网易云", cachedID); got != nil {
		t.Fatalf("取消后的统一详情缓存应返回 nil：%+v", got)
	}
	albumdetail.AlbumDetailCacheMu.Lock()
	_, cached = albumdetail.AlbumDetailCache[cachedKey]
	albumdetail.AlbumDetailCacheMu.Unlock()
	if cached {
		t.Fatal("取消导致的详情失败不应写入 albumdetail.AlbumDetailCache")
	}
}
