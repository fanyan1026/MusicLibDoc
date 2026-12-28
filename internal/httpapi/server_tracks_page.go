package httpapi

// 曲库列表服务端分页：把目录/搜索/无损筛选与排序下推到 SQLite 索引，
// 页面按需拿一页曲目，不再一次下载整库 JSON。旧 /api/tracks 保持兼容。

import (
	"net/http"
	"strconv"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type tracksPageResponse struct {
	OK             bool                  `json:"ok"`
	Tracks         []app.TrackView       `json:"tracks"`
	Total          int                   `json:"total"`
	Page           int                   `json:"page"`
	PageSize       int                   `json:"page_size"`
	HasMore        bool                  `json:"has_more"`
	Skipped        int                   `json:"skipped,omitempty"`
	LosslessCounts *store.LosslessCounts `json:"lossless_counts,omitempty"`
}

func parseTrackPageQuery(r *http.Request) store.TrackPageQuery {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	size, _ := strconv.Atoi(q.Get("page_size"))
	return store.TrackPageQuery{
		Dir:          q.Get("dir"),
		Q:            q.Get("q"),
		Lossless:     q.Get("lossless"),
		Page:         page,
		PageSize:     size,
		WithLossless: q.Get("with") == "lossless",
		IDsOnly:      q.Get("ids_only") == "1",
	}
}

func (s *Server) handleTracksPage(w http.ResponseWriter, r *http.Request) {
	query := parseTrackPageQuery(r)
	res, err := s.App.TracksPage(GatewayViewer(r), query)
	if err != nil {
		writeTracksPageError(w, r, err)
		return
	}
	tracks := res.Tracks
	out := tracksPageResponse{
		OK: true, Tracks: tracks, Total: res.Total,
		Page: res.Page, PageSize: res.PageSize, HasMore: res.HasMore, Skipped: res.Skipped,
		LosslessCounts: res.LosslessCounts,
	}
	WriteJSON(w, 200, out)
}

// writeTracksPageError 把曲库分页查询错误写回前端。底层错误可能含 SQLite 文件绝对路径，
// 只读访客只拿固定文案；完整错误留给服务端日志与管理员响应排查。
func writeTracksPageError(w http.ResponseWriter, r *http.Request, err error) {
	if GatewayViewer(r) {
		store.Logf("WARN", "tracks page query failed: "+err.Error())
		WriteErrC(w, 500, "tracks_query_failed", "曲目分页查询失败", viewerDetailParams(nil))
		return
	}
	WriteErrC(w, 500, "tracks_query_failed", "曲目分页查询失败："+err.Error(), model.NoteParams{"detail": err.Error()})
}
