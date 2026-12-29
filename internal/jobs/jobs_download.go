package jobs

// 下载任务（逐首取候选歌词、写入 .lrc 并回填曲库）。
import (
	"fmt"
	"path/filepath"
	"sync/atomic"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
)

// downloadRun 是一次批量下载歌词的全部状态。
type downloadRun struct {
	j        *Job
	ids      []string
	albumIDs []string
	hadIDs   bool

	mode         string
	overwriteIDs []string
	forceManual  bool
	dryRun       bool
	lyricOpt     core.LyricWriteOptions

	lyricCfg LyricConfig
	rt       *provider.Runtime
	targets  []string

	downloaded      []downloadDoneItem
	skipped, failed []jobIssueItem
	// 下载循环同样把逐首写库改成末尾一次批量写；取消时先落盘再退出，
	// 避免已经写入的歌词文件在曲库里没有登记。
	pendingFresh      []model.Track
	pendingBase       []model.Track
	pendingDownloaded []downloadDoneItem
}

func (m *Manager) StartDownload(req DownloadRequest, title string) *Job {
	// 下载槽位：同一时刻只允许一个 download 任务，已有任务在跑时返回 nil，
	// 调用方据此提示「已有下载任务在进行」。其他类型任务不受影响。
	lease, ok := DownloadJobBusy.TryAcquire("download")
	if !ok {
		return nil
	}
	// 下载同样写盘（写 .lrc、写标签），与扫描互斥；抢不到回滚下载槽。
	scanLease, scanMeta, ok := reserveScanJobSlot()
	if !ok {
		lease.Release()
		return nil
	}
	j := m.newJobEx(core.OrDefault(title, "匹配歌词"), "download", true, func(j *Job) {
		j.addSlotLease(lease)
		attachScanLease(j, scanLease, scanMeta)
		j.Request = req.rawRequest()
	})
	// mode: missing（只补缺，默认）/ selected（缺的补，已有只覆盖 overwrite_ids）/
	// all（整张重下，仍默认保护 perfect/manual）。legacy overwrite=true 等价 all。
	d := &downloadRun{
		j:            j,
		ids:          append([]string(nil), req.IDs...),
		albumIDs:     append([]string(nil), req.AlbumIDs...),
		hadIDs:       req.HasIDs,
		mode:         req.normalizedMode(),
		overwriteIDs: append([]string(nil), req.OverwriteIDs...),
		forceManual:  req.ForceManual,
		dryRun:       req.DryRun,
		lyricOpt:     core.LyricOptionsFromFields(req.Zh, req.ZhConvert, req.Bi, req.FillMeta),
	}
	return m.SubmitTask(j, d)
}

// Run 实现 jobruntime.Task：幂等释放槽位后执行歌词下载任务。
func (d *downloadRun) Run(j *Job) {
	// 与扫描槽位同理：排队任务被取消时 RequestCancel 会释放一次，
	// 这里用幂等释放，避免重复清理把后来任务刚抢到的槽位清掉。
	var slotReleased atomic.Bool
	releaseSlot := func() {
		if slotReleased.CompareAndSwap(false, true) {
			j.ReleaseQueuedSlots()
		}
	}
	defer releaseSlot()
	if !d.prepare() {
		return
	}
	snap, rt := jobConfig(j)
	d.lyricCfg = LyricConfig{Bi: d.lyricOpt.Bi, WriteInstrumentalLRC: snap.WriteInstrumentalLRC}
	d.rt = rt
	if !d.run() {
		return
	}
	d.finish()
}

// prepare 解析下载范围；返回 false 表示已写失败状态、应直接结束。
func (d *downloadRun) prepare() bool {
	d.targets = d.ids
	if len(d.albumIDs) > 0 {
		d.targets = append([]string{}, idsInAlbums(d.j.tracks(), d.albumIDs)...)
		if len(d.targets) == 0 {
			// 显式给了专辑却找不到曲目，必须报错；绝不能回退成全库缺歌词。
			d.j.SetStageC("失败", "选中的专辑没有曲目，已停止，不会回退全库", "selection_album_empty", nil)
			d.j.SetSummary(model.NoteParams{"error": "album_ids 没有对应曲目", "album_ids": d.albumIDs})
			d.j.SetStatus("error")
			return false
		}
	}
	if len(d.targets) == 0 && d.hadIDs {
		d.j.SetStageC("失败", "勾选的曲目已经不在曲库，已停止，不会回退全库", "selection_tracks_missing", nil)
		d.j.SetSummary(model.NoteParams{"error": "ids 没有对应曲目"})
		d.j.SetStatus("error")
		return false
	}
	if len(d.targets) == 0 {
		// 只有完全没给范围（既没有 album_ids 也没有 ids）时才允许全库缺歌词。
		d.j.tracks().Each(func(t model.Track) {
			if t.LrcPath == "" {
				d.targets = append(d.targets, t.ID)
			}
		})
	}
	d.j.SetTotal(len(d.targets))
	return true
}

func (d *downloadRun) flushPending() {
	if len(d.pendingFresh) == 0 {
		return
	}
	if err := saveTracks(d.j.tracks(), d.pendingFresh, d.pendingBase); err != nil {
		d.j.LogP("error", fmt.Sprintf("下载结果：%d 首曲库保存失败：%s", len(d.pendingFresh), err.Error()),
			"lyrics_save_failed", model.NoteParams{"n": len(d.pendingFresh), "detail": err.Error()})
		for _, row := range d.pendingDownloaded {
			d.fail(jobIssueItem{ID: row.ID, Reason: "歌词已写入，但曲库保存失败", ReasonCode: "lyrics_saved_index_failed"})
		}
	} else {
		for _, row := range d.pendingDownloaded {
			d.downloaded = append(d.downloaded, row)
			d.j.EmitItem(EventDone, model.NoteParams(row.toParams()))
		}
	}
	d.pendingFresh = nil
	d.pendingBase = nil
	d.pendingDownloaded = nil
}

func (d *downloadRun) cancel() {
	if d.j.scanSlotLeaseValid() {
		d.flushPending()
	} else {
		d.pendingFresh, d.pendingBase, d.pendingDownloaded = nil, nil, nil
	}
	d.j.SetSummary(model.NoteParams{"downloaded": downloadParams(d.downloaded), "skipped": issueParams(d.skipped),
		"failed": issueParams(d.failed), "failed_total": len(d.failed), "failed_ids": issueIDList(d.failed),
		"dry_run": d.dryRun, "mode": d.mode, "cancelled": true})
	d.j.SetStatus("cancelled")
}

// run 返回 false 表示已走取消收尾（写 cancelled 摘要/状态），调用方不能再写完成摘要。
func (d *downloadRun) run() bool {
	for i, id := range d.targets {
		if d.j.stopRequested() {
			d.cancel()
			return false
		}
		d.runItem(i, id)
	}
	if d.j.stopRequested() {
		d.cancel()
		return false
	}
	return true
}

// runItem 处理一首曲目：跳过纯音乐与受保护的已有歌词，其余交给取词。
func (d *downloadRun) runItem(i int, id string) {
	track, found := d.j.tracks().GetTrack(id)
	if !found {
		d.skip(jobIssueItem{ID: id, Reason: "曲目不在曲库里", ReasonCode: "track_not_in_library"})
		d.j.Tick(i+1, id)
		return
	}
	base := track.Clone()
	d.j.Tick(i+1, track.Name)
	if track.Instrumental {
		d.skip(jobIssueItem{ID: id, Reason: "纯音乐", ReasonCode: "instrumental_skip"})
		return
	}
	if d.keepExistingLyric(track, id) {
		return
	}
	d.fetchAndWrite(track, id, base)
}

// keepExistingLyric 判断这首已有歌词是否要保留（保留时顺手记 skipped）。
func (d *downloadRun) keepExistingLyric(track model.Track, id string) bool {
	// 已有歌词默认一律保留：删除 app 数据重扫后，旧曲目记录会丢，
	// 但 .lrc 还在；即使平台专辑已映射到具体 song_id，也不能因此
	// 把用户已经修过的歌词再整批覆盖。
	if track.LrcPath == "" {
		return false
	}
	if d.mode == "missing" {
		d.skip(jobIssueItem{ID: id, Reason: "已有歌词", ReasonCode: "lyrics_exists"})
		return true
	}
	if d.mode == "selected" && !core.Contains(d.overwriteIDs, id) {
		d.skip(jobIssueItem{ID: id, Reason: "已有歌词，未勾选覆盖", ReasonCode: "lyrics_exists_no_overwrite"})
		return true
	}
	if fix.LyricLocked(track.Obj()) && !d.forceManual {
		d.skip(jobIssueItem{ID: id, Reason: "已人工确认或标记，默认保留", ReasonCode: "lyrics_manual_keep"})
		return true
	}
	return false
}

// fetchAndWrite 取候选歌词并写入，正式模式回填曲目并进待落盘批次。
func (d *downloadRun) fetchAndWrite(track model.Track, id string, base model.Track) {
	name := track.Name
	rec := track.Obj()
	pr := match.ChooseForTrack(rec, d.rt, d.j.Logf)
	if pr != nil && pr.Err != nil {
		d.fail(jobIssueItem{ID: id, Reason: "平台取词失败（网络/风控），可重试：" + pr.Err.Error(),
			ReasonCode: "platform_lyrics_failed", ReasonParams: core.DetailParams(pr.Err)})
		d.j.LogP("warn", name+"：平台取词失败，可重试："+pr.Err.Error(),
			"lyrics_platform_failed", model.NoteParams{"name": name, "detail": pr.Err.Error()})
		return
	}
	if pr == nil || pr.Text == "" {
		d.skip(jobIssueItem{ID: id, Reason: "没有匹配够好的候选", ReasonCode: "no_good_candidate"})
		d.j.LogP("info", name+"：没有匹配够好的候选",
			"lyrics_no_candidate", model.NoteParams{"name": name})
		return
	}
	path, lines, err := fix.SaveLyricWithOptions(rec, pr.Text, d.dryRun, d.lyricOpt, d.j.Logf)
	if err != nil {
		d.fail(jobIssueItem{ID: id, Reason: err.Error(), ReasonParams: core.DetailParams(err)})
		d.j.LogP("error", name+"："+err.Error(),
			"lyrics_write_failed", model.NoteParams{"name": name, "detail": err.Error()})
		return
	}
	// 摘要里只放 id/名字/来源/行数/评分：歌词正文动辄几十 KB，
	// 塞进 summary 会被 /api/jobs 每秒轮询放大到几十~几百 MB，
	// 并且随曲目数线性占内存（快照还保留最近 60 个完成的任务）。
	row := downloadDoneItem{ID: id, Name: name, Source: pr.Cand.Source,
		Score: pr.Score, Lines: lines, Path: path}
	if !d.dryRun {
		// 平台官方译文合入的歌词，来源标记写进曲目记录：后续「双语」判定优先信它。
		rec["lrc_trans"] = pr.Trans
		rec["lrc_path"] = path
		rec["lrc_name"] = filepath.Base(path)
		freshTrack := RecheckTrack(model.TrackFromObj(rec), path, d.lyricCfg)
		freshTrack = ApplyLyricReview(freshTrack, pr)
		d.pendingFresh = append(d.pendingFresh, freshTrack)
		d.pendingBase = append(d.pendingBase, base)
		d.pendingDownloaded = append(d.pendingDownloaded, row)
	} else {
		d.downloaded = append(d.downloaded, row)
		d.j.EmitItem(EventDone, model.NoteParams(row.toParams()))
	}
	d.j.LogP("info", fmt.Sprintf("%s：%s 写入 %d 行（评分 %.0f，%s）", name, pr.Cand.Source, lines, pr.Score, pr.How),
		"lyrics_written", model.NoteParams{"name": name, "source": pr.Cand.Source, "lines": lines, "score": pr.Score, "how": pr.How})
}

// skip / fail 把逐项结果同时记进 summary 与事件流，保持两处口径同源。
func (d *downloadRun) skip(row jobIssueItem) {
	d.skipped = append(d.skipped, row)
	d.j.EmitItem(EventSkipped, model.NoteParams(row.toParams()))
}

func (d *downloadRun) fail(row jobIssueItem) {
	d.failed = append(d.failed, row)
	d.j.EmitItem(EventFailed, model.NoteParams(row.toParams()))
}

func (d *downloadRun) finish() {
	// 取消请求可能刚好落在 run() 末尾检查之后、finish() 开始之前：补走一次
	// cancel 收尾，不能让任务停在 running 且没有 cancelled 摘要。
	if d.j.stopRequested() {
		if d.j.GetStatus() != "cancelled" {
			d.cancel()
		}
		return
	}
	if d.j.GetStatus() == "cancelled" {
		return
	}
	d.flushPending()
	d.j.SetSummary(model.NoteParams{"downloaded": downloadParams(d.downloaded), "skipped": issueParams(d.skipped),
		"failed": issueParams(d.failed), "failed_total": len(d.failed), "failed_ids": issueIDList(d.failed),
		"dry_run": d.dryRun, "mode": d.mode})
	d.j.SetStageC("完成", fmt.Sprintf("写入 %d 首，跳过 %d，失败 %d", len(d.downloaded), len(d.skipped), len(d.failed)), "lyrics_download_done", model.NoteParams{"n": len(d.downloaded), "skipped": len(d.skipped), "failed": len(d.failed)})
	d.j.SetStatus("done")
}
