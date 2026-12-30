package jobs

// 各任务入口的「前置失败」分支：参数缺失、目录不可用、槽位被占、范围为空。
//
// 这些分支决定任务会不会带着错误的参数开始跑（例如整库修复、把文件落到
// 不存在的根目录）。测试用同步 Exec 驱动，不联网、不依赖真实音频文件。

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// startQueuedSync 先占满并发槽让 Start* 只入队，再由测试同步执行任务体。
func startQueuedSync(t *testing.T, start func() *Job) *Job {
	t.Helper()
	blockers := []string{"b1", "b2", "b3"}
	for _, id := range blockers {
		Default.Running[id] = &Job{Status: "running", Logs: []model.JobLog{}, Summary: map[string]any{}, ID: id}
	}
	j := start()
	for _, id := range blockers {
		delete(Default.Running, id)
	}
	if j == nil {
		t.Fatal("任务入口不应返回 nil")
	}
	if j.GetStatus() != "queued" {
		t.Fatalf("并发槽占满时应停在 queued，实际 %q", j.GetStatus())
	}
	Default.DropQueued(j.ID)
	if !j.claimRunning() {
		t.Fatalf("排队任务应能认领，状态 %q", j.GetStatus())
	}
	Default.Running[j.ID] = j
	Default.Exec(j)
	return j
}

func appErrCode(t *testing.T, err error) string {
	t.Helper()
	ae, ok := core.AppErrorOf(err)
	if !ok {
		t.Fatalf("应为带码的 AppError，实际 %v", err)
	}
	return ae.Code
}

// 失败项重试的各种拒绝理由：任务不存在/没结束/没存参数/没有失败项/槽位被占。
func TestRetryFailedJobRejectsInvalidCases(t *testing.T) {
	newTestManager(t)

	if _, err := Default.RetryFailedJob("nope"); err == nil || appErrCode(t, err) != "job_not_found" {
		t.Fatalf("不存在的任务应 job_not_found，实际 %v", err)
	}

	running := Default.NewJob("跑着", "fix")
	running.Status = "running"
	if _, err := Default.RetryFailedJob(running.ID); err == nil || appErrCode(t, err) != "job_not_finished" {
		t.Fatalf("未结束的任务应 job_not_finished，实际 %v", err)
	}

	noReq := Default.NewJob("没有参数", "fix")
	noReq.Status = "done"
	if _, err := Default.RetryFailedJob(noReq.ID); err == nil || appErrCode(t, err) != "job_request_missing" {
		t.Fatalf("缺原始参数应 job_request_missing，实际 %v", err)
	}

	unsupported := Default.NewJob("扫描", "scan")
	unsupported.Status = "done"
	unsupported.Request = map[string]any{}
	if _, err := Default.RetryFailedJob(unsupported.ID); err == nil || appErrCode(t, err) != "job_retry_unsupported" {
		t.Fatalf("不支持的类型应 job_retry_unsupported，实际 %v", err)
	}

	multi := Default.NewJob("多选", "fix")
	multi.Status = "done"
	multi.Request = map[string]any{}
	multi.Summary = map[string]any{"failed": []interface{}{}, "failed_detail": map[string]any{}}
	if _, err := Default.RetryFailedJob(multi.ID); err == nil || appErrCode(t, err) != "job_no_failed_tracks" {
		t.Fatalf("没有失败曲目应 job_no_failed_tracks，实际 %v", err)
	}

	// 槽位被占时 StartFix / StartDownload 返回 nil，必须转成明确错误，
	// 否则调用方只看到 200 却没有新任务。
	fixJob := Default.NewJob("修复", "fix")
	fixJob.Status = "done"
	fixJob.Request = map[string]any{"ids": []interface{}{"t1"}}
	fixJob.Summary = map[string]any{"failed": []interface{}{map[string]any{"id": "t1"}}}
	fixBusy, ok := FixJobBusy.TryAcquire("busy-test")
	if !ok {
		t.Fatal("测试准备：fix 槽位应空闲")
	}
	if _, err := Default.RetryFailedJob(fixJob.ID); err == nil || appErrCode(t, err) != "job_fix_busy" {
		t.Fatalf("修复槽位被占应 job_fix_busy，实际 %v", err)
	}
	fixBusy.Release()

	dlJob := Default.NewJob("下载", "download")
	dlJob.Status = "done"
	dlJob.Request = map[string]any{"ids": []interface{}{"t1"}}
	dlJob.Summary = map[string]any{"failed": []interface{}{map[string]any{"id": "t1"}}}
	dlBusy, ok := DownloadJobBusy.TryAcquire("busy-test")
	if !ok {
		t.Fatal("测试准备：download 槽位应空闲")
	}
	if _, err := Default.RetryFailedJob(dlJob.ID); err == nil || appErrCode(t, err) != "job_download_busy" {
		t.Fatalf("下载槽位被占应 job_download_busy，实际 %v", err)
	}
	dlBusy.Release()

	resolveJob := Default.NewJob("专辑匹配", "resolve")
	resolveJob.Status = "done"
	resolveJob.Request = map[string]any{}
	if _, err := Default.RetryFailedJob(resolveJob.ID); err == nil || appErrCode(t, err) != "job_no_failed_albums" {
		t.Fatalf("没有失败专辑应 job_no_failed_albums，实际 %v", err)
	}
}

// failedIDs 要兼容 []interface{}/[]map[string]any 与 map[string]any/map[string]string 两种
// 历史写法，并去掉空 id 与重复项（否则重试会把同一首跑两遍）。
func TestFailedIDsVariants(t *testing.T) {
	tracks, albums := failedIDs(map[string]any{
		"failed": []interface{}{
			map[string]any{"id": " t1 "},
			map[string]any{"id": "t1"},
			map[string]any{"id": ""},
			"不是记录",
		},
		"failed_detail": map[string]any{"a1": "x", "": "y"},
	})
	if len(tracks) != 1 || tracks[0] != "t1" {
		t.Fatalf("曲目失败项=%v", tracks)
	}
	if len(albums) != 1 || albums[0] != "a1" {
		t.Fatalf("专辑失败项=%v", albums)
	}

	tracks, albums = failedIDs(map[string]any{
		"failed":        []map[string]any{{"id": "t2"}},
		"failed_detail": map[string]string{"a2": "x"},
	})
	if len(tracks) != 1 || tracks[0] != "t2" || len(albums) != 1 || albums[0] != "a2" {
		t.Fatalf("另一种写法解析失败：%v %v", tracks, albums)
	}
	if tr, al := failedIDs(map[string]any{}); len(tr) != 0 || len(al) != 0 {
		t.Fatalf("没有失败项时应为空：%v %v", tr, al)
	}
}

// 库里没有艺人时地区识别任务应立刻结束并给出可读结论，而不是留一个空转任务。
func TestStartRegionCheckWithoutArtists(t *testing.T) {
	newTestManager(t)
	j := startQueuedSync(t, func() *Job { return Default.StartRegionCheckWithOptions(RegionOptions{}) })

	if j.GetStatus() != "done" {
		t.Fatalf("没有艺人时应直接 done，实际 %q：%v", j.GetStatus(), j.Logs)
	}
	if core.NumOr(j.Summary["checked"], -1) != 0 || core.NumOr(j.Summary["found"], -1) != 0 {
		t.Fatalf("汇总应全为 0：%#v", j.Summary)
	}
	if !containsStr(j.Message, "没有需要识别的艺人") {
		t.Fatalf("应说明没有需要识别的艺人，实际 %q", j.Message)
	}
	if regionSlot.Held() {
		t.Fatal("任务结束后必须放开地区识别锁，否则之后再点都是 409")
	}
}

// 已有地区识别任务在跑时，第二次启动必须返回 nil（处理器据此回 409）。
func TestStartRegionCheckBusy(t *testing.T) {
	newTestManager(t)
	lease, ok := regionSlot.TryAcquire("test-busy")
	if !ok {
		t.Fatal("测试前置：锁应空闲")
	}
	defer lease.Release()
	if j := Default.StartRegionCheckWithOptions(RegionOptions{}); j != nil {
		t.Fatalf("已在运行时不应再启动任务：%#v", j)
	}
}

// 整理入库的两道目录预检：目标根不存在、待整理目录不可读时都必须中止，
// 且不能搬动任何文件。
func TestStartOrganizeAbortsOnBadDirs(t *testing.T) {
	newTestManager(t)
	missingRoot := filepath.Join(t.TempDir(), "not-mounted")
	if err := store.UpdateConfig(func(cfg store.Obj) error {
		cfg["organize"] = map[string]any{"root": missingRoot, "inbox": ""}
		return nil
	}); err != nil {
		t.Fatalf("写配置失败：%v", err)
	}
	j := startQueuedSync(t, func() *Job { return Default.StartOrganize(false, "整理", nil) })
	if j.GetStatus() != "error" {
		t.Fatalf("目标根不存在应中止为 error，实际 %q：%v", j.GetStatus(), j.Logs)
	}
	if j.MessageCode != "organize_root_missing" {
		t.Fatalf("应给出 organize_root_missing，实际 %q（%q）", j.MessageCode, j.Message)
	}
	if core.NumOr(j.Summary["placed"], -1) != 0 {
		t.Fatalf("中止时不能落位任何文件：%#v", j.Summary)
	}

	// 待整理目录不可读/不存在：deleteSource 时要逐项删源文件，预检必须提前拦住。
	root := t.TempDir()
	if err := store.UpdateConfig(func(cfg store.Obj) error {
		cfg["organize"] = map[string]any{"root": root, "inbox": filepath.Join(t.TempDir(), "gone-inbox")}
		return nil
	}); err != nil {
		t.Fatalf("写配置失败：%v", err)
	}
	j = startQueuedSync(t, func() *Job { return Default.StartOrganize(true, "整理", nil) })
	if j.GetStatus() != "error" || j.MessageCode != "organize_inbox_inaccessible" {
		t.Fatalf("待整理目录不可用应中止，实际 %q / %q", j.GetStatus(), j.MessageCode)
	}
}

// 整理槽位被占用时第二次启动返回 nil（处理器回 409，不排两个任务）。
func TestStartOrganizeBusy(t *testing.T) {
	newTestManager(t)
	occupyScanSlotForTest(t, "other")
	if j := Default.StartOrganize(false, "整理", nil); j != nil {
		t.Fatalf("扫描槽位被占时不应启动整理：%#v", j)
	}
}

// 缺 album_id 的整张专辑预览应立即报错，而不是跑一趟空任务。
func TestStartAlbumPreviewRequiresAlbumID(t *testing.T) {
	newTestManager(t)
	j := startQueuedSync(t, func() *Job { return Default.StartAlbumPreview(AlbumPreviewRequest{}, "预览") })
	if j.GetStatus() != "error" || j.MessageCode != "album_preview_error" {
		t.Fatalf("缺 album_id 应报 album_preview_error，实际 %q / %q", j.GetStatus(), j.MessageCode)
	}
}

// stubLibraryBuilder 替换装配层注入的曲库视图构建器：scan 包的默认构建器
// 依赖 main 注入的目录状态，单测里直接用空视图更可控。
func stubLibraryBuilder(t *testing.T) {
	t.Helper()
	old := store.LibraryCache().SetLibraryBuilder(nil)
	store.LibraryCache().SetLibraryBuilder(func() store.LibraryPayload { return store.LibraryPayload{} })
	store.LibraryCache().Reset()
	t.Cleanup(func() {
		store.LibraryCache().SetLibraryBuilder(old)
		store.LibraryCache().Reset()
	})
}

// 曲库没有艺人时「联网查询歌手别名」不该联网，任务直接 done 且计数为 0。
func TestStartArtistAliasesWithoutLibrary(t *testing.T) {
	newTestManager(t)
	stubLibraryBuilder(t)
	j := startQueuedSync(t, func() *Job { return Default.StartArtistAliases() })
	if j.GetStatus() != "done" {
		t.Fatalf("没有艺人时应 done，实际 %q：%v", j.GetStatus(), j.Logs)
	}
	if core.NumOr(j.Summary["checked"], -1) != 0 {
		t.Fatalf("checked 应为 0：%#v", j.Summary)
	}
}

// 勾了专辑却找不到曲目：核对任务必须停下，不能回退成整库核对。
func TestStartVerifyRefusesMissingAlbum(t *testing.T) {
	newTestManager(t)
	j := startQueuedSync(t, func() *Job {
		return Default.StartVerify(VerifyRequest{AlbumIDs: []string{"album-does-not-exist"}}, "核对")
	})
	if j.GetStatus() != "error" {
		t.Fatalf("空选择应 error，实际 %q：%v", j.GetStatus(), j.Logs)
	}
	if j.MessageCode != "selection_album_empty" {
		t.Fatalf("应给出 selection_album_empty，实际 %q（%q）", j.MessageCode, j.Message)
	}
}

// 显式给了空 ids（勾选的曲目已不在曲库）也不能回退全库。
func TestStartVerifyExplicitEmptyIDsRefusesFallback(t *testing.T) {
	newTestManager(t)
	tempLibrary(t)
	j := startQueuedSync(t, func() *Job {
		return Default.StartVerify(VerifyRequest{HasIDs: true}, "核对")
	})
	if j.GetStatus() != "error" || j.MessageCode != "selection_tracks_missing" {
		t.Fatalf("显式空 ids 应报 selection_tracks_missing，实际 %q / %q", j.GetStatus(), j.MessageCode)
	}
}

// 一键修复没给范围时必须拒绝，绝不能默认全库修复。
func TestStartQuickFixWithoutScope(t *testing.T) {
	newTestManager(t)
	j := startQueuedSync(t, func() *Job { return Default.StartQuickFix(QuickFixRequest{}) })
	if j.GetStatus() != "error" {
		t.Fatalf("没有范围应 error，实际 %q", j.GetStatus())
	}
	last := j.Logs[len(j.Logs)-1]
	if last.LogCode != "fix_no_scope" {
		t.Fatalf("应记 fix_no_scope，实际 %#v", last)
	}

	// 给了范围但库里没有匹配的曲目：同样拒绝，而不是回退全库。
	j = startQueuedSync(t, func() *Job {
		return Default.StartQuickFix(QuickFixRequest{
			Codes:    []string{"bilingual_pending"},
			AlbumIDs: []string{"album-without-tracks"},
		})
	})
	last = j.Logs[len(j.Logs)-1]
	if last.LogCode != "fix_no_matches" {
		t.Fatalf("没有匹配问题应记 fix_no_matches，实际 %#v", last)
	}
}

// 只给了「下载歌词」这类没有本地修复动作的码时，要明确拒绝并说明原因。
func TestStartQuickFixWithoutLocalAction(t *testing.T) {
	newTestManager(t)
	// 不在 fix.CodeActions 里的问题码没有任何本地动作，只能走下载。
	const code = "lyric_missing_no_local_action"
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.DropTable("tracks")
		ch.SetTrack("t1", codec.TrackFromObj(map[string]any{"id": "t1", "album_id": "a1", "issues": []interface{}{
			map[string]any{"code": code, "fix": "download_lyric"},
		}}))
	}); err != nil {
		t.Fatalf("写入测试曲库失败：%v", err)
	}
	j := startQueuedSync(t, func() *Job {
		return Default.StartQuickFix(QuickFixRequest{Codes: []string{code}, AlbumIDs: []string{"a1"}})
	})
	if j.GetStatus() != "error" {
		t.Fatalf("无本地动作应 error，实际 %q", j.GetStatus())
	}
	if last := j.Logs[len(j.Logs)-1]; last.LogCode != "fix_no_local_action" {
		t.Fatalf("应记 fix_no_local_action，实际 %#v", last)
	}
}

func containsStr(s, sub string) bool { return strings.Contains(s, sub) }
