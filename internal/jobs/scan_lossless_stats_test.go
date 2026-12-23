package jobs

// r26 回归：无损结论跨扫描保留（手动/自动/监听 + 别名迁移）、最终统计重算，
// 以及歌词核对写库失败时必须把任务标成失败。

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func fakeLosslessTrack(id, path string) model.Track {
	return model.TrackFromObj(map[string]any{
		"id": id, "path": path,
		"lossless": map[string]any{
			"level": "fake", "cutoff_hz": 19800.0, "sig": "ls-sig", "reasons": []any{"cutoff"},
		},
		"auto_sig": "auto-sig", "auto_try": 2,
	})
}

func hasIssueCode(tr model.Track, code string) bool {
	for _, is := range tr.Issues {
		if is.Code == code {
			return true
		}
	}
	return false
}

func assertFakeLosslessCarried(t *testing.T, tr model.Track) {
	t.Helper()
	info, ok := losslessInfoFromObj(tr.Extra["lossless"])
	if !ok || info.Level != "fake" || info.CutoffHz != 19800 {
		t.Fatalf("无损结论未保留：%#v", tr.Extra["lossless"])
	}
	if !hasIssueCode(tr, "fake_lossless") {
		t.Fatalf("有损条目应补回 fake_lossless issue：%#v", tr.Issues)
	}
	if core.Str(tr.Extra["auto_sig"]) != "auto-sig" || core.NumOr(tr.Extra["auto_try"], 0) != 2 {
		t.Fatalf("自动刮削基线未保留：%#v", tr.Extra)
	}
}

func TestCarryAutoStateTracksLosslessAndAlias(t *testing.T) {
	prev := []model.Track{fakeLosslessTrack("old-id", "/music/alias/01.flac")}
	next := []model.Track{model.TrackFromObj(map[string]any{"id": "new-id", "path": "/music/real/01.flac"})}

	got := carryAutoStateTracks(next, prev, map[string]string{"new-id": "old-id"}, map[string]bool{})
	if len(got) != 1 {
		t.Fatalf("应返回 1 条：%v", got)
	}
	assertFakeLosslessCarried(t, got[0])
	if got[0].Status != "warn" {
		t.Fatalf("补回 fake_lossless 后状态应变为 warn，实际 %q", got[0].Status)
	}
}

func TestWatchCarryAndMergeKeepLossless(t *testing.T) {
	prev := []model.Track{fakeLosslessTrack("w1", "/music/a/01.flac")}
	changed := model.TrackFromObj(map[string]any{"id": "w1", "path": "/music/a/01.flac", "title": "改过标题"})
	r := &watchRun{prevTracks: prev, scanned: []model.Track{changed}}
	tmap := r.carryTracks()
	if len(tmap) != 1 {
		t.Fatalf("watch 应产出 1 条：%v", tmap)
	}
	assertFakeLosslessCarried(t, tmap[0])
	if tmap[0].Title != "改过标题" {
		t.Fatalf("扫描到的新字段不应被覆盖：%#v", tmap[0])
	}
	merged := mergeWatchScanTracks(prev, prev, tmap)
	if len(merged) != 1 {
		t.Fatalf("变化曲目应写回 1 条，实际 %d", len(merged))
	}
	assertFakeLosslessCarried(t, merged[0])

	// 别名迁移的曲目同样按旧 ID 找回结论。
	aliasPrev := []model.Track{fakeLosslessTrack("old-w", "/music/alias/01.flac")}
	aliasNext := []model.Track{model.TrackFromObj(map[string]any{"id": "new-w", "path": "/music/real/01.flac"})}
	ar := &watchRun{
		prevTracks: aliasPrev,
		scanned:    aliasNext,
		res:        scan.ScanResult{AliasCarried: map[string]string{"new-w": "old-w"}},
	}
	atmap := ar.carryTracks()
	assertFakeLosslessCarried(t, atmap[0])
}

func TestAutoCommitScanCarriesLosslessAliasAndStats(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	oldID, newID := "auto-old", "auto-new"
	oldTrack := fakeLosslessTrack(oldID, filepath.Join(root, "alias", "01.flac"))
	if err := store.UpdateTracksChange(func(_ map[string]model.Track, ch *store.Change) {
		ch.SetTrack(oldID, oldTrack)
	}); err != nil {
		t.Fatalf("写旧库失败：%v", err)
	}

	j := Default.NewJob("自动整理", "auto")
	a := &autoRun{j: j, dryRun: true}
	res := scan.ScanResult{
		Tracks:       []model.Track{model.TrackFromObj(map[string]any{"id": newID, "path": filepath.Join(root, "real", "01.flac")})},
		Stats:        map[string]any{"paired": 0, "missing": 0, "bad": 0, "warn": 0, "instrumental": 0, "audio": 1, "full": true},
		AliasCarried: map[string]string{newID: oldID},
	}
	if !a.commitScan(store.LoadConfig(), res) {
		t.Fatalf("dry-run 自动扫描提交不应被拦下：logs=%v", j.Logs)
	}
	got, ok := a.snap.Tracks[newID]
	if !ok {
		t.Fatalf("自动扫描结果缺少新曲目：%v", a.snap.Tracks)
	}
	assertFakeLosslessCarried(t, got)
	if int(core.NumOr(a.snap.Stats["warn"], -1)) != 1 || int(core.NumOr(a.snap.Stats["missing"], -1)) != 1 {
		t.Fatalf("自动扫描 stats 未按最终曲目重算：%#v", a.snap.Stats)
	}
}

func TestScanRunCarriesLosslessAndRecomputesStats(t *testing.T) {
	base := t.TempDir()
	rootA := filepath.Join(base, "根A")
	rootB := filepath.Join(base, "根B")
	runBodyEnv(t, rootA, rootB)
	a := filepath.Join(rootA, "album", "01.flac")
	b := filepath.Join(rootB, "album", "02.flac")
	writeTestFile(t, a, "not-audio")
	writeTestFile(t, b, "not-audio")

	first := Default.StartScan(true, "", "")
	if status := waitJobEnd(t, first); status != "done" {
		t.Fatalf("首次扫描应完成，实际 %q", status)
	}
	freeScanSlot(t)

	idA, idB := scan.TrackID(a), scan.TrackID(b)
	if err := store.UpdateTracksChange(func(tracks map[string]model.Track, ch *store.Change) {
		for _, id := range []string{idA, idB} {
			tr, ok := tracks[id]
			if !ok {
				continue
			}
			rec := tr.Obj()
			rec["lossless"] = map[string]any{"level": "fake", "cutoff_hz": 19800.0, "sig": "ls-sig"}
			rec["auto_sig"] = "auto-sig"
			rec["auto_try"] = 2
			if id == idB {
				rec["status"] = "warn"
				rec["issues"] = []interface{}{map[string]any{"code": "lyric_missing", "level": "medium"}}
			} else {
				rec["status"] = "ok"
				rec["issues"] = []interface{}{}
			}
			ch.SetTrack(id, model.TrackFromObj(rec))
		}
	}); err != nil {
		t.Fatalf("写无损结论失败：%v", err)
	}

	// B 根变空（挂载点掉线）：旧记录连同无损结论/告警状态被保留；
	// A 根正常重扫，无损结论由 carry 补回。
	if err := os.Remove(b); err != nil {
		t.Fatal(err)
	}
	second := Default.StartScan(false, "", "")
	if status := waitJobEnd(t, second); status != "done" {
		t.Fatalf("二次扫描应完成，实际 %q（summary=%v logs=%v）", status, second.Summary, second.Logs)
	}
	freeScanSlot(t)

	tracks := library.Tracks.ListTracks()
	if len(tracks) != 2 {
		t.Fatalf("最终曲库应有 2 首（A 重扫 + B 保留），实际 %d", len(tracks))
	}
	recA, okA := library.Tracks.GetTrack(idA)
	recB, okB := library.Tracks.GetTrack(idB)
	if !okA || !okB {
		t.Fatalf("缺少曲目记录：A=%v B=%v", okA, okB)
	}
	assertFakeLosslessCarried(t, recA)
	if recA.Status != "warn" {
		t.Fatalf("A 补回 fake_lossless 后应 warn，实际 %q", recA.Status)
	}
	if recB.Status != "warn" {
		t.Fatalf("B 保留的旧记录状态应为 warn，实际 %q", recB.Status)
	}
	if info, ok := losslessInfoFromObj(recB.Extra["lossless"]); !ok || info.Level != "fake" {
		t.Fatalf("B 保留记录的无损结论丢失：%#v", recB.Extra["lossless"])
	}

	// 统计不能停留在扫描中途的 res.Stats：必须与最终曲库一致。
	paired, missing, bad, warn, instrumental := 0, 0, 0, 0, 0
	for _, tr := range tracks {
		if tr.LrcPath != "" {
			paired++
		} else if !tr.Instrumental {
			missing++
		}
		if tr.Status == "bad" {
			bad++
		} else if tr.Status == "warn" {
			warn++
		}
		if tr.Instrumental {
			instrumental++
		}
	}
	stats, _ := second.Summary["stats"].(map[string]any)
	if stats == nil {
		if p, ok := second.Summary["stats"].(model.NoteParams); ok {
			stats = p
		}
	}
	if stats == nil {
		t.Fatalf("summary 缺少 stats：%v", second.Summary)
	}
	for name, want := range map[string]int{"paired": paired, "missing": missing, "bad": bad, "warn": warn, "instrumental": instrumental} {
		if got := int(core.NumOr(stats[name], -1)); got != want {
			t.Fatalf("summary.stats.%s=%d，应与最终曲库一致为 %d（summary=%v）", name, got, want, second.Summary)
		}
	}
	if warn < 2 {
		t.Fatalf("回归前提不成立：最终 bad=%d warn=%d（A 回填与 B 保留均应计 warn）", bad, warn)
	}
	if got := int(core.NumOr(second.Summary["tracks"], -1)); got != 2 {
		t.Fatalf("summary.tracks 应为最终曲库 2 首，实际 %v", second.Summary["tracks"])
	}
	if got := int(core.NumOr(second.Summary["scanned"], -1)); got != 1 {
		t.Fatalf("summary.scanned 应保留本次扫描计数 1，实际 %v", second.Summary["scanned"])
	}
	// 进度条语义是「本次扫描文件数」，保留旧记录不能让完成时进度超过 Total。
	if second.Progress != 1 {
		t.Fatalf("完成进度应停在本次扫描数 1，实际 progress=%d total=%d", second.Progress, second.Total)
	}
	if second.Total > 0 && second.Progress > second.Total {
		t.Fatalf("完成进度不应超过 Total：progress=%d total=%d", second.Progress, second.Total)
	}
}

type failingSaveRepo struct {
	library.TrackRepository
	err error
}

func (r *failingSaveRepo) SaveTracks([]model.Track, []model.Track) error { return r.err }

func TestVerifySaveFailureMarksJobError(t *testing.T) {
	newTestManager(t)
	manager := NewManager()
	manager.Tracks = &failingSaveRepo{err: errors.New("disk full")}

	// 正常跑完：写库失败不能标 done。
	j := manager.NewJob("核对歌词", "verify")
	j.SetStatus("running")
	r := &verifyRun{
		j: j, cfg: map[string]any{},
		pending:     []model.Track{model.TrackFromObj(map[string]any{"id": "t1"})},
		pendingBase: []model.Track{model.TrackFromObj(map[string]any{"id": "t1"})},
	}
	r.finish()
	if j.Status != "error" {
		t.Fatalf("核对结论写库失败应标 error，实际 %q", j.Status)
	}
	if j.MessageCode != "verify_save_failed" || int(core.NumOr(j.Summary["save_failed"], 0)) != 1 {
		t.Fatalf("应带 verify_save_failed 与 save_failed=1：code=%q summary=%v", j.MessageCode, j.Summary)
	}

	// 取消分支：已核对完的结果落盘失败同样明确报失败。
	j2 := manager.NewJob("核对歌词", "verify")
	j2.SetStatus("running")
	j2.RequestCancel()
	r2 := &verifyRun{
		j: j2, cfg: map[string]any{}, hadIDs: true, ids: []string{"t1"},
		pending:     []model.Track{model.TrackFromObj(map[string]any{"id": "t1"})},
		pendingBase: []model.Track{model.TrackFromObj(map[string]any{"id": "t1"})},
	}
	r2.run()
	if j2.Status != "error" {
		t.Fatalf("取消时写库失败也应标 error，实际 %q", j2.Status)
	}
	if cancelled, _ := j2.Summary["cancelled"].(bool); !cancelled {
		t.Fatalf("取消分支 summary 应保留 cancelled=true：%v", j2.Summary)
	}
	if j2.MessageCode != "verify_save_failed" || int(core.NumOr(j2.Summary["save_failed"], 0)) != 1 {
		t.Fatalf("取消分支应带 verify_save_failed 与 save_failed=1：code=%q summary=%v", j2.MessageCode, j2.Summary)
	}
	if strings.TrimSpace(j2.Message) == "" {
		t.Fatal("失败阶段应写入可读原因")
	}
}
