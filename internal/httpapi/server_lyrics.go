package httpapi

// 歌词相关路由：读取/编辑/保存/偏移与歌词预览。

import (
	"net/http"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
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

func (s *Server) lyrics(r *http.Request) (httpkit.Response, error) {
	rec, err := s.trackByIDError(r, r.URL.Query().Get("track"), lyricsPathOutsideMsg)
	if err != nil {
		return httpkit.Response{}, err
	}
	doc := lyrics.Read(rec.LrcPath)
	sum := lyrics.Summarize(doc, rec.Duration)
	// 可调区间给前端直接画偏移输入框的上下限，避免前端自己算一套口径。
	rng := sum.OffsetRange
	return httpkit.Response{Body: lyricsResponse{
		Lines: sum.Lines, Plain: sum.Plain, Encoding: sum.Encoding,
		Raw: sum.Raw, Bilingual: sum.Bilingual, Meta: sum.Meta,
		Duration:    sum.Duration,
		OffsetRange: lyricsOffsetRangeView{MinMS: rng.MinMS, MaxMS: rng.MaxMS, MaxKnown: rng.MaxKnown},
		Play:        lyricsPlayInfo(rec), Track: rec.Name,
	}}, nil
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

// 歌词编辑/保存/偏移响应类型归 app，HTTP 保留旧名别名以兼容包内测试与映射。
type lrcInfoView = app.LrcInfoView
type lrcStatsView = app.LrcStatsView
type lyricsTrackNameView = app.LyricsTrackNameView
type lyricsPreviewTrackView = app.LyricsPreviewTrackView
type lrcEditResponse = app.LrcEditResponse
type lrcSaveResponse = app.LrcSaveResponse
type lyricsOffsetMessageParams = app.LyricsOffsetMessageParams
type lrcOffsetResponse = app.LrcOffsetResponse
type lyricsPreviewResponse = app.LyricsPreviewResponse

func (s *Server) lrcEdit(r *http.Request) (httpkit.Response, error) {
	track, err := s.trackByIDError(r, r.URL.Query().Get("track_id"), lyricsPathOutsideMsg)
	if err != nil {
		return httpkit.Response{}, err
	}
	return httpkit.Response{Body: s.App.LyricsEdit(track, GatewayViewer(r))}, nil
}

func (s *Server) lrcSave(r *http.Request) (httpkit.Response, error) {
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	if err := boolFieldsError(body, "dry_run"); err != nil {
		return httpkit.Response{}, err
	}
	id := core.Str(body["id"])
	text := core.Str(body["text"])
	dryRun := true
	if b, ok := body["dry_run"].(bool); ok {
		dryRun = b
	}
	track, err := s.trackByIDError(r, id, lyricsPathOutsideMsg)
	if err != nil {
		return httpkit.Response{}, err
	}
	resp, uerr := s.App.SaveLyrics(track, text, dryRun, s.lyricsCommit())
	if uerr != nil {
		return httpkit.Response{}, useCaseError(uerr)
	}
	return httpkit.Response{Body: resp}, nil
}

// lyricRuntimeConfigSnapshot 是只读落库路径的窄读取：不携带请求级 bi 覆盖，
// 直接取类型化快照字段，避免为一次歌词复检深拷贝整份配置。
func lyricRuntimeConfigSnapshot(cfg *store.Config) jobs.LyricConfig {
	if cfg == nil {
		return jobs.LyricConfig{}
	}
	return jobs.LyricConfig{WriteInstrumentalLRC: cfg.WriteInstrumentalLRC}
}

// lyricsCommit 把歌词写盘后的复检与曲库保存交给任务运行时。
func (s *Server) lyricsCommit() app.LyricsCommitFunc {
	return func(rec, base model.Track, target, text string) error {
		_, err := jobs.CommitLyrics(jobs.LyricCommit{Track: rec, Base: base, Path: target,
			Config: lyricRuntimeConfigSnapshot(store.LoadConfigSnapshot()), EditedAt: true, ApplyManual: true, Repo: s.repo()})
		return err
	}
}

func (s *Server) lrcOffset(r *http.Request) (httpkit.Response, error) {
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	offsetMS, uerr := app.ParseLyricsOffsetMS(body["offset_ms"])
	if uerr != nil {
		return httpkit.Response{}, useCaseError(uerr)
	}
	track, err := s.trackByIDError(r, core.Str(body["id"]), lyricsPathOutsideMsg)
	if err != nil {
		return httpkit.Response{}, err
	}
	resp, uerr := s.App.OffsetLyrics(track, offsetMS, s.lyricsCommit())
	if uerr != nil {
		return httpkit.Response{}, useCaseError(uerr)
	}
	return httpkit.Response{Body: resp}, nil
}

func (s *Server) preview(r *http.Request) (httpkit.Response, error) {
	track, err := s.trackByIDError(r, r.URL.Query().Get("track_id"), lyricsPathOutsideMsg)
	if err != nil {
		return httpkit.Response{}, err
	}
	return httpkit.Response{Body: s.App.LyricsPreview(track)}, nil
}

// registerLyricRoutes routes: 候选检索/写入、试听预览与歌词编辑。
func (s *Server) registerLyricRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/candidates", RequireAuth(httpkit.Handle(s.candidates)))
	mux.HandleFunc("/api/candidates/save", RequireAuth(httpkit.Handle(s.candidatesSave)))
	mux.HandleFunc("/api/preview", RequireAuth(httpkit.Handle(s.preview)))
	mux.HandleFunc("/api/lrc/edit", RequireAuth(httpkit.Handle(s.lrcEdit)))
	mux.HandleFunc("/api/lrc/save", RequireAuth(httpkit.Handle(s.lrcSave)))
	mux.HandleFunc("/api/lrc/offset", RequireAuth(httpkit.Handle(s.lrcOffset)))
	mux.HandleFunc("/api/lyrics", RequireAuth(httpkit.Handle(s.lyrics)))
}
