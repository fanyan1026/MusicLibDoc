package jobs

// 任务入口的失败/空输入分支：这些 Start* 是前端按钮的后端落点，参数缺失或
// 曲库对不上时必须在几毫秒内给出明确错误码，而不是卡住槽位或整库空跑。
// 正常成功路径依赖平台网络，这里只覆盖「不该跑就别跑」的判定。

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// wireAlbumMeta 把 albummeta 包的回调装成空实现：这些回调由 main 在 bootstrap
// 装配，单跑测试时是 nil，任务一进到匹配/检索就会空指针（被任务兜成 job_aborted）。
func wireAlbumMeta(t *testing.T) {
	t.Helper()
	oldList, oldByID, oldLogf := albummeta.TrackList, albummeta.TrackByID, albummeta.Logf
	albummeta.TrackList = func() []model.Track { return nil }
	albummeta.TrackByID = func(string) (model.Track, bool) { return model.Track{}, false }
	albummeta.Logf = func(string, string) {}
	t.Cleanup(func() {
		albummeta.TrackList, albummeta.TrackByID, albummeta.Logf = oldList, oldByID, oldLogf
	})
}

// waitJobEnd 等任务进入终态，超时即失败（避免用例挂住）。
func waitJobEnd(t *testing.T, j *Job) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		switch s := j.GetStatus(); s {
		case "done", "error", "cancelled":
			return s
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("任务没有在 5s 内结束，状态 %q", j.GetStatus())
	return ""
}

func TestStartCueSplitAndTagBusy(t *testing.T) {
	newTestManager(t)
	// 扫描槽被占：CUE 任务必须直接返回 nil，不能排队也不占自身互斥
	occupier := occupyScanSlotForTest(t, "other")
	if j := Default.StartCueSplit("a.cue", "a.flac", t.TempDir(), false); j != nil {
		t.Fatalf("扫描槽被占时不应启动 CUE 分割：%v", j.ID)
	}
	if j := Default.StartCueTag("a.cue"); j != nil {
		t.Fatalf("扫描槽被占时不应启动 CUE 补标签：%v", j.ID)
	}
	ReleaseScanSlot("other", occupier)
}

func TestStartCueSplitParseError(t *testing.T) {
	newTestManager(t)
	cuePath := filepath.Join(t.TempDir(), "坏.cue")
	if err := writeSmallFile(cuePath, "不是 cue 内容\n"); err != nil {
		t.Fatal(err)
	}
	j := Default.StartCueSplit(cuePath, filepath.Join(t.TempDir(), "a.flac"), t.TempDir(), false)
	if j == nil {
		t.Fatal("空槽位时应当启动任务")
	}
	if status := waitJobEnd(t, j); status != "error" {
		t.Fatalf("坏 cue 应报错结束，实际 %q", status)
	}
	if code := core.Str(j.Summary["error_code"]); code == "" {
		t.Logf("summary=%v", j.Summary) // 不强制：错误码写在日志项里
	}
}

func TestStartCueTagParseError(t *testing.T) {
	newTestManager(t)
	cuePath := filepath.Join(t.TempDir(), "坏.cue")
	if err := writeSmallFile(cuePath, "仍不是 cue\n"); err != nil {
		t.Fatal(err)
	}
	j := Default.StartCueTag(cuePath)
	if j == nil {
		t.Fatal("空槽位时应当启动任务")
	}
	if status := waitJobEnd(t, j); status != "error" {
		t.Fatalf("坏 cue 应报错结束，实际 %q", status)
	}
}

func TestStartResolveEmptyLibrary(t *testing.T) {
	newTestManager(t)
	tempLibrary(t)
	wireAlbumMeta(t)
	wireAlbumMeta(t)

	// 曲库里没有任何曲目：不匹配、不报错，正常收尾
	j := Default.StartResolve(ResolveRequest{AlbumIDs: []string{"不存在的专辑"}}, "")
	if j == nil {
		t.Fatal("应启动匹配任务")
	}
	if got := parseStringList(j.Request["album_ids"]); len(got) != 1 || got[0] != "不存在的专辑" {
		t.Fatalf("任务应保存可重试的 album_ids：%#v", j.Request)
	}
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("空曲库应正常结束，实际 %q", status)
	}
	if n := int(core.NumOr(j.Summary["matched"], -1)); n != 0 {
		t.Fatalf("matched=%d", n)
	}
}

func TestStartCandidatesMissingTrack(t *testing.T) {
	newTestManager(t)
	tempLibrary(t)
	wireAlbumMeta(t)
	wireAlbumMeta(t)

	j := Default.StartCandidates(CandidatesRequest{TrackID: "不在曲库"}, "")
	if j == nil {
		t.Fatal("应启动候选检索任务")
	}
	if status := waitJobEnd(t, j); status != "error" {
		t.Fatalf("曲目不存在应报错，实际 %q", status)
	}
	if code := core.Str(j.Summary["error_code"]); code != "candidates_error" {
		t.Fatalf("错误码 = %q", code)
	}
	if core.Str(j.Summary["error"]) == "" {
		t.Fatal("summary 应带错误信息")
	}
}

func TestStartAlbumVersionsMissingAlbum(t *testing.T) {
	newTestManager(t)
	tempLibrary(t)
	wireAlbumMeta(t)
	wireAlbumMeta(t)

	j := Default.StartAlbumVersions(AlbumVersionsRequest{AlbumID: "不在曲库", AlbumName: "某专辑"}, "")
	if j == nil {
		t.Fatal("应启动版本查询任务")
	}
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("专辑不在曲库也应正常结束，实际 %q", status)
	}
	if core.Str(j.Summary["error"]) == "" {
		t.Fatalf("应回传「已不在曲库」的原因：%v", j.Summary)
	}
	if n := int(core.NumOr(j.Summary["local_count"], -1)); n != 0 {
		t.Fatalf("local_count=%d", n)
	}
}

// writeSmallFile 写一个很小的文本文件，供 cue 解析失败用例使用。
func writeSmallFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o600)
}
