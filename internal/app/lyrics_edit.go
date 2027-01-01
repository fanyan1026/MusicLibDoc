package app

// 歌词编辑保存、整体偏移与预览读取用例。
// HTTP 只负责鉴权、参数解码、曲目查找与响应编码；文件写入与曲库复检编排在这里完成。

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/lyrics"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type LrcInfoView struct {
	Encoding     string `json:"encoding"`
	NeedsConvert bool   `json:"needs_convert"`
}

type LrcStatsView struct {
	Lines      int                    `json:"lines"`
	BadLines   int                    `json:"bad_lines"`
	BadSamples []lyrics.BadLineSample `json:"bad_samples"`
}

type LyricsTrackNameView struct {
	Name string `json:"name"`
}

type LyricsPreviewTrackView struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

type LrcEditResponse struct {
	Track   LyricsTrackNameView `json:"track"`
	Text    string              `json:"text"`
	Path    string              `json:"path,omitempty"`
	LrcInfo LrcInfoView         `json:"lrc_info"`
	Stats   LrcStatsView        `json:"stats"`
}

type LrcSaveResponse struct {
	OK          bool   `json:"ok"`
	Message     string `json:"message"`
	MessageCode string `json:"message_code"`
	DryRun      bool   `json:"dry_run"`
	Lines       int    `json:"lines"`
	Bytes       int    `json:"bytes"`
	Path        string `json:"path"`
}

type LyricsOffsetMessageParams struct {
	Offset string `json:"offset"`
}

type LrcOffsetResponse struct {
	OK            bool                      `json:"ok"`
	Message       string                    `json:"message"`
	MessageCode   string                    `json:"message_code"`
	MessageParams LyricsOffsetMessageParams `json:"message_params"`
	OffsetMS      int                       `json:"offset_ms"`
	Folded        bool                      `json:"folded"`
	Lines         int                       `json:"lines"`
	Path          string                    `json:"path"`
	Warning       string                    `json:"warning,omitempty"`
	WarningCode   string                    `json:"warning_code,omitempty"`
}

type LyricsPreviewResponse struct {
	Track   LyricsPreviewTrackView `json:"track"`
	LRC     string                 `json:"lrc"`
	LrcInfo LrcInfoView            `json:"lrc_info"`
}

// LyricsCommitFunc 把「歌词已写盘」后的复检/入库交给任务运行时，app 不反向依赖 jobs。
type LyricsCommitFunc func(rec, base model.Track, target, text string) error

// LyricsEdit 读取曲目歌词供编辑器展示；访客不返回本地路径。
func (s *LyricsService) LyricsEdit(track model.Track, viewer bool) LrcEditResponse {
	path := track.LrcPath
	doc := lyrics.Read(path)
	text := doc.Text
	badLines, samples := lyrics.BadLineStats(text, 20)
	resp := LrcEditResponse{
		Track: LyricsTrackNameView{Name: track.Name}, Text: text, Path: path,
		LrcInfo: LrcInfoView{Encoding: doc.Encoding, NeedsConvert: doc.NeedsConvert},
		Stats:   LrcStatsView{Lines: lyrics.LineCount(text), BadLines: badLines, BadSamples: samples},
	}
	if viewer {
		resp.Path = ""
	}
	return resp
}

// LyricsPreview 返回只读歌词预览。
func (s *LyricsService) LyricsPreview(track model.Track) LyricsPreviewResponse {
	doc := lyrics.Read(track.LrcPath)
	return LyricsPreviewResponse{
		Track:   LyricsPreviewTrackView{Name: track.Name, Title: track.Title},
		LRC:     doc.Text,
		LrcInfo: LrcInfoView{Encoding: doc.Encoding, NeedsConvert: doc.NeedsConvert},
	}
}

// SaveLyrics 校验、写盘（默认预检不写）并触发曲库复检。
func (s *LyricsService) SaveLyrics(track model.Track, text string, dryRun bool, commit LyricsCommitFunc) (LrcSaveResponse, *UseCaseError) {
	base := track.Clone()
	var textOK bool
	text, textOK = lyrics.NormalizeSaveText(text)
	if !textOK {
		return LrcSaveResponse{}, &UseCaseError{Status: 400, Code: "lyrics_text_empty", Message: "歌词内容为空，已拒绝写入空文件"}
	}
	target := lyrics.TargetPath(track)
	if uerr := checkLyricsPathPolicy(track, target); uerr != nil {
		return LrcSaveResponse{}, uerr
	}
	lines := lyrics.LineCount(text)
	if dryRun {
		if uerr := lyricsTargetTooLargeError(target); uerr != nil {
			return LrcSaveResponse{}, uerr
		}
	}
	if !dryRun {
		if uerr := writeAndCommitLyrics(track, base, text, target, commit); uerr != nil {
			return LrcSaveResponse{}, uerr
		}
	}
	msg, code := "歌词已保存", "lyrics_saved"
	if dryRun {
		// dry_run 默认开启：不写盘就不能回“已保存”，否则漏传参数的调用方
		// 会以为文件已经落盘。
		msg, code = "预检通过，未写盘", "lyrics_dry_run_precheck"
	}
	return LrcSaveResponse{
		OK: true, Message: msg, MessageCode: code, DryRun: dryRun,
		Lines: lines, Bytes: len([]byte(text)), Path: target,
	}, nil
}

// ParseLyricsOffsetMS 校验请求里的 offset_ms 是 -3600000..3600000 的整数。
func (s *LyricsService) ParseOffsetMS(raw any) (int, *UseCaseError) {
	v, ok := raw.(float64)
	if !ok || v < -3600000 || v > 3600000 || v != float64(int(v)) {
		return 0, &UseCaseError{Status: 400, Code: "lyrics_offset_invalid", Message: "offset_ms 必须是 -3600000 到 3600000 之间的整数"}
	}
	return int(v), nil
}

// OffsetLyrics 读取歌词、校验并折算整体时间轴偏移，再写盘并触发曲库复检。
func (s *LyricsService) OffsetLyrics(track model.Track, offsetMS int, commit LyricsCommitFunc) (LrcOffsetResponse, *UseCaseError) {
	base := track.Clone()
	target := track.LrcPath
	if target == "" {
		return LrcOffsetResponse{}, &UseCaseError{Status: 400, Code: "track_lyrics_missing", Message: "这首曲目还没有可调整的歌词文件"}
	}
	if offsetMS == 0 {
		return LrcOffsetResponse{}, &UseCaseError{Status: 400, Code: "lyrics_offset_no_change", Message: "偏移量为 0，歌词未改动"}
	}
	if uerr := checkLyricsPathPolicy(track, target); uerr != nil {
		return LrcOffsetResponse{}, uerr
	}
	// 路径锁覆盖「读-校验-写-落库」整段，与保存/任务路径互斥。
	unlock := store.LockPath(target)
	defer unlock()
	raw, err := core.ReadRaw(target)
	if err != nil {
		err = core.NewDetailError("lrc_read_io", err, model.NoteParams{"path": filepath.Base(target), "detail": err.Error()})
		return LrcOffsetResponse{}, &UseCaseError{Status: 500, Code: "lyrics_read_failed", Message: "读取歌词失败：" + err.Error(), Params: model.NoteParams(core.DetailParams(err))}
	}
	text := core.DetectEncoding(raw).Text
	check := lyrics.CheckOffset(text, track.Duration, offsetMS)
	if !check.Feasible {
		return LrcOffsetResponse{}, offsetCheckUseCaseError(check, offsetMS)
	}
	text = lyrics.FoldOffset(text, offsetMS)
	if uerr := writeLockedAndCommitLyrics(track, base, text, target, commit); uerr != nil {
		return LrcOffsetResponse{}, uerr
	}
	return offsetSavedResponse(check, offsetMS, text, target), nil
}

// checkLyricsPathPolicy 在服务层兜底复核音频与歌词目标仍在音乐目录内；
// 尤其是 LrcPath 为空时推导出的同目录 .lrc 可能已被外部替换成符号链接。
func checkLyricsPathPolicy(track model.Track, target string) *UseCaseError {
	policy := store.LoadRootPolicy()
	if !policy.CheckLoose(track.Path).Allow || !policy.CheckLoose(target).Allow {
		return &UseCaseError{Status: 403, Code: "track_path_outside_library", Message: "曲目或歌词路径不在音乐目录内"}
	}
	return nil
}

func writeAndCommitLyrics(rec, base model.Track, text, target string, commit LyricsCommitFunc) *UseCaseError {
	// 同一个 .lrc 被两个请求/任务同时保存时会互相覆盖；写盘 + 复检 + 落库
	// 全程按目标路径串行。
	unlock := store.LockPath(target)
	defer unlock()
	return writeLockedAndCommitLyrics(rec, base, text, target, commit)
}

func writeLockedAndCommitLyrics(rec, base model.Track, text, target string, commit LyricsCommitFunc) *UseCaseError {
	if uerr := lyricsTargetTooLargeError(target); uerr != nil {
		return uerr
	}
	// 用户在编辑器里整份覆盖的是自己校对过的内容：覆盖前留一份 .bak，
	// 与自动补轴/批量重下走同一套「留底再写」口径。
	if err := fix.WriteTextWithBackupLocked(target, text); err != nil {
		return &UseCaseError{Status: 500, Code: "lyrics_write_failed", Message: "写入失败：" + err.Error(), Params: model.NoteParams(core.DetailParams(err))}
	}
	if commit != nil {
		if err := commit(rec, base, target, text); err != nil {
			return &UseCaseError{Status: 500, Code: "lyrics_saved_index_failed", Message: "歌词文件已写入，但曲库保存失败：" + err.Error(), Params: model.NoteParams(core.DetailParams(err))}
		}
	}
	return nil
}

// lyricsTargetTooLargeError 拒绝覆盖已存在且超过读取上限的歌词文件。
// 编辑器超限时读到的是空正文，如果不拦住保存，会把原大文件整份覆盖掉。
func lyricsTargetTooLargeError(target string) *UseCaseError {
	st, err := os.Stat(target)
	if err != nil || st.IsDir() || st.Size() <= lyrics.MaxDocumentBytes {
		return nil
	}
	msg := fmt.Sprintf("现有歌词文件超过 %d MiB 读取上限，已拒绝覆盖", lyrics.MaxDocumentBytes>>20)
	return &UseCaseError{
		Status:  413,
		Code:    "lyrics_write_failed",
		Message: "写入失败：" + msg,
		Params:  model.NoteParams(core.DetailTextParams(msg)),
	}
}

// offsetSavedResponse 构造偏移成功响应；时长未知时附加“上界未校验”提示。
func offsetSavedResponse(check lyrics.OffsetCheck, offsetMS int, text, target string) LrcOffsetResponse {
	offLabel := lyrics.OffsetLabel(offsetMS)
	resp := LrcOffsetResponse{
		OK: true, Message: "偏移已写入时间戳（" + offLabel + " 秒）",
		MessageCode: "lyrics_offset_saved", MessageParams: LyricsOffsetMessageParams{Offset: offLabel},
		OffsetMS: offsetMS, Folded: true, Lines: lyrics.LineCount(text), Path: target,
	}
	if !check.UpperKnown {
		// 时长没探测出来：只知道下界，往后推多远算越界无从判断。不拦，
		// 但必须明说——否则用户会以为上界已被校验过。
		resp.Warning = "时长未探测，上界无法校验；请试听确认末句仍在歌内"
		resp.WarningCode = "lyrics_offset_upper_unknown"
	}
	return resp
}

// offsetCheckUseCaseError 把歌词偏移校验失败映射成用例错误。
func offsetCheckUseCaseError(check lyrics.OffsetCheck, offsetMS int) *UseCaseError {
	if check.Reason == "no_timeline" {
		return &UseCaseError{Status: 400, Code: "lyrics_offset_no_timeline", Message: "歌词没有时间轴，无法整体偏移"}
	}
	minLabel, maxLabel := lyrics.OffsetLabel(check.MinMS), lyrics.OffsetLabel(check.MaxMS)
	return &UseCaseError{
		Status: 400, Code: "lyrics_offset_infeasible",
		Message: fmt.Sprintf("偏移超出可调范围（%s ~ %s）", minLabel, maxLabel),
		Params: model.NoteParams{
			"min": minLabel, "max": maxLabel, "min_ms": check.MinMS, "max_ms": check.MaxMS,
			"max_known": check.UpperKnown, "offset_ms": offsetMS,
		},
	}
}
