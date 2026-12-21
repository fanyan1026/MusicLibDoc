package httpapi

// 手动清理封面缓存（/api/cover/gc）与它的轻量状态接口（/api/cover/gc/status）。
//
// 这两个入口此前整段 0%。/api/cover/gc 是「点一下就真删磁盘」的破坏性操作，
// 而它要防的三件事都在边界上：还在被曲库引用的封面不能删（删了曲库指向 404）、
// 刚写入还没进曲库的新封面不能删（写标签与落库之间有窗口）、任务进行中不能动
// （扫描已落盘未落库时会被当成无引用）。状态接口则决定设置页按钮什么时候可点。
//
// 没有构造的是「曲库损坏时跳过清理」分支：它要靠 store 内部的 dbCorrupt 标志，
// 在共享内存曲库的包内测试里翻转它，会连带影响同包其它用例的写库行为
// （store.ResetDBForTest 还会把 dataVersion 归零，与 sortedTrackKeys 的缓存键撞车）。

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// coverGCEnv 造一份隔离的封面缓存目录（TRIM_PKGVAR 每用例独立），返回 obj/ 与根目录。
func coverGCEnv(t *testing.T) (objDir, rootDir string) {
	t.Helper()
	httpapiEnv(t)
	stubLibrary(t)
	objDir, rootDir = media.CoverStoreDir(), media.CoverRoot()
	for _, d := range []string{objDir, rootDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("建封面缓存目录失败：%v", err)
		}
	}
	return objDir, rootDir
}

// agedCover 写一个封面缓存文件，并把 mtime 拨到「刚写入保护」窗口之外。
// 手动清理仍保留 2 分钟保护，不拨时间的话文件会被当成新缓存留下。
func agedCover(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.WriteFile(path, bytes.Repeat([]byte{1}, size), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-30 * time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

// 手动清理只删「无引用且过了保护期」的封面：被曲库引用的、刚写入的一律保留。
func TestCoverGCRemovesOnlyUnreferenced(t *testing.T) {
	_, rootDir := coverGCEnv(t)

	// 无引用的内容寻址封面（原图 + 缩略图）→ 应整组删掉，只算一次「清理」。
	unref := "0123456789abcdef"
	unrefOrig := media.CoverStorePath(unref)
	unrefThumb := media.CoverStoreThumbPath(unref)
	agedCover(t, unrefOrig, 100)
	agedCover(t, unrefThumb, 30)

	// 被曲库引用的封面 → 绝不能删。
	ref := "fedcba9876543210"
	refOrig := media.CoverStorePath(ref)
	agedCover(t, refOrig, 70)
	refEmbeddedName := "embedded-" + strings.Repeat("c", 64) + ".jpg"
	refEmbedded := filepath.Join(rootDir, refEmbeddedName)
	agedCover(t, refEmbedded, 60)

	track := core.Obj{
		"id": "fixture-cover-gc", "name": "封面.wav", "path": filepath.Join(t.TempDir(), "封面.wav"),
		"cover_hash": ref, "cover_embedded_path": refEmbedded,
	}
	if err := library.Tracks.SaveBatch([]core.Obj{track}, nil); err != nil {
		t.Fatalf("造曲库失败：%v", err)
	}
	// 内存曲库跨用例共享，用完删掉，别把假曲目留给后面的用例。
	t.Cleanup(func() {
		_ = store.UpdateTracksChange(func(_ map[string]model.Track, ch *store.Change) { ch.DelTrack(core.Str(track["id"])) })
	})

	// 无引用的旧版内嵌封面 → 删；旧版专辑缩略图（32 位 hex）过了保护期 → 删。
	unrefEmbedded := filepath.Join(rootDir, "embedded-"+strings.Repeat("e", 64)+".jpg")
	agedCover(t, unrefEmbedded, 50)
	oldThumb := filepath.Join(rootDir, strings.Repeat("b", 32)+".jpg")
	agedCover(t, oldThumb, 40)
	// 刚生成的根目录缩略图 → 留在保护期内，不能删。
	freshThumb := filepath.Join(rootDir, strings.Repeat("d", 32)+".jpg")
	if err := os.WriteFile(freshThumb, bytes.Repeat([]byte{1}, 20), 0o644); err != nil {
		t.Fatal(err)
	}

	rec := serveAdmin(t, http.MethodPost, "/api/cover/gc", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("清理封面缓存应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if !core.Truthy(body["ok"]) {
		t.Fatalf("成功响应应 ok=true：%v", body)
	}
	// 两处旧版文件 + 一组无引用哈希 = 3 次清理；释放 130+50+40 = 220 字节。
	if got := core.NumOr(body["removed"], -1); got != 3 {
		t.Fatalf("应清理 3 项，实际 %v（%v）", body["removed"], body)
	}
	if got := core.NumOr(body["bytes"], -1); got != 220 {
		t.Fatalf("释放字节数应为 220，实际 %v", body["bytes"])
	}
	if got := core.NumOr(body["failed"], -1); got != 0 {
		t.Fatalf("不该有删除失败：%v", body["failed"])
	}
	if got := core.NumOr(body["stat_failed"], -1); got != 0 {
		t.Fatalf("不该有无法检查的文件：%v", body["stat_failed"])
	}
	if code := core.Str(body["message_code"]); code != "cover_gc_done" {
		t.Fatalf("message_code 应为 cover_gc_done，实际 %q", code)
	}
	if msg := core.Str(body["message"]); !strings.Contains(msg, "已清理 3 个") {
		t.Fatalf("正文应带清理数量：%q", msg)
	}

	for _, p := range []string{unrefOrig, unrefThumb, unrefEmbedded, oldThumb} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("应删除 %s，err=%v", filepath.Base(p), err)
		}
	}
	for _, p := range []string{refOrig, refEmbedded, freshThumb} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("不该删除 %s：%v", filepath.Base(p), err)
		}
	}
	// 清理完必须把任务槽位放开，否则用户接下来点扫描会被 409。
	if jobs.ScanJobBusy.Load() {
		t.Fatal("清理结束后应释放扫描槽位")
	}
}

// 扫描/修复/整理占着槽位时必须拒绝清理：那些任务可能刚写好封面还没落库，
// 这时按「无引用」删掉，曲库提交后就会指向 404。
func TestCoverGCRejectsWhileJobBusy(t *testing.T) {
	coverGCEnv(t)
	t.Cleanup(func() { jobs.ScanJobBusy.Store(false) })

	jobs.ScanJobBusy.Store(true)
	rec := serveAdmin(t, http.MethodPost, "/api/cover/gc", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("任务进行中应 409，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "cover_gc_busy" {
		t.Fatalf("code 应为 cover_gc_busy，实际 %q", code)
	}
	// 被拒的请求不能动别人的槽位。
	if !jobs.ScanJobBusy.Load() {
		t.Fatal("被拒的请求不该释放别人的槽位")
	}
}

// 路由层已经拦了非 POST 与只读访客（postOnlyAPIs + RequireAuth），处理器自身
// 还有第二道闸。这里直接调处理器，确认单独部署/改路由时它仍然拒绝。
func TestCoverGCGuardBranches(t *testing.T) {
	coverGCEnv(t)
	s := NewServer()

	hr := httptest.NewRecorder()
	s.handleCoverGC(hr, newAdminRequest(http.MethodGet, "/api/cover/gc", ""))
	if hr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("非 POST 应 405，实际 %d：%s", hr.Code, hr.Body.String())
	}
	if code := decodeErrCode(t, hr); code != "method_post_only" {
		t.Fatalf("code 应为 method_post_only，实际 %q", code)
	}

	hr2 := httptest.NewRecorder()
	s.handleCoverGC(hr2, newViewerRequest(http.MethodPost, "/api/cover/gc", ""))
	if hr2.Code != http.StatusForbidden {
		t.Fatalf("只读访客应 403，实际 %d：%s", hr2.Code, hr2.Body.String())
	}
	if code := decodeErrCode(t, hr2); code != "cover_gc_viewer_denied" {
		t.Fatalf("code 应为 cover_gc_viewer_denied，实际 %q", code)
	}
	// 访客被拒时不能顺手占/放槽位。
	if jobs.ScanJobBusy.Load() {
		t.Fatal("被拒的访客请求不该占用扫描槽位")
	}
}

// 状态接口：管理员可读、只读访客拒绝、只接受 GET，job_busy 与清理互斥标志一致。
func TestCoverGCStatusRoute(t *testing.T) {
	coverGCEnv(t)
	t.Cleanup(func() { jobs.ScanJobBusy.Store(false) })

	rec := serveAdmin(t, http.MethodGet, "/api/cover/gc/status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("状态接口应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if busy, _ := decodeBody(t, rec)["job_busy"].(bool); busy {
		t.Fatal("没有任务时 job_busy 应为 false")
	}

	jobs.ScanJobBusy.Store(true)
	rec2 := serveAdmin(t, http.MethodGet, "/api/cover/gc/status", "")
	if busy, _ := decodeBody(t, rec2)["job_busy"].(bool); !busy {
		t.Fatal("任务进行中 job_busy 应为 true（前端据此禁用按钮）")
	}

	// 只读访客：日志/诊断类信息不向访客开放，这里同样拒绝。
	vr := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(vr, newViewerRequest(http.MethodGet, "/api/cover/gc/status", ""))
	if vr.Code != http.StatusForbidden {
		t.Fatalf("访客应 403，实际 %d：%s", vr.Code, vr.Body.String())
	}
	if code := decodeErrCode(t, vr); code != "viewer_cover_status_denied" {
		t.Fatalf("code 应为 viewer_cover_status_denied，实际 %q", code)
	}

	rec3 := serveAdmin(t, http.MethodPost, "/api/cover/gc/status", "")
	if rec3.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST 应 405，实际 %d：%s", rec3.Code, rec3.Body.String())
	}
	if code := decodeErrCode(t, rec3); code != "method_get_only" {
		t.Fatalf("code 应为 method_get_only，实际 %q", code)
	}
}

// ?wait=1 长轮询：请求已经断开时必须立刻收手，不能继续空转等到 20 秒上限，
// 否则浏览器每次切页都会在服务端留下一个挂着的 goroutine。
func TestCoverGCStatusWaitStopsOnCancelledRequest(t *testing.T) {
	coverGCEnv(t)
	t.Cleanup(func() { jobs.ScanJobBusy.Store(false) })
	jobs.ScanJobBusy.Store(true)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := newAdminRequest(http.MethodGet, "/api/cover/gc/status?wait=1", "")
	r = r.WithContext(ctx)
	hr := httptest.NewRecorder()

	start := time.Now()
	NewServer().handleCoverGCStatus(hr, r)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("请求已取消却仍在轮询：耗时 %v", elapsed)
	}
	if hr.Body.Len() != 0 {
		t.Fatalf("请求已断开时不该再写响应体：%q", hr.Body.String())
	}
}
