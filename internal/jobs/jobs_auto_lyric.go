package jobs

// 全自动：纯音乐占位歌词与按曲补歌词。
import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func (a *autoRun) instrumentalStage() bool {
	if !a.doInstrumental {
		return true
	}
	j := a.j
	j.SetStage("纯音乐", "正在处理纯音乐占位歌词…")
	pendingInst := []model.Track{}
	pendingInstBase := []model.Track{}
	for _, t := range a.source {
		if a.stopped() {
			break
		}
		if !a.inScopeTrack(t) {
			continue
		}
		if t.Instrumental && t.LrcPath == "" {
			a.writePlaceholder(t, &pendingInst, &pendingInstBase)
		}
	}
	if len(pendingInst) > 0 {
		if err := saveTracks(a.j.tracks(), pendingInst, pendingInstBase); err != nil {
			a.saveFailed += len(pendingInst)
			j.LogP("error", fmt.Sprintf("纯音乐占位：%d 首曲库保存失败：%s", len(pendingInst), err.Error()),
				"inst_save_failed", model.NoteParams{"n": len(pendingInst), "detail": err.Error()})
		} else {
			a.instrumentalDone += len(pendingInst)
		}
	}
	if a.stopped() {
		a.cancel()
		return false
	}
	return true
}
func (a *autoRun) writePlaceholder(t model.Track, pending, pendingBase *[]model.Track) {
	j := a.j
	if a.dryRun {
		a.instrumentalDone++
		j.LogP("info", t.Name+"：预检可写纯音乐占位歌词",
			"inst_precheck", model.NoteParams{"name": t.Name})
		j.EmitItem(EventDone, model.NoteParams{"id": t.ID, "name": t.Name,
			"reason_code": "inst_precheck"})
		return
	}
	rec := a.getRec(t.ID)
	if rec == nil {
		return
	}
	// 任务运行期间人工改了标记或已经补了歌词，按当前记录为准。
	if b, _ := rec["instrumental"].(bool); !b || core.Str(rec["lrc_path"]) != "" {
		return
	}
	base := core.CopyObj(rec)
	p := fix.WritePlaceholder(rec)
	if p == "" {
		j.LogP("warn", core.Str(rec["name"])+"：纯音乐占位歌词写入失败（目录可能无写权限）",
			"inst_write_failed", model.NoteParams{"name": core.Str(rec["name"])})
		j.EmitItem(EventFailed, model.NoteParams{"id": core.Str(rec["id"]), "name": core.Str(rec["name"]),
			"reason_code": "inst_write_failed", "reason": "纯音乐占位歌词写入失败（目录可能无写权限）"})
		return
	}
	rec["lrc_path"] = p
	rec["lrc_name"] = core.LrcNameOf(p)
	*pending = append(*pending, model.TrackFromObj(rec))
	*pendingBase = append(*pendingBase, model.TrackFromObj(base))
	j.LogP("info", core.Str(rec["name"])+"：已写纯音乐占位歌词",
		"inst_written", model.NoteParams{"name": core.Str(rec["name"])})
	j.EmitItem(EventDone, model.NoteParams{"id": core.Str(rec["id"]), "name": core.Str(rec["name"]),
		"reason_code": "inst_written"})
}

// ---------------- 补歌词 ----------------
type lyricBatch struct {
	pending     []model.Track
	pendingBase []model.Track
	got, axis   int
}

func (a *autoRun) downloadStage() bool {
	if !a.doDownload {
		return true
	}
	a.refreshSource()
	downloads := a.collectDownloads()
	j := a.j
	// 全自动管线天生是批量（整库/整范围跑），不做逐文件留底。
	j.SetStageC("下载", fmt.Sprintf("正在匹配 %d 首歌词…", len(downloads)), "lyrics_match_start", model.NoteParams{"n": len(downloads)})
	b := &lyricBatch{}
	for i, id := range downloads {
		if a.stopped() {
			a.flushLyrics(b)
			a.cancel()
			return false
		}
		a.downloadOne(i, len(downloads), id, b)
	}
	a.flushLyrics(b)
	if a.stopped() {
		a.cancel()
		return false
	}
	return true
}
func (a *autoRun) collectDownloads() []string {
	downloads := []string{}
	for _, t := range a.source {
		if !a.inScopeTrack(t) {
			continue
		}
		if t.Instrumental {
			continue
		}
		if t.LrcPath == "" {
			downloads = append(downloads, t.ID)
			continue
		}
		rec := t.Obj()
		if !fix.LyricLocked(rec) && localTimelineMissing(rec) {
			downloads = append(downloads, t.ID)
		}
	}
	return downloads
}
func (a *autoRun) flushLyrics(b *lyricBatch) {
	if len(b.pending) == 0 {
		return
	}
	if err := saveTracks(a.j.tracks(), b.pending, b.pendingBase); err != nil {
		a.saveFailed += len(b.pending)
		a.j.LogP("error", fmt.Sprintf("自动补歌词：%d 首曲库保存失败：%s", len(b.pending), err.Error()),
			"auto_lyrics_save_failed", model.NoteParams{"n": len(b.pending), "detail": err.Error()})
	} else {
		a.got += b.got
		a.axisGot += b.axis
	}
	b.pending = nil
	b.pendingBase = nil
	b.got, b.axis = 0, 0
}
func (a *autoRun) downloadOne(i, total int, id string, b *lyricBatch) {
	j := a.j
	rec := a.getRec(id)
	if rec == nil {
		return
	}
	// 队列是按旧快照筛出来的；真正下载前必须再按当前记录确认一次，
	// 防止把用户刚标记的纯音乐/已处理歌词或刚补好的歌词覆盖掉。
	if b0, _ := rec["instrumental"].(bool); b0 {
		return
	}
	if fix.LyricLocked(rec) {
		return
	}
	if core.Str(rec["lrc_path"]) != "" && !localTimelineMissing(rec) {
		return
	}
	name := core.Str(rec["name"])
	base := core.CopyObj(rec)
	j.Tick(30+i*30/core.MaxInt(1, total), name)
	pr := match.ChooseForTrack(rec, a.cfg, j.Logf)
	if pr != nil && pr.Err != nil {
		j.LogP("warn", name+"：平台取词失败（网络/风控），本次跳过，可重试："+pr.Err.Error(),
			"auto_lyrics_platform_failed", model.NoteParams{"name": name, "detail": pr.Err.Error()})
		j.EmitItem(EventFailed, model.NoteParams{"id": id, "name": name,
			"reason_code": "auto_lyrics_platform_failed", "reason": "平台取词失败（网络/风控），本次跳过，可重试：" + pr.Err.Error(),
			"reason_params": core.DetailParams(pr.Err)})
		return
	}
	if pr == nil || pr.Text == "" {
		return
	}
	parsed := core.ParseText(core.NormalizeText(pr.Text))
	if !parsed.HasTimeline || len(parsed.Entries) == 0 {
		j.LogP("warn", name+"：平台候选没有时间轴，跳过",
			"auto_lyrics_no_timeline", model.NoteParams{"name": name})
		j.EmitItem(EventSkipped, model.NoteParams{"id": id, "name": name,
			"reason_code": "auto_lyrics_no_timeline", "reason": "平台候选没有时间轴"})
		return
	}
	hadLrc := core.Str(rec["lrc_path"]) != ""
	if a.dryRun {
		a.plannedDownload++
		code := "auto_lyrics_precheck"
		if hadLrc {
			code = "auto_lyrics_precheck_timeline"
			j.LogP("info", fmt.Sprintf("%s：预检可补时间轴（%s，%s），未写入", name, pr.Cand.Source, pr.How),
				code, model.NoteParams{"name": name, "source": pr.Cand.Source, "how": pr.How})
		} else {
			j.LogP("info", fmt.Sprintf("%s：预检可补歌词（%s，%s），未写入", name, pr.Cand.Source, pr.How),
				code, model.NoteParams{"name": name, "source": pr.Cand.Source, "how": pr.How})
		}
		j.EmitItem(EventDone, model.NoteParams{"id": id, "name": name, "reason_code": code})
		return
	}
	a.saveDownloaded(rec, pr, base, b, hadLrc)
}
func (a *autoRun) saveDownloaded(rec map[string]any, pr *match.PickResult, base map[string]any, b *lyricBatch, hadLrc bool) {
	j := a.j
	name := core.Str(rec["name"])
	_, lines, err := fix.SaveLyricWithOptions(rec, pr.Text, false, a.lyricOpt)
	if err != nil {
		a.downloadFailed++
		j.LogP("warn", fmt.Sprintf("%s：%s", name, err.Error()),
			"auto_lyrics_item_warn", model.NoteParams{"name": name, "detail": err.Error()})
		j.EmitItem(EventFailed, model.NoteParams{"id": core.Str(rec["id"]), "name": name,
			"reason_code": "auto_lyrics_item_warn", "reason": err.Error(),
			"reason_params": core.DetailParams(err)})
		return
	}
	lrcPath := core.Str(rec["lrc_path"])
	if lrcPath == "" {
		lrcPath = strings.TrimSuffix(core.Str(rec["path"]), filepath.Ext(core.Str(rec["path"]))) + ".lrc"
	}
	rec["lrc_trans"] = pr.Trans
	rec["lrc_path"] = lrcPath
	rec["lrc_name"] = filepath.Base(lrcPath)
	freshTrack := RecheckTrack(model.TrackFromObj(rec), lrcPath, lyricConfigFromLegacy(a.cfg))
	freshTrack = ApplyLyricReview(freshTrack, pr)
	b.pending = append(b.pending, freshTrack)
	b.pendingBase = append(b.pendingBase, model.TrackFromObj(base))
	b.got++
	if hadLrc {
		b.axis++
	}
	action := "补歌词"
	actionCode := "auto_lyrics_written"
	if hadLrc {
		action = "补时间轴"
		actionCode = "auto_lyrics_written_axis"
	}
	j.LogP("info", fmt.Sprintf("%s：%s写入 %d 行（%s，%s）", name, action, lines, pr.Cand.Source, pr.How),
		actionCode, model.NoteParams{"name": name, "lines": lines, "source": pr.Cand.Source, "how": pr.How})
	j.EmitItem(EventDone, model.NoteParams{"id": core.Str(rec["id"]), "name": name,
		"reason_code": actionCode, "details": fmt.Sprintf("%s %d 行（%s）", action, lines, pr.Cand.Source)})
}

// ---------------- 本地修复 + 统一格式 ----------------
