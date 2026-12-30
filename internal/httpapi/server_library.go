package httpapi

// 曲库域入口：整库视图、单张专辑、全部曲目、单曲，以及曲目标记读写。
// 视图投影与缓存在 internal/app，这里只做参数解析、错误码映射与响应写出。

import (
	"errors"
	"github.com/fanyan1026/MusicLibDoc/internal/readmodel"
	"net/http"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type libraryAlbumResponse struct {
	OK    bool                 `json:"ok"`
	Album *readmodel.AlbumView `json:"album"`
}

type tracksResponse struct {
	Tracks []readmodel.TrackView `json:"tracks"`
}

type trackOneResponse struct {
	OK    bool                `json:"ok"`
	Track readmodel.TrackView `json:"track"`
}

type trackFlagResponse struct {
	OK          bool           `json:"ok"`
	Message     string         `json:"message"`
	MessageCode string         `json:"message_code"`
	Track       map[string]any `json:"track"`
}

type trackFlagBatchResponse struct {
	OK            bool                `json:"ok"`
	Message       string              `json:"message"`
	Tracks        []interface{}       `json:"tracks"`
	Skipped       []app.FlagSkipped   `json:"skipped"`
	MessageCode   string              `json:"message_code"`
	MessageParams app.FlagBatchParams `json:"message_params"`
}

func (s *Server) libraryView(r *http.Request) (httpkit.Response, error) {
	viewer := GatewayViewer(r)
	// skeleton=1：剥掉每张专辑的曲目明细，只下发「有哪些专辑」。
	// 页面首屏只用到专辑本身（名字/歌手/封面/统计），曲目等打开专辑时
	// 再用 /api/library/album?id= 单独拉。不带这个参数时保持原样，
	// 导出、第三方这类需要整份数据的调用方不受影响。
	skel := r.URL.Query().Get("skeleton") == "1"
	// compact=1 进一步去掉列表页不用的重复字段，旧 skeleton=1 调用方保持原协议。
	compact := skel && r.URL.Query().Get("compact") == "1"
	// HTTP 只序列化原始投影，不构造 Go 侧类型化视图：大库首屏省掉一遍
	// 全库 AlbumView/ArtistView（及完整视图里的 TrackView）构建。
	lib := s.appSvc().Catalog.LibraryRaw(viewer, skel, compact)
	// ETag 同时带上投影缓存的 revision 与库数据版本：revision 只在进程内递增，
	// 重启后从 0 开始，单靠它会让浏览器缓存里的旧正文（比如扫描前拿到的空列表）
	// 在 304 校验后继续被沿用；dataVersion 落盘持久，内容一变 ETag 就换。
	return httpkit.Response{
		Body:     lib,
		CacheKey: libraryViewCacheKey(s.appSvc().Catalog.LibraryRevision(), viewer, skel, compact, r),
	}, nil
}

// libraryViewCacheKey 汇总曲库视图缓存的全部隔离维度。新增影响响应的参数时
// 必须同步加进这里，并由 TestLibraryCacheKeyDimensions 锁住。
func libraryViewCacheKey(revision string, viewer, skel, compact bool, r *http.Request) httpkit.CacheKey {
	return httpkit.NewCacheKey("library", revision, strconv.FormatUint(store.DataVersion(), 10),
		boolMark(viewer), boolMark(skel), boolMark(compact), etagUser(r))
}

func (s *Server) libraryAlbumDetail(r *http.Request) (httpkit.Response, error) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		return httpkit.Response{}, httpkit.NewHandlerError(400, "missing_id", "缺少 id", nil)
	}
	al, ok := s.appSvc().Catalog.Album(id, GatewayViewer(r))
	if !ok {
		return httpkit.Response{}, httpkit.NewHandlerError(404, "album_not_found", "专辑不存在", nil)
	}
	return httpkit.Response{Body: libraryAlbumResponse{OK: true, Album: al}}, nil
}

func (s *Server) tracksList(r *http.Request) (httpkit.Response, error) {
	viewer := GatewayViewer(r)
	out := s.appSvc().Catalog.Tracks(viewer)
	return httpkit.Response{
		Body:     tracksResponse{Tracks: out},
		CacheKey: tracksViewCacheKey(viewer, r),
	}, nil
}

// tracksViewCacheKey 汇总曲目列表缓存的全部隔离维度，由
// TestTracksCacheKeyDimensions 锁住。
func tracksViewCacheKey(viewer bool, r *http.Request) httpkit.CacheKey {
	return httpkit.NewCacheKey("tracks", strconv.FormatUint(store.DataVersion(), 10), boolMark(viewer), etagUser(r))
}

func (s *Server) trackDetail(r *http.Request) (httpkit.Response, error) {
	id := r.URL.Query().Get("id")
	rec, ok := s.appSvc().Catalog.Track(id, GatewayViewer(r))
	if !ok {
		return httpkit.Response{}, httpkit.NewHandlerError(404, "track_not_found", "曲目不存在", nil)
	}
	return httpkit.Response{Body: trackOneResponse{OK: true, Track: rec}}, nil
}

func (s *Server) trackFlag(r *http.Request) (httpkit.Response, error) {
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	if err := boolFieldsError(body, "dry_run", "value"); err != nil {
		return httpkit.Response{}, err
	}
	dryRun := false
	if b, ok := body["dry_run"].(bool); ok {
		dryRun = b
	}
	flag := core.Str(body["flag"])
	val, _ := body["value"].(bool)
	rec, code, msg, params, accepted, err := s.appSvc().Tracks.FlagTrack(core.Str(body["id"]), flag, val, dryRun)
	switch {
	case errors.Is(err, app.ErrTrackNotFound):
		return httpkit.Response{}, httpkit.NewHandlerError(404, "track_not_found", "曲目不存在", nil)
	case err != nil:
		return httpkit.Response{}, httpkit.NewHandlerError(500, "mark_save_failed", "标记保存失败："+err.Error(),
			model.NoteParams{"detail": err.Error()})
	case !accepted:
		if params.Empty() {
			return httpkit.Response{}, httpkit.NewHandlerError(400, code, msg, nil)
		}
		return httpkit.Response{}, httpkit.NewHandlerError(400, code, msg, params)
	default:
		return httpkit.Response{Body: trackFlagResponse{OK: true, Message: msg, MessageCode: code, Track: codec.Obj(rec)}}, nil
	}
}

func (s *Server) trackFlagBatch(r *http.Request) (httpkit.Response, error) {
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	if err := boolFieldsError(body, "dry_run", "value"); err != nil {
		return httpkit.Response{}, err
	}
	ids := core.ParseStringList(body["ids"])
	flag := core.Str(body["flag"])
	val, _ := body["value"].(bool)
	dryRun := false
	if b, ok := body["dry_run"].(bool); ok {
		dryRun = b
	}
	if len(ids) == 0 {
		return httpkit.Response{}, httpkit.NewHandlerError(400, "no_tracks_selected", "未选择曲目", nil)
	}
	res, err := s.appSvc().Tracks.FlagTracks(ids, flag, val, dryRun)
	switch {
	case errors.Is(err, app.ErrUnsupportedFlag):
		return httpkit.Response{}, httpkit.NewHandlerError(400, "unsupported_mark", "不支持的标记："+flag,
			model.NoteParams{"flag": flag})
	case err != nil:
		return httpkit.Response{}, httpkit.NewHandlerError(500, "mark_save_failed", "标记保存失败："+err.Error(),
			model.NoteParams{"detail": err.Error()})
	default:
		return httpkit.Response{Body: trackFlagBatchResponse{OK: true, Message: res.Msg, Tracks: res.Tracks,
			Skipped: res.Skipped, MessageCode: res.Code, MessageParams: res.Params}}, nil
	}
}

// registerLibraryRoutes routes: 曲库视图与单曲读取、曲目标记。
func (s *Server) registerLibraryRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/library", RequireAuth(httpkit.Handle(s.libraryView)))
	// 单张专辑：骨架版曲库里没有曲目，前端打开专辑时按 id 补这一张。
	// 从完整视图里取，不重算，保证和列表里的统计口径一致。
	mux.HandleFunc("/api/library/album", RequireAuth(httpkit.Handle(s.libraryAlbumDetail)))
	mux.HandleFunc("/api/library/top-dirs", RequireAuth(httpkit.Handle(s.libraryTopDirs)))
	mux.HandleFunc("/api/library/stats", RequireAuth(httpkit.Handle(s.libraryStats)))
	mux.HandleFunc("/api/tracks", RequireAuth(httpkit.Handle(s.tracksList)))
	mux.HandleFunc("/api/tracks/page", RequireAuth(httpkit.Handle(s.tracksPage)))
	// 【兼容 / 排查接口】单首曲目记录：旧页面、书签与外部脚本仍按 id 精确查询；
	// 新版页面走 /api/tracks 与专辑详情。只读访客按 TrackForViewer 裁剪字段。
	mux.HandleFunc("/api/track", RequireAuth(httpkit.Handle(s.trackDetail)))
	mux.HandleFunc("/api/track/flag", RequireAuth(httpkit.Handle(s.trackFlag)))
	mux.HandleFunc("/api/track/flag-batch", RequireAuth(httpkit.Handle(s.trackFlagBatch)))
}
