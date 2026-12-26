package httpapi

// 歌词相关路由：读取/编辑/保存/偏移与歌词预览。

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/lyrics"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/playback"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type lyricsOffsetRangeView struct {
	MinMS    int  `json:"min_ms"`
	MaxMS    int  `json:"max_ms"`
	MaxKnown bool `json:"max_known"`
}

type lyricsPlayInfoView struct {
	SampleRate    *int `json:"sample_rate"`
	Bits          *int `json:"bits"`
	Channels      *int `json:"channels"`
	Fix           bool `json:"fix"`
	Transcode     bool `json:"transcode"`
	DSD           bool `json:"dsd,omitempty"`
	FFmpegMissing bool `json:"ffmpeg_missing,omitempty"`
}

type lyricsResponse struct {
	Lines       []lyrics.PlayLine     `json:"lines"`
	Plain       []lyrics.PlayLine     `json:"plain"`
	Encoding    string                `json:"encoding"`
	Raw         string                `json:"raw"`
	Bilingual   int                   `json:"bilingual"`
	Meta        map[string]string     `json:"meta"`
	Duration    float64               `json:"duration"`
	OffsetRange lyricsOffsetRangeView `json:"offset_range"`
	Play        lyricsPlayInfoView    `json:"play"`
	Track       string                `json:"track"`
}

func (s *Server) handleLyrics(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lyricsTrack(w, r)
	if !ok {
		return
	}
	doc := lyrics.Read(rec.LrcPath)
	sum := lyrics.Summarize(doc, rec.Duration)
	// 可调区间给前端直接画偏移输入框的上下限，避免前端自己算一套口径。
	rng := sum.OffsetRange
	WriteJSON(w, 200, lyricsResponse{
		Lines: sum.Lines, Plain: sum.Plain, Encoding: sum.Encoding,
		Raw: sum.Raw, Bilingual: sum.Bilingual, Meta: sum.Meta,
		Duration:    sum.Duration,
		OffsetRange: lyricsOffsetRangeView{MinMS: rng.MinMS, MaxMS: rng.MaxMS, MaxKnown: rng.MaxKnown},
		Play:        lyricsPlayInfo(rec), Track: rec.Name,
	})
}

// lyricsTrack 取出曲目并校验路径边界与 ACL，返回 false 表示已回写错误响应。
func (s *Server) lyricsTrack(w http.ResponseWriter, r *http.Request) (model.Track, bool) {
	id := r.URL.Query().Get("track")
	track, found := s.repo().GetTrack(id)
	if !found {
		WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
		return model.Track{}, false
	}
	// 与 1.8.38 app.py 的 _track_or_err 一致：只允许曲库里的音乐目录内文件
	if !s.repo().LrcPathOK(track) {
		WriteErrC(w, 403, "track_path_outside_library", "曲目或歌词路径不在音乐目录内", nil)
		return model.Track{}, false
	}
	if !TrackACLAllows(r, track) {
		WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
		return model.Track{}, false
	}
	return track, true
}

// lyricsPlayInfo 汇总播放端要的采样信息与是否需要转码/修封面。
func lyricsPlayInfo(rec model.Track) lyricsPlayInfoView {
	path := rec.Path
	audio := audioProber.Probe(path)
	play := lyricsPlayInfoView{}
	if audio.SampleRate != 0 {
		v := audio.SampleRate
		play.SampleRate = &v
	}
	if audio.Bits != 0 {
		v := audio.Bits
		play.Bits = &v
	}
	if audio.Channels != 0 {
		v := audio.Channels
		play.Channels = &v
	}
	isFlac := strings.EqualFold(filepath.Ext(path), ".flac")
	if isFlac && playback.BadPicture(path) {
		play.Fix = true
	}
	isDSD := strings.EqualFold(filepath.Ext(path), ".dsf") ||
		strings.EqualFold(filepath.Ext(path), ".dff")
	switch {
	case isDSD:
		play.DSD = true
		if findFFmpeg() == "" {
			play.FFmpegMissing = true
		} else {
			play.Transcode = true
		}
	case playback.NeedsTranscode(audio) && findFFmpeg() != "":
		play.Transcode = true
	}
	return play
}

type lrcInfoView struct {
	Encoding     string `json:"encoding"`
	NeedsConvert bool   `json:"needs_convert"`
}

type lrcStatsView struct {
	Lines      int                    `json:"lines"`
	BadLines   int                    `json:"bad_lines"`
	BadSamples []lyrics.BadLineSample `json:"bad_samples"`
}

type lyricsTrackNameView struct {
	Name string `json:"name"`
}

type lyricsPreviewTrackView struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

type lrcEditResponse struct {
	Track   lyricsTrackNameView `json:"track"`
	Text    string              `json:"text"`
	Path    string              `json:"path,omitempty"`
	LrcInfo lrcInfoView         `json:"lrc_info"`
	Stats   lrcStatsView        `json:"stats"`
}

type lrcSaveResponse struct {
	OK          bool   `json:"ok"`
	Message     string `json:"message"`
	MessageCode string `json:"message_code"`
	DryRun      bool   `json:"dry_run"`
	Lines       int    `json:"lines"`
	Bytes       int    `json:"bytes"`
	Path        string `json:"path"`
}

type lyricsOffsetMessageParams struct {
	Offset string `json:"offset"`
}

type lrcOffsetResponse struct {
	OK            bool                      `json:"ok"`
	Message       string                    `json:"message"`
	MessageCode   string                    `json:"message_code"`
	MessageParams lyricsOffsetMessageParams `json:"message_params"`
	OffsetMS      int                       `json:"offset_ms"`
	Folded        bool                      `json:"folded"`
	Lines         int                       `json:"lines"`
	Path          string                    `json:"path"`
	Warning       string                    `json:"warning,omitempty"`
	WarningCode   string                    `json:"warning_code,omitempty"`
}

type lyricsPreviewResponse struct {
	Track   lyricsPreviewTrackView `json:"track"`
	LRC     string                 `json:"lrc"`
	LrcInfo lrcInfoView            `json:"lrc_info"`
}

func (s *Server) handleLrcEdit(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("track_id")
	track, found := s.repo().GetTrack(id)
	if !found {
		WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
		return
	}
	if !s.repo().LrcPathOK(track) {
		WriteErrC(w, 403, "track_path_outside_library", "曲目或歌词路径不在音乐目录内", nil)
		return
	}
	if !TrackACLAllows(r, track) {
		WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
		return
	}
	path := track.LrcPath
	doc := lyrics.Read(path)
	text := doc.Text
	badLines, samples := lyrics.BadLineStats(text, 20)
	resp := lrcEditResponse{Track: lyricsTrackNameView{Name: track.Name}, Text: text, Path: path,
		LrcInfo: lrcInfoView{Encoding: doc.Encoding, NeedsConvert: doc.NeedsConvert},
		Stats:   lrcStatsView{Lines: lyrics.LineCount(text), BadLines: badLines, BadSamples: samples}}
	if GatewayViewer(r) {
		resp.Path = ""
	}
	WriteJSON(w, 200, resp)
}

func (s *Server) handleLrcSave(w http.ResponseWriter, r *http.Request) {
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	if !requireBoolFields(w, body, "dry_run") {
		return
	}
	id := core.Str(body["id"])
	text := core.Str(body["text"])
	dryRun := true
	if b, ok := body["dry_run"].(bool); ok {
		dryRun = b
	}
	track, found := s.repo().GetTrack(id)
	if !found {
		WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
		return
	}
	base := track.Clone()
	if !s.repo().LrcPathOK(track) {
		WriteErrC(w, 403, "track_path_outside_library", "曲目或歌词路径不在音乐目录内", nil)
		return
	}
	if !TrackACLAllows(r, track) {
		WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
		return
	}
	var textOK bool
	text, textOK = lyrics.NormalizeSaveText(text)
	if !textOK {
		// 空文本会把 .lrc 写成 0 字节，而 lrc_path 一旦指过去，扫描只会判成
		// “无时间轴”而不是“没有歌词”，自动补歌词也会当它已存在。宁可拒绝。
		WriteErrC(w, 400, "lyrics_text_empty", "歌词内容为空，已拒绝写入空文件", nil)
		return
	}
	target := lyrics.TargetPath(track)
	lines := lyrics.LineCount(text)
	if !dryRun && !s.commitLrcSave(w, track, base, text, target) {
		return
	}
	msg, code := "歌词已保存", "lyrics_saved"
	if dryRun {
		// dry_run 默认开启：不写盘就不能回“已保存”，否则漏传参数的调用方
		// 会以为文件已经落盘。
		msg, code = "预检通过，未写盘", "lyrics_dry_run_precheck"
	}
	WriteJSON(w, 200, lrcSaveResponse{OK: true, Message: msg, MessageCode: code, DryRun: dryRun,
		Lines: lines, Bytes: len([]byte(text)), Path: target})
}

// lyricRuntimeConfig 从完整配置中抽出歌词复检/落库所需的两项。
func lyricRuntimeConfig(cfg map[string]any) jobs.LyricConfig {
	writeInst, _ := cfg["write_instrumental_lrc"].(bool)
	return jobs.LyricConfig{Bi: core.Str(cfg["bi"]), WriteInstrumentalLRC: writeInst}
}

// commitLrcSave 把歌词文本写进 .lrc 并落库。失败时已经回写好错误响应，
// 返回 false 让调用方直接结束。
func (s *Server) commitLrcSave(w http.ResponseWriter, rec, base model.Track, text, target string) bool {
	// 同一个 .lrc 被两个请求/任务同时保存时会互相覆盖；写盘 + 复检 + 落库
	// 全程按目标路径串行，和 writeAudioTagsWithCover 用的是同一把路径锁。
	unlock := store.LockPath(target)
	defer unlock()
	// 用户在编辑器里整份覆盖的是自己校对过的内容：覆盖前留一份 .bak，
	// 与自动补轴/批量重下走同一套「留底再写」口径。
	if err := fix.WriteTextWithBackupLocked(target, text); err != nil {
		WriteErrC(w, 500, "lyrics_write_failed", "写入失败："+err.Error(), causeDetail(err))
		return false
	}
	if _, err := jobs.CommitLyrics(jobs.LyricCommit{Track: rec, Base: base, Path: target,
		Config: lyricRuntimeConfig(store.LoadConfig()), EditedAt: true, ApplyManual: true, Repo: s.repo()}); err != nil {
		WriteErrC(w, 500, "lyrics_saved_index_failed", "歌词文件已写入，但曲库保存失败："+err.Error(), causeDetail(err))
		return false
	}
	return true
}

func (s *Server) handleLrcOffset(w http.ResponseWriter, r *http.Request) {
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	offsetValue, ok := body["offset_ms"].(float64)
	if !ok || offsetValue < -3600000 || offsetValue > 3600000 || offsetValue != float64(int(offsetValue)) {
		WriteErrC(w, 400, "lyrics_offset_invalid", "offset_ms 必须是 -3600000 到 3600000 之间的整数", nil)
		return
	}
	track, found := s.repo().GetTrack(core.Str(body["id"]))
	if !found {
		WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
		return
	}
	base := track.Clone()
	if !s.repo().LrcPathOK(track) {
		WriteErrC(w, 403, "track_path_outside_library", "曲目或歌词路径不在音乐目录内", nil)
		return
	}
	if !TrackACLAllows(r, track) {
		WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
		return
	}
	target := track.LrcPath
	if target == "" {
		WriteErrC(w, 400, "track_lyrics_missing", "这首曲目还没有可调整的歌词文件", nil)
		return
	}
	offsetMS := int(offsetValue)
	if offsetMS == 0 {
		WriteErrC(w, 400, "lyrics_offset_no_change", "偏移量为 0，歌词未改动", nil)
		return
	}
	unlock := store.LockPath(target)
	defer unlock()
	raw, err := os.ReadFile(target) // #nosec G304 G703 -- 前面 TrackLrcPathOK(rec) 已校验歌词路径在授权音乐目录内
	if err != nil {
		err = core.NewDetailError("lrc_read_io", err, model.NoteParams{"path": filepath.Base(target), "detail": err.Error()})
		WriteErrC(w, 500, "lyrics_read_failed", "读取歌词失败："+err.Error(), causeDetail(err))
		return
	}
	text := core.DetectEncoding(raw).Text
	check := lyrics.CheckOffset(text, track.Duration, offsetMS)
	if !check.Feasible {
		writeOffsetCheckError(w, check, offsetMS)
		return
	}
	text = lyrics.FoldOffset(text, offsetMS)
	if !s.commitLrcOffset(w, track, base, text, target) {
		return
	}
	writeOffsetSaved(w, check, offsetMS, text, target)
}

// writeOffsetSaved 回写偏移成功响应；时长未知时附加“上界未校验”提示。
func writeOffsetSaved(w http.ResponseWriter, check lyrics.OffsetCheck, offsetMS int, text, target string) {
	offLabel := lyrics.OffsetLabel(offsetMS)
	resp := lrcOffsetResponse{OK: true, Message: "偏移已写入时间戳（" + offLabel + " 秒）",
		MessageCode: "lyrics_offset_saved", MessageParams: lyricsOffsetMessageParams{Offset: offLabel},
		OffsetMS: offsetMS, Folded: true, Lines: lyrics.LineCount(text), Path: target}
	if !check.UpperKnown {
		// 时长没探测出来：只知道下界，往后推多远算越界无从判断。不拦，
		// 但必须明说——否则用户会以为上界已被校验过。
		resp.Warning = "时长未探测，上界无法校验；请试听确认末句仍在歌内"
		resp.WarningCode = "lyrics_offset_upper_unknown"
	}
	WriteJSON(w, 200, resp)
}

// writeOffsetCheckError 把歌词偏移校验失败映射成 HTTP 错误。
func writeOffsetCheckError(w http.ResponseWriter, check lyrics.OffsetCheck, offsetMS int) {
	if check.Reason == "no_timeline" {
		WriteErrC(w, 400, "lyrics_offset_no_timeline", "歌词没有时间轴，无法整体偏移", nil)
		return
	}
	minLabel, maxLabel := lyrics.OffsetLabel(check.MinMS), lyrics.OffsetLabel(check.MaxMS)
	WriteErrC(w, 400, "lyrics_offset_infeasible",
		fmt.Sprintf("偏移超出可调范围（%s ~ %s）", minLabel, maxLabel),
		model.NoteParams{"min": minLabel, "max": maxLabel, "min_ms": check.MinMS, "max_ms": check.MaxMS,
			"max_known": check.UpperKnown, "offset_ms": offsetMS})
}

// commitLrcOffset 把折算后的时间轴写回文件并落库；失败时已回写错误响应。
func (s *Server) commitLrcOffset(w http.ResponseWriter, rec, base model.Track, text, target string) bool {
	// 路径锁由 handleLrcOffset 在读取/折算前持有，覆盖“读-算-写”整段；
	// 这里不能再锁一次，否则同一 goroutine 会自锁。
	if err := fix.WriteTextWithBackupLocked(target, text); err != nil {
		WriteErrC(w, 500, "lyrics_write_failed", "写入失败："+err.Error(), causeDetail(err))
		return false
	}
	if _, err := jobs.CommitLyrics(jobs.LyricCommit{Track: rec, Base: base, Path: target,
		Config: lyricRuntimeConfig(store.LoadConfig()), EditedAt: true, ApplyManual: true, Repo: s.repo()}); err != nil {
		WriteErrC(w, 500, "lyrics_saved_index_failed", "歌词文件已写入，但曲库保存失败："+err.Error(), causeDetail(err))
		return false
	}
	return true
}

func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("track_id")
	track, found := s.repo().GetTrack(id)
	if !found {
		WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
		return
	}
	if !s.repo().LrcPathOK(track) {
		WriteErrC(w, 403, "track_path_outside_library", "曲目或歌词路径不在音乐目录内", nil)
		return
	}
	if !TrackACLAllows(r, track) {
		WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
		return
	}
	doc := lyrics.Read(track.LrcPath)
	WriteJSON(w, 200, lyricsPreviewResponse{
		Track:   lyricsPreviewTrackView{Name: track.Name, Title: track.Title},
		LRC:     doc.Text,
		LrcInfo: lrcInfoView{Encoding: doc.Encoding, NeedsConvert: doc.NeedsConvert},
	})
}

// registerLyricRoutes routes: 候选检索/写入、试听预览与歌词编辑。
func (s *Server) registerLyricRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/candidates", RequireAuth(s.handleCandidates))
	mux.HandleFunc("/api/candidates/save", RequireAuth(s.handleCandidatesSave))
	mux.HandleFunc("/api/preview", RequireAuth(s.handlePreview))
	mux.HandleFunc("/api/lrc/edit", RequireAuth(s.handleLrcEdit))
	mux.HandleFunc("/api/lrc/save", RequireAuth(s.handleLrcSave))
	mux.HandleFunc("/api/lrc/offset", RequireAuth(s.handleLrcOffset))
	mux.HandleFunc("/api/lyrics", RequireAuth(s.handleLyrics))
}
