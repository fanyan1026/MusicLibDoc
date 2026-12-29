package jobs

// 全自动：标签封面刮削与收尾汇总。
import (
	"fmt"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func (a *autoRun) tagStage() bool {
	if !a.doTagFix {
		return true
	}
	j := a.j
	j.SetStage("标签", "正在刮削专辑标签与封面…")
	var tagTracks []model.Track
	if a.dryRun {
		tagTracks = a.source
	} else {
		tagTracks = a.trackListInScope()
	}
	tagSource := model.TracksToObj(tagTracks)
	j.Tick(80, "正在刮削标签与封面…")
	// 全自动的 total 是 100 百分比，标签刮削内部按曲目序号 Tick 会让进度倒退；
	// 这里只展示阶段消息，完成时统一推到 100。
	// 传 j 而不是 nil：nil 会让刮削跳过所有逐曲取消检查，用户点了取消
	// 之后标签、封面和曲库更新还会一路写到整批结束。
	// 标签阶段占 80–100：内部 Tick 必须映射到这段，按曲目序号直接 Tick
	// 会让总进度从 80 倒退，曲目数超过 100 时还会越过 100。
	tagged, covers, tagSaveFailed, tagCancelled := albummeta.ScrapeAudioTagsRange(j, a.rt, lyricConfigFromLegacy(a.cfg), tagSource, a.inScope,
		func(id string) albummeta.Obj {
			if t, ok := a.getTrack(id); ok {
				return albummeta.Obj(t.Obj())
			}
			return nil
		}, a.dryRun, 80, 100)
	a.tagged, a.covers = tagged, covers
	a.saveFailed += tagSaveFailed
	if tagCancelled || a.stopped() {
		a.cancel()
		return false
	}
	return true
}
func (a *autoRun) trackListInScope() []model.Track {
	src := a.j.tracks().ListTracks()
	if !a.scoped {
		return src
	}
	var keep []model.Track
	for _, t := range src {
		if a.inScopeTrack(t) {
			keep = append(keep, t)
		}
	}
	return keep
}

// ---------------- 收尾 ----------------
func (a *autoRun) finish() {
	j := a.j
	scopeTracks := 0
	for _, t := range a.source {
		if a.inScopeTrack(t) {
			scopeTracks++
		}
	}
	scopeLabel := a.scopeLabel()
	// done_ids 与 scope_ids 分开：scope_ids 是本轮「试过」的全部曲目（下载/写库
	// 失败的也在内，记账要靠它推进重试次数），done_ids 只留任务结束时真的
	// 不再需要处理的曲目，供自动刮削汇报「完成几首」。
	doneIDs := []string{}
	for _, id := range a.trackIDs {
		t, ok := a.getTrack(id)
		if !ok {
			continue
		}
		if !AutoNeedsAction(t) {
			doneIDs = append(doneIDs, id)
		}
	}
	var snapStats map[string]any
	if a.snap != nil {
		snapStats = a.snap.Stats
	}
	j.SetSummary(model.NoteParams{"tracks": scopeTracks, "downloaded": a.got, "axis_downloaded": a.axisGot,
		"planned_download": a.plannedDownload, "fixed": a.fixed, "formatted": a.formatted,
		"instrumental": a.instrumentalDone, "album_resolved": a.albumResolved, "album_failed": a.albumFailed,
		"tagged": a.tagged, "covers": a.covers, "save_failed": a.saveFailed, "download_failed": a.downloadFailed,
		"stats": snapStats, "scope_ids": append([]string(nil), a.trackIDs...), "done_ids": doneIDs,
		"dry_run": a.dryRun, "tag_fix": a.doTagFix,
		"zh": a.lyricOpt.Zh, "bi": a.lyricOpt.Bi, "album_match": a.doAlbumMatch, "scope": scopeLabel})
	msg := a.doneMsg(scopeLabel, scopeTracks)
	j.Tick(100, "")
	j.SetStageC("完成", msg, a.doneCode(), model.NoteParams{
		"scope_code": a.scopeCode(), "scope_n": a.scopeN(), "tracks": scopeTracks,
		"lyrics": a.got, "axis": a.axisGot, "fixed": a.fixed, "formatted": a.formatted,
		"tags": a.tagged, "covers": a.covers, "lyrics_failed": a.downloadFailed, "save_failed": a.saveFailed,
		"precheck_lyrics": a.plannedDownload,
	})
	j.EmitEvent(EventStage, a.doneCode(), msg, model.NoteParams{
		"tracks": scopeTracks, "lyrics": a.got, "fixed": a.fixed, "formatted": a.formatted,
		"tags": a.tagged, "covers": a.covers, "lyrics_failed": a.downloadFailed, "save_failed": a.saveFailed,
	})
	a.releaseSlots()
	j.SetStatus("done")
}
func (a *autoRun) scopeLabel() string {
	if !a.scoped {
		return "曲库"
	}
	if len(a.trackIDs) > 0 {
		return fmt.Sprintf("选中 %d 首", len(a.trackIDs))
	}
	return fmt.Sprintf("选中 %d 张专辑", len(a.albumIDs))
}
func (a *autoRun) doneMsg(scopeLabel string, scopeTracks int) string {
	if a.dryRun {
		return fmt.Sprintf("%s共 %d 首，预检可补歌词 %d 首，可本地修复 %d 首，可统一格式 %d 首（未写入任何文件）",
			scopeLabel, scopeTracks, a.plannedDownload, a.fixed, a.formatted)
	}
	msg := fmt.Sprintf("%s共 %d 首，新补歌词 %d 首（其中补时间轴 %d 首），本地修复 %d 首，格式统一 %d 首，标签 %d 首 / 封面 %d 首",
		scopeLabel, scopeTracks, a.got, a.axisGot, a.fixed, a.formatted, a.tagged, a.covers)
	if a.downloadFailed > 0 {
		msg += fmt.Sprintf("，歌词写入失败 %d 首", a.downloadFailed)
	}
	if a.saveFailed > 0 {
		msg += fmt.Sprintf("，曲库保存失败 %d 首", a.saveFailed)
	}
	return msg
}
func (a *autoRun) scopeCode() string {
	if len(a.trackIDs) > 0 {
		return "tracks"
	}
	if len(a.albumIDs) > 0 {
		return "albums"
	}
	return "library"
}
func (a *autoRun) scopeN() int {
	if len(a.trackIDs) > 0 {
		return len(a.trackIDs)
	}
	return len(a.albumIDs)
}
func (a *autoRun) doneCode() string {
	if a.dryRun {
		return "auto_all_done_precheck"
	}
	return "auto_all_done"
}
