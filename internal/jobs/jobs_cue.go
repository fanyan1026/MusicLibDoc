package jobs

// CUE 分割任务：一张 .cue + 一个整轨音频 → 逐轨 FLAC。
//
// 分割只是「把整轨摊开」，不删源文件、不碰曲库；切出来的文件落在待整理目录里，
// 接下来由「预览整理」按标签算路径入库。任务化是为了进度可见：
// 一张 20 轨的专辑转码要几十秒，不能卡住页面。

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/cue"
	"github.com/fanyan1026/MusicLibDoc/internal/jobruntime"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// cueSlot 是 CUE 分割/补标签的命名 Lease 槽位。
//
// 同一时间只允许一个分割/补标签任务：两个任务同时往一个目录写同名文件只会
// 互相覆盖。cue 任务同时要占共享扫描槽位：StartCueTag 会原地写标签并
// os.Rename 改名，若 cue 目录落在 music_dirs 内，watcher 的增量扫描会扫到
// 改名中间态或标签只写了一半的文件，在曲库里留下错误记录。
var cueSlot = jobruntime.NewSlot("cue")

// acquireCueSlot 成对占用 cue 与扫描槽位；扫描槽位抢不到时归还 cue lease。
func acquireCueSlot(owner string) (jobruntime.Lease, jobruntime.Lease, *scanSlotJobMeta, bool) {
	lease, ok := cueSlot.TryAcquire(owner)
	if !ok {
		return jobruntime.Lease{}, jobruntime.Lease{}, nil, false
	}
	scanLease, meta, ok := reserveScanJobSlot()
	if !ok {
		lease.Release()
		return jobruntime.Lease{}, jobruntime.Lease{}, nil, false
	}
	return lease, scanLease, meta, true
}

// StartCueSplit 启动一次分割。返回 nil 表示已有同类任务在跑，或有扫描/整理/
// 全自动任务占着重任务槽位。
func (m *Manager) StartCueSplit(cuePath, audioPath, outDir string, resume bool) *Job {
	lease, scanLease, scanMeta, ok := acquireCueSlot("cue-split")
	if !ok {
		return nil
	}
	j := m.newJobEx("CUE 分割", "cue", true, func(j *Job) {
		j.addSlotLease(lease)
		attachScanLease(j, scanLease, scanMeta)
	})
	return scheduleTask(m, j, cueSplitTask{cuePath: cuePath, audioPath: audioPath, outDir: outDir, resume: resume})
}

// StartCueTag 启动一次「多 FILE cue 补标签 + 改名」。
//
// 不走分割：一轨一个文件的 cue 本来就是分好的，缺的只是标签和文件名。
// 补完的文件留在原目录，之后由「预览整理」按标签算路径入库。
func (m *Manager) StartCueTag(cuePath string) *Job {
	lease, scanLease, scanMeta, ok := acquireCueSlot("cue-tag")
	if !ok {
		return nil
	}
	j := m.newJobEx("CUE 补标签", "cue", true, func(j *Job) {
		j.addSlotLease(lease)
		attachScanLease(j, scanLease, scanMeta)
	})
	return scheduleTask(m, j, cueTagTask{cuePath: cuePath})
}

type cueSplitTask struct {
	cuePath, audioPath, outDir string
	resume                     bool
}

func (t cueSplitTask) Run(j *Job) {
	cuePath, audioPath, outDir, resume := t.cuePath, t.audioPath, t.outDir, t.resume
	defer j.ReleaseQueuedSlots()
	sh, err := cue.ParseFile(cuePath)
	if err != nil {
		j.LogP("error", "解析 cue 失败："+err.Error(), "cue_parse_failed", model.NoteParams{"detail": err.Error()})
		j.SetStatus("error")
		return
	}
	// 逐轨没写 PERFORMER 的，用专辑级歌手补——不然切出来的文件会缺歌手标签，
	// 整理时算不出艺人目录。
	for i := range sh.Tracks {
		if strings.TrimSpace(sh.Tracks[i].Artist) == "" {
			sh.Tracks[i].Artist = sh.Artist
		}
	}
	total := cue.ProbeDurationCtx(j.ctx, audioPath)
	if total <= 0 && !j.stopRequested() {
		j.LogC("warn", "探测不到整轨总时长：最后一轨会一直切到文件结尾", "cue_duration_unknown")
	}

	j.SetTotal(len(sh.Tracks))
	j.SetStageC("分割", "逐轨转成 FLAC（整轨 "+itoa(len(sh.Tracks))+" 轨）…", "cue_split_start", model.NoteParams{"n": len(sh.Tracks)})
	files, err := cue.Split(sh, audioPath, cue.SplitOptions{
		OutDir: outDir,
		Total:  total,
		Resume: resume,
		Ctx:    j.ctx,
		Progress: func(i, n int, name string) {
			j.Tick(i, name)
		},
	})
	sum := model.NoteParams{
		"tracks": len(sh.Tracks), "files": len(files), "out_dir": outDir,
		"album": sh.Album, "artist": sh.Artist,
	}
	j.SetSummary(sum)
	if err != nil {
		if errors.Is(err, cue.ErrCancelled) || j.stopRequested() {
			j.LogC("warn", "已取消或扫描槽位租约已失效：已切出的文件保留，未再继续转码", "cue_split_cancelled")
			j.SetStageC("已取消", "已取消，已切出 "+itoa(len(files))+" 个文件", "cue_split_cancelled", model.NoteParams{"n": len(files)})
			j.SetStatus("cancelled")
			return
		}
		j.LogP("error", err.Error(), "cue_split_error", model.NoteParams{"n": len(files), "detail": err.Error()})
		code, params := "cue_split_failed", model.NoteParams{"n": len(files), "detail": err.Error()}
		if ae, ok := core.AppErrorOf(err); ok && ae.Code != "" {
			code = ae.Code
			for k, v := range ae.Params {
				params[k] = v
			}
		}
		j.SetStageC("失败", "已切出 "+itoa(len(files))+" 个文件后中断："+err.Error(), code, params)
		j.SetStatus("error")
		return
	}
	j.SetStageC("完成", "已切出 "+itoa(len(files))+" 个文件到 "+outDir+
		"；源整轨与 cue 未删除，可在「预览整理」里按标签入库", "cue_split_done", model.NoteParams{"n": len(files), "dir": outDir})
	j.SetStatus("done")
}

type cueTagTask struct {
	cuePath string
}

func (t cueTagTask) Run(j *Job) {
	cuePath := t.cuePath
	defer j.ReleaseQueuedSlots()

	sh, err := cue.ParseFile(cuePath)
	if err != nil {
		j.LogP("error", "解析 cue 失败："+err.Error(), "cue_parse_failed", model.NoteParams{"detail": err.Error()})
		j.SetStatus("error")
		return
	}
	dir := filepath.Dir(cuePath)
	j.SetTotal(len(sh.Tracks))
	j.SetStageC("补标签", "按 cue 给 "+itoa(len(sh.Tracks))+" 个文件写标签并改名…", "cue_tag_start", model.NoteParams{"n": len(sh.Tracks)})

	results, err := cue.TagAndRename(sh, dir, cue.TagOptions{
		Progress:  func(i, n int, msg string) { j.Tick(i, msg) },
		Cancelled: j.stopRequested,
	})
	failed, renamed := 0, 0
	for _, r := range results {
		if r.Err != "" {
			failed++
			j.LogP("warn", "第 "+itoa(r.No)+" 轨："+r.Err, "cue_tag_track_failed", model.NoteParams{"track": r.No, "detail": r.Err})
		} else if r.Note != "" {
			j.LogP("warn", "第 "+itoa(r.No)+" 轨："+r.Note, "cue_tag_track_partial", model.NoteParams{"track": r.No, "detail": r.Note})
		}
		if r.New != r.Old && r.Err == "" {
			renamed++
		}
	}
	sum := model.NoteParams{
		"tracks": len(sh.Tracks), "renamed": renamed, "failed": failed,
		"dir": dir, "album": sh.Album, "artist": sh.Artist,
	}
	j.SetSummary(sum)
	if err != nil {
		if errors.Is(err, cue.ErrCancelled) || j.stopRequested() {
			j.LogC("warn", "已取消或扫描槽位租约已失效：已处理的文件保留，未再继续写标签", "cue_tag_cancelled")
			j.SetStageC("已取消", "已取消，已处理 "+itoa(len(results))+" 轨", "cue_tag_cancelled", model.NoteParams{"n": len(results)})
			j.SetStatus("cancelled")
			return
		}
		j.LogP("error", err.Error(), "cue_tag_error", model.NoteParams{"n": len(results), "detail": err.Error()})
		j.SetStageC("失败", "已处理 "+itoa(len(results))+" 轨后中断："+err.Error(), "cue_tag_failed", model.NoteParams{"n": len(results), "detail": err.Error()})
		j.SetStatus("error")
		return
	}
	if failed > 0 {
		j.SetStageC("完成（有失败）", "已处理 "+itoa(len(results))+" 轨，改名 "+itoa(renamed)+
			" 个，失败 "+itoa(failed)+" 个；源文件都在原目录，失败原因见日志", "cue_tag_done_partial", model.NoteParams{"n": len(results), "renamed": renamed, "failed": failed})
		j.SetStatus("done")
		return
	}
	j.SetStageC("完成", "已给 "+itoa(len(results))+" 个文件补好标签并改名（改名 "+
		itoa(renamed)+" 个）；文件仍在 "+dir+"，可在「预览整理」里按标签入库", "cue_tag_done", model.NoteParams{"n": len(results), "renamed": renamed, "dir": dir})
	j.SetStatus("done")
}
