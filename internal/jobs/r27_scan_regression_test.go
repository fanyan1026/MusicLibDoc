package jobs

// 回归：扫描写库必须在写锁内基于实时曲库合并，carryAutoStateTracks
// 必须尊重人工 perfect 且把实际改动登记为 dirty。

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestScanCommitMergesConcurrentLiveVerify(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	audio := filepath.Join(root, "album", "01.flac")
	writeTestFile(t, audio, "not-audio")

	first := Default.StartScan(false, "", "")
	if status := waitJobEnd(t, first); status != "done" {
		t.Fatalf("首次扫描应完成，实际 %q（summary=%v logs=%v）", status, first.Summary, first.Logs)
	}
	freeScanSlot(t)
	id := scan.TrackID(audio)
	if _, ok := library.Tracks.GetTrack(id); !ok {
		t.Fatalf("首次扫描未写入曲目 %s", id)
	}

	oldHook := scanRunBeforeCommitHook
	t.Cleanup(func() { scanRunBeforeCommitHook = oldHook })
	hookResult := make(chan error, 1)
	scanRunBeforeCommitHook = func() {
		hookResult <- store.UpdateTracksChange(func(tracks map[string]model.Track, ch *store.Change) {
			tr, ok := tracks[id]
			if !ok {
				return
			}
			rec := codec.Obj(tr)
			rec["verify"] = map[string]any{"status": "ok", "detail": "扫描期间通过接口写入"}
			rec["lyric_review"] = "approved"
			ch.SetTrack(id, codec.TrackFromObj(rec))
		})
	}

	second := Default.StartScan(false, "", "")
	if status := waitJobEnd(t, second); status != "done" {
		t.Fatalf("二次扫描应完成，实际 %q（summary=%v logs=%v）", status, second.Summary, second.Logs)
	}
	freeScanSlot(t)
	scanRunBeforeCommitHook = oldHook
	select {
	case err := <-hookResult:
		if err != nil {
			t.Fatalf("扫描期间并发写入失败：%v", err)
		}
	default:
		t.Fatal("扫描提交前的并发写入钩子没有执行")
	}

	got, ok := library.Tracks.GetTrack(id)
	if !ok {
		t.Fatalf("二次扫描后曲目丢失：%s", id)
	}
	if got.Verify == nil || got.Verify.Status != "ok" || got.Verify.Detail != "扫描期间通过接口写入" {
		t.Fatalf("扫描写库覆盖了并发写入的 verify：%#v", got.Verify)
	}
	if got.LyricReview != "approved" {
		t.Fatalf("扫描写库覆盖了并发写入的 lyric_review：%q", got.LyricReview)
	}
}

func TestCarryAutoStateTracksSkipsFakeLosslessWhenPerfect(t *testing.T) {
	prev := []model.Track{codec.TrackFromObj(map[string]any{
		"id": "p1", "path": "/music/a/01.flac",
		"perfect": true,
		"manual":  map[string]any{"perfect": true, "perfect_sig": "sig"},
		"status":  "ok", "issues": []any{},
		"lossless": map[string]any{"level": "fake", "cutoff_hz": 19800.0, "sig": "ls-sig"},
	})}
	next := []model.Track{codec.TrackFromObj(map[string]any{
		"id": "p1", "path": "/music/a/01.flac",
		"perfect": true,
		"manual":  map[string]any{"perfect": true, "perfect_sig": "sig"},
		"status":  "ok", "issues": []any{},
	})}
	dirty := map[string]bool{}
	got := carryAutoStateTracks(next, prev, nil, dirty)
	if len(got) != 1 {
		t.Fatalf("应返回 1 条：%v", got)
	}
	if hasIssueCode(got[0], "fake_lossless") {
		t.Fatalf("perfect 人工标记必须压住 fake_lossless：%#v", got[0].Issues)
	}
	if got[0].Status != "ok" {
		t.Fatalf("perfect 曲目状态不应被改成 %q", got[0].Status)
	}
	if got[0].Lossless == nil || got[0].Lossless.Level != "fake" {
		t.Fatalf("无损结论仍应保留：%#v", got[0].Lossless)
	}
}

func TestCarryAutoStateTracksMarksAddedIssueDirty(t *testing.T) {
	prevRec := map[string]any{
		"id": "a1", "path": "/music/a/01.flac",
		"status": "ok", "issues": []any{},
		"lossless": map[string]any{"level": "fake", "cutoff_hz": 19800.0, "sig": "ls-sig"},
	}
	// 复用来的旧记录自带同一份 lossless，但 issues 已被清空；carry 补回
	// fake_lossless 时必须登记 dirty，否则摘要统计和实际落库会不一致。
	next := []model.Track{codec.TrackFromObj(core.CopyObj(prevRec))}
	prev := []model.Track{codec.TrackFromObj(core.CopyObj(prevRec))}
	dirty := map[string]bool{}
	got := carryAutoStateTracks(next, prev, nil, dirty)
	if !hasIssueCode(got[0], "fake_lossless") {
		t.Fatalf("应补回 fake_lossless：%#v", got[0].Issues)
	}
	if !dirty["a1"] {
		t.Fatal("carry 改动必须登记 dirty，否则不会写回曲库")
	}
	if got[0].Status != "warn" {
		t.Fatalf("补回 fake_lossless 后状态应变为 warn，实际 %q", got[0].Status)
	}
}

func TestScanRunCarryDoesNotReviveFakeLosslessForPerfectTrack(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	scan.ManualOf = jobsTestScanManualOf
	scan.ApplyManual = jobsTestScanApplyManual

	audio := filepath.Join(root, "album", "01.flac")
	lrc := strings.TrimSuffix(audio, ".flac") + ".lrc"
	writeTestFile(t, audio, "not-audio")
	writeTestFile(t, lrc, "[00:00.00]测试歌词\n[00:01.00]第二句\n")

	first := Default.StartScan(true, "", "")
	if status := waitJobEnd(t, first); status != "done" {
		t.Fatalf("首次扫描应完成，实际 %q（summary=%v logs=%v）", status, first.Summary, first.Logs)
	}
	freeScanSlot(t)
	id := scan.TrackID(audio)
	var storedLrc string
	if err := store.UpdateTracksChange(func(tracks map[string]model.Track, ch *store.Change) {
		tr, ok := tracks[id]
		if !ok {
			return
		}
		rec := codec.Obj(tr)
		storedLrc = core.Str(rec["lrc_path"])
		if storedLrc == "" {
			storedLrc = lrc
			rec["lrc_path"] = storedLrc
			rec["lrc_name"] = filepath.Base(storedLrc)
		}
		rec["manual"] = map[string]any{
			"perfect":     true,
			"perfect_sig": fix.FileSig(storedLrc),
			"perfect_at":  time.Now().Unix(),
		}
		rec["perfect"] = true
		rec["status"] = "ok"
		rec["issues"] = []any{}
		rec["lossless"] = map[string]any{"level": "fake", "cutoff_hz": 19800.0, "sig": "ls-sig"}
		rec["auto_sig"] = "auto-sig"
		ch.SetTrack(id, codec.TrackFromObj(rec))
	}); err != nil {
		t.Fatalf("准备 perfect+有损旧记录失败：%v", err)
	}
	if fix.FileSig(storedLrc) == "" {
		t.Fatalf("测试歌词文件指纹为空：%s", storedLrc)
	}

	second := Default.StartScan(true, "", "")
	if status := waitJobEnd(t, second); status != "done" {
		t.Fatalf("全量重扫应完成，实际 %q（summary=%v logs=%v）", status, second.Summary, second.Logs)
	}
	freeScanSlot(t)

	got, ok := library.Tracks.GetTrack(id)
	if !ok {
		t.Fatalf("重扫后曲目丢失：%s", id)
	}
	if !got.Perfect {
		t.Fatalf("人工 perfect 标记丢失：%#v", codec.Obj(got))
	}
	if hasIssueCode(got, "fake_lossless") {
		t.Fatalf("重扫后 perfect 曲目不应复活 fake_lossless：%#v", got.Issues)
	}
	if got.Status != "ok" {
		t.Fatalf("perfect 曲目重扫后状态应为 ok，实际 %q", got.Status)
	}
}

// 真实全量扫描回归：歌词内容变化后，扫描按新指纹判定旧「已处理」标记失效；
// 合并阶段不能把扫描快照里的旧 manual/perfect 又覆盖回来，否则会出现
// perfect=true、status=warn、issues 非空的矛盾记录。
func TestFullScanInvalidatedPerfectNotRevivedByMerge(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	scan.ManualOf = jobsTestScanManualOf
	scan.ApplyManual = jobsTestScanApplyManual

	audio := filepath.Join(root, "album", "song.flac")
	lrc := strings.TrimSuffix(audio, ".flac") + ".lrc"
	writeTestFile(t, audio, "not-audio")
	writeTestFile(t, lrc, "[00:00.00]旧歌词\n[00:01.00]第二句\n")

	first := Default.StartScan(true, "", "")
	if status := waitJobEnd(t, first); status != "done" {
		t.Fatalf("首次扫描应完成，实际 %q（summary=%v logs=%v）", status, first.Summary, first.Logs)
	}
	freeScanSlot(t)
	id := scan.TrackID(audio)
	if err := store.UpdateTracksChange(func(tracks map[string]model.Track, ch *store.Change) {
		tr, ok := tracks[id]
		if !ok {
			return
		}
		rec := codec.Obj(tr)
		if core.Str(rec["lrc_path"]) == "" {
			rec["lrc_path"] = lrc
			rec["lrc_name"] = filepath.Base(lrc)
		}
		rec["manual"] = map[string]any{
			"perfect":     true,
			"perfect_sig": fix.FileSig(lrc),
			"perfect_at":  10,
		}
		rec["perfect"] = true
		rec["edited_at"] = int64(10)
		rec["flags_at"] = int64(11)
		rec["status"] = "ok"
		rec["issues"] = []any{}
		ch.SetTrack(id, codec.TrackFromObj(rec))
	}); err != nil {
		t.Fatalf("准备旧 perfect 记录失败：%v", err)
	}
	if fix.FileSig(lrc) == "" {
		t.Fatalf("测试歌词文件指纹为空：%s", lrc)
	}

	// 改写歌词内容：指纹变化，扫描阶段 ApplyManual 会清掉失效的 perfect/manual。
	writeTestFile(t, lrc, "没有时间轴的歌词")

	second := Default.StartScan(true, "", "")
	if status := waitJobEnd(t, second); status != "done" {
		t.Fatalf("全量重扫应完成，实际 %q（summary=%v logs=%v）", status, second.Summary, second.Logs)
	}
	freeScanSlot(t)

	got, ok := library.Tracks.GetTrack(id)
	if !ok {
		t.Fatalf("重扫后曲目丢失：%s", id)
	}
	if got.Perfect || core.Truthy(codec.Obj(got)["perfect"]) {
		t.Fatalf("歌词变更后失效的 perfect 不应被合并复活：%#v", codec.Obj(got))
	}
	if m, ok := codec.Obj(got)["manual"].(map[string]any); ok {
		if core.Truthy(m["perfect"]) {
			t.Fatalf("失效的 manual.perfect 不应被合并复活：%#v", m)
		}
	}
	if core.NumOr(codec.Obj(got)["flags_at"], 0) != 11 {
		t.Fatalf("失效合并后 flags_at 时间戳丢失：%#v", codec.Obj(got))
	}
}
