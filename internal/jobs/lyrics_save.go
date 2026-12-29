package jobs

// 「使用这份歌词」任务步骤：写歌词文件、刷新来源标记、必要时按纯音乐处理。
// 原先在 httpapi 里，但它只操作 Job/fix/曲库，HTTP 只需起任务。

import (
	"fmt"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// lyricSaveQueueCap 是单曲歌词写入任务的入队上限（运行 + 排队）。
// 单曲写入本身很短，但重复点击或脚本可以把保存任务堆满队列，和检索类任务
// 一样必须在入队同一把锁里限流。
const lyricSaveQueueCap = 8

// StartLyricSave 创建并提交「使用这份歌词」任务。
// 返回 nil 表示同类任务排队已满，调用方按 429 提示。
func (m *Manager) StartLyricSave(id string, rec, base model.Track, hit *core.Candidate, dryRun bool, cfg LyricConfig, lyricOpt core.LyricWriteOptions) *Job {
	j := m.NewJob("写入歌词", "save")
	// 单曲写入只有一步：显式给 total，避免前端进度条长期为 0%。
	j.SetTotal(1)
	return m.submitTask(j, lyricSaveQueueCap, lyricSaveTask{
		id: id, rec: rec, base: base, hit: hit, dryRun: dryRun, cfg: cfg, lyricOpt: lyricOpt,
	})
}

// lyricSaveTask 是单曲歌词写入任务对 jobruntime.Task 的实现。
type lyricSaveTask struct {
	id        string
	rec, base model.Track
	hit       *core.Candidate
	dryRun    bool
	cfg       LyricConfig
	lyricOpt  core.LyricWriteOptions
}

func (t lyricSaveTask) Run(j *Job) {
	ApplyLyricSave(j, t.id, t.rec, t.base, t.hit, t.dryRun, t.cfg, t.lyricOpt)
}

// ApplyLyricSave 是一次「写入歌词」任务的完整步骤体。
func ApplyLyricSave(j *Job, id string, rec, base model.Track, hit *core.Candidate, dryRun bool, cfg LyricConfig, lyricOpt core.LyricWriteOptions) {
	raw := rec.Obj()
	path, lines, err := fix.SaveLyricWithOptions(raw, hit.Text, dryRun, lyricOpt, j.Logf)
	if err != nil {
		// 候选只有说明文字、没有时间轴时，不报任务失败，
		// 按纯音乐处理（标记 + 写占位歌词），避免用户点「使用这份歌词」只看到失败。
		if !core.ParseText(hit.Text).HasTimeline && strings.Contains(err.Error(), "没有时间轴") {
			ApplyNoTimelineLyric(j, id, rec, base, dryRun, cfg)
			return
		}
		j.Logf("ERROR", err.Error())
		j.SetStatus("error")
		return
	}
	j.LogP("info", fmt.Sprintf("%s：%s 写入 %d 行", rec.Name, hit.Source, lines), "lrc_written", model.NoteParams{"name": rec.Name, "source": hit.Source, "lines": lines})
	if !dryRun {
		// 歌词已经换成别的候选，来源标记必须跟着换：它记录的正是「当前这份正文
		// 有没有合入平台官方译文」。沿用上一份歌词的结论，会把换进来的原词当成
		// 「有官方译文」的强证据，一键整理就会按译文格式改写原词。
		trans := hit.Trans
		if _, err := CommitLyrics(LyricCommit{Track: model.TrackFromObj(raw), Base: base, Path: path, Config: cfg, SetTrans: &trans, Repo: j.tracks()}); err != nil {
			j.LogP("error", "歌词文件已写入，但曲库保存失败："+err.Error(), "lrc_db_save_failed", model.NoteParams{"detail": err.Error()})
			j.SetSummary(model.NoteParams{"error": "歌词文件已写入，但曲库保存失败"})
			j.SetStatus("error")
			return
		}
	}
	j.SetSummary(model.NoteParams{"applied": []interface{}{model.NoteParams{"id": id, "name": rec.Name,
		"details": fmt.Sprintf("%s → %d 行", hit.Source, lines)}}})
	j.Tick(1, "")
	j.SetStage("完成", fmt.Sprintf("已写入 %d 行", lines))
	j.SetStatus("done")
}

// ApplyNoTimelineLyric 处理「候选只有说明文字」：按纯音乐标记 + 写占位歌词。
// 阶段/日志/结果都带稳定 code，中文 msg 只作旧客户端兜底。
func ApplyNoTimelineLyric(j *Job, id string, rec, base model.Track, dryRun bool, cfg LyricConfig) {
	raw := rec.Obj()
	ok, code, msg, params := fix.SetFlag(raw, "instrumental", true, dryRun, j.Logf)
	if !ok {
		// 占位歌词写不进去（目录无写权限/文件被占用）必须按失败收尾：
		// 不清 lrc_trans、不落库，否则曲库记录会显示「已标记纯音乐并清理歌词问题」，
		// 磁盘上却既没有占位歌词、原来的错配歌词也还在，记录和文件完全脱节。
		j.LogP("error", fmt.Sprintf("%s：%s", rec.Name, msg), "inst_write_failed",
			model.NoteParams{"name": rec.Name})
		j.SetSummary(model.NoteParams{"error": msg})
		j.SetStageC("失败", msg, "inst_write_failed", model.NoteParams{"name": rec.Name})
		j.SetStatus("error")
		return
	}
	if !dryRun {
		// 换成占位歌词后，原来的「有官方译文」不再成立：来源标记跟着清掉，
		// 否则下次扫描会拿它当依据，把占位歌词误报成双语未整理。
		if _, err := CommitLyrics(LyricCommit{Track: model.TrackFromObj(raw), Base: base, Config: cfg, ClearTrans: true, Repo: j.tracks()}); err != nil {
			j.LogP("error", "占位歌词已写入，但曲库保存失败："+err.Error(), "lrc_placeholder_db_save_failed", model.NoteParams{"detail": err.Error()})
			j.SetSummary(model.NoteParams{"error": "占位歌词已写入，但曲库保存失败"})
			j.SetStatus("error")
			return
		}
	}
	j.LogP("warn", fmt.Sprintf("%s：%s", rec.Name, msg), "lrc_no_timeline_instrumental",
		model.NoteParams{"name": rec.Name})
	j.SetSummary(model.NoteParams{"applied": []interface{}{model.NoteParams{
		"id": id, "name": rec.Name,
		// details 是中文兜底（旧前端）；带 reason_code 时新前端按码本地化。
		"details":     "候选没有时间轴，已按纯音乐处理",
		"reason_code": code, "reason_params": params}}})
	j.Tick(1, "")
	j.SetStageC("完成", "候选没有时间轴，已按纯音乐处理", "lrc_no_timeline_instrumental", model.NoteParams{})
	j.SetStatus("done")
}
