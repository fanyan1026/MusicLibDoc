package jobs

// 全自动：本地修复动作挑选、执行与统一格式。
import (
	"errors"
	"fmt"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

type fixBatch struct {
	pending     []model.Track
	pendingBase []model.Track
}

func (a *autoRun) fixSource() []model.Track {
	src := a.j.tracks().ListTracks()
	if a.dryRun {
		src = a.source
	}
	if a.scoped {
		var keep []model.Track
		for _, t := range src {
			if a.inScopeTrack(t) {
				keep = append(keep, t)
			}
		}
		src = keep
	}
	return src
}
func (a *autoRun) fixTargets(src []model.Track) []string {
	var targets []string
	for _, t := range src {
		if a.inScopeTrack(t) && hasLocalActions(t.Obj(), a.cfg) {
			targets = append(targets, t.ID)
		}
	}
	return targets
}
func (a *autoRun) fixStage() bool {
	if !a.doLocalFix {
		return true
	}
	j := a.j
	j.SetStage("修复", "正在执行本地修复…")
	// 修复阶段可能改名/换路径；后续阶段和最终统计都必须使用新 ID。
	fixSource := a.fixSource()
	targets := a.fixTargets(fixSource)
	b := &fixBatch{}
	for i, id := range targets {
		if a.stopped() {
			a.flushFix(b)
			a.cancel()
			return false
		}
		a.fixOne(i, len(targets), id, b)
	}
	a.flushFix(b)
	if a.stopped() {
		a.cancel()
		return false
	}
	if !a.dryRun {
		a.refreshSource()
		fixSource = a.fixSource()
	}
	return a.formatStage(fixSource)
}
func (a *autoRun) flushFix(b *fixBatch) {
	if len(b.pending) == 0 {
		return
	}
	nextScopeIDs := renamedScopeIDs(a.trackIDs, b.pending)
	if err := saveTracks(a.j.tracks(), b.pending, b.pendingBase); err != nil {
		a.saveFailed += len(b.pending)
		a.j.LogP("error", fmt.Sprintf("自动修复：%d 首曲库保存失败：%s", len(b.pending), err.Error()),
			"auto_fix_save_failed", model.NoteParams{"n": len(b.pending), "detail": err.Error()})
	} else {
		a.fixed += len(b.pending)
		a.trackIDs = nextScopeIDs
	}
	b.pending = nil
	b.pendingBase = nil
}
func (a *autoRun) fixOne(i, total int, id string, b *fixBatch) {
	j := a.j
	rec := a.getRec(id)
	if rec == nil {
		return
	}
	name := core.Str(rec["name"])
	base := core.CopyObj(rec)
	j.Tick(60+i*10/core.MaxInt(1, total), name)
	acts := a.autoActs(rec)
	if len(acts) == 0 {
		return
	}
	details := a.runActs(rec, acts)
	if len(details) == 0 {
		return
	}
	j.LogP("info", name+"："+strings.Join(details, "；"),
		"auto_fix_item_done", model.NoteParams{"name": name, "details": strings.Join(details, "；")})
	j.EmitItem(EventDone, model.NoteParams{"id": id, "name": name,
		"reason_code": "auto_fix_item_done", "details": strings.Join(details, "；")})
	if a.dryRun {
		a.fixed++
		return
	}
	fresh := RecheckTrack(model.TrackFromObj(rec), core.Str(rec["lrc_path"]), lyricConfigFromLegacy(a.cfg)).Obj()
	fix.ApplyManual(fresh, fix.ManualOf(rec), nil)
	b.pending = append(b.pending, model.TrackFromObj(fresh))
	b.pendingBase = append(b.pendingBase, model.TrackFromObj(base))
}

// autoActs 把一条记录上「该自动做」的动作挑出来，顺序去重。
func (a *autoRun) autoActs(rec map[string]any) []string {
	acts := []string{}
	for _, is := range scan.IssueList(rec) {
		f := core.Str(is["fix"])
		if f == "" || f == "download_lyric" {
			continue
		}
		if manual, _ := is["manual"].(bool); manual {
			continue
		}
		if !a.actionAllowed(rec, f) {
			continue
		}
		if !core.Contains(acts, f) {
			acts = append(acts, f)
		}
	}
	return acts
}
func (a *autoRun) actionAllowed(rec map[string]any, f string) bool {
	// 整理落位的文件，路径是按标签算出来的：标签可以改，但文件名不能
	// 由自动流程改——自动改名只动文件名不动目录，会让目录和文件名的
	// 口径分裂。
	if (a.ownedErr != nil || pathOwned(a.ownedPaths, rec)) && f == "rename_audio" {
		return false
	}
	switch f {
	case "rename_audio":
		on, _ := a.cfg["rename_audio_with_lrc"].(bool)
		return on
	case "fix_tags":
		return a.doTagFix
	case "to_simplified":
		// 简繁只按用户选择执行；中英选「标准」时不整理。
		return a.lyricOpt.Zh == "t2s"
	case "to_traditional":
		return a.lyricOpt.Zh == "s2t"
	case "merge_bilingual":
		return a.lyricOpt.Bi != "std"
	}
	return true
}
func (a *autoRun) runActs(rec map[string]any, acts []string) []string {
	j := a.j
	name := core.Str(rec["name"])
	details := []string{}
	for _, act := range acts {
		label, ok := fix.ActionLabels[act]
		if !ok {
			continue
		}
		var issue map[string]any
		for _, is := range scan.IssueList(rec) {
			if core.Str(is["fix"]) == act {
				issue = is
				break
			}
		}
		msg, err := fix.RunActionWithOptions(rec, act, issue, a.dryRun, a.lyricOpt)
		if err != nil {
			// 「本来就是目标状态」不是问题：与全自动路径（ErrNoChange 不计
			// applied 也不刷 warn）保持一致，避免日志噪音看着像出错。
			if errors.Is(err, fix.ErrNoChange) {
				continue
			}
			j.LogP("warn", fmt.Sprintf("%s · %s：%s", name, label, err.Error()),
				"auto_fix_item_warn", model.NoteParams{"name": name, "action": label, "action_code": act, "detail": err.Error()})
			j.EmitItem(EventFailed, model.NoteParams{"id": core.Str(rec["id"]), "name": name, "action": act,
				"reason_code": "auto_fix_item_warn", "reason": err.Error(), "reason_params": core.DetailParams(err)})
			continue
		}
		details = append(details, msg)
	}
	return details
}

// formatStage 终处理：范围内已有歌词统一执行简繁 / 中英模式 / 抬头补齐。
func (a *autoRun) formatStage(fixSource []model.Track) bool {
	j := a.j
	j.SetStage("统一格式", "正在统一简繁、双语与歌词抬头…")
	b := &fmtBatch{}
	for i, t := range fixSource {
		if a.stopped() {
			a.flushFmt(b)
			a.cancel()
			return false
		}
		a.formatOne(i, len(fixSource), t, b)
	}
	a.flushFmt(b)
	if a.stopped() {
		a.cancel()
		return false
	}
	return true
}

type fmtBatch struct {
	pending     []model.Track
	pendingBase []model.Track
}

func (a *autoRun) flushFmt(b *fmtBatch) {
	if len(b.pending) == 0 {
		return
	}
	if err := saveTracks(a.j.tracks(), b.pending, b.pendingBase); err != nil {
		a.saveFailed += len(b.pending)
		a.j.LogP("error", fmt.Sprintf("格式统一：%d 首曲库保存失败：%s", len(b.pending), err.Error()),
			"format_save_failed", model.NoteParams{"n": len(b.pending), "detail": err.Error()})
	} else {
		a.formatted += len(b.pending)
	}
	b.pending = nil
	b.pendingBase = nil
}
func (a *autoRun) formatOne(i, total int, t model.Track, b *fmtBatch) {
	rec := a.getRec(t.ID)
	if rec == nil || core.Str(rec["lrc_path"]) == "" || fix.LyricLocked(rec) {
		return
	}
	if inst, _ := rec["instrumental"].(bool); inst {
		return
	}
	name := core.Str(rec["name"])
	base := core.CopyObj(rec)
	a.j.Tick(70+i*10/core.MaxInt(1, total), name)
	changed, err := finalizeLocalLyric(rec, a.lyricOpt, a.dryRun)
	if err != nil {
		a.j.LogP("warn", name+" · 统一格式："+err.Error(),
			"format_item_error", model.NoteParams{"name": name, "detail": err.Error()})
		a.j.EmitItem(EventFailed, model.NoteParams{"id": core.Str(rec["id"]), "name": name,
			"reason_code": "format_item_error", "reason": err.Error(), "reason_params": core.DetailParams(err)})
		return
	}
	if !changed {
		return
	}
	suffix := ""
	doneCode := "format_item_done"
	if a.dryRun {
		suffix = "（预检）"
		doneCode = "format_item_precheck"
	}
	a.j.LogP("info", name+"：已按简繁/中英/抬头设置统一"+suffix,
		doneCode, model.NoteParams{"name": name})
	a.j.EmitItem(EventDone, model.NoteParams{"id": core.Str(rec["id"]), "name": name, "reason_code": doneCode})
	if a.dryRun {
		a.formatted++
		return
	}
	fresh := RecheckTrack(model.TrackFromObj(rec), core.Str(rec["lrc_path"]), lyricConfigFromLegacy(a.cfg)).Obj()
	fix.ApplyManual(fresh, fix.ManualOf(rec), nil)
	b.pending = append(b.pending, model.TrackFromObj(fresh))
	b.pendingBase = append(b.pendingBase, model.TrackFromObj(base))
}

// ---------------- 标签封面 ----------------
