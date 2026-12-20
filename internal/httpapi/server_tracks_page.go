package httpapi

// 曲库列表服务端分页：把目录/搜索/无损筛选与排序下推到 SQLite 索引，
// 页面按需拿一页曲目，不再一次下载整库 JSON。旧 /api/tracks 保持兼容。

import (
	"net/http"
	"strconv"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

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
		WriteErrC(w, 500, "tracks_query_failed", "曲目分页查询失败："+err.Error(), core.Obj{"detail": err.Error()})
		return
	}
	tracks := make([]interface{}, 0, len(res.Tracks))
	for _, t := range res.Tracks {
		tracks = append(tracks, t)
	}
	out := core.Obj{
		"ok": true, "tracks": tracks, "total": res.Total,
		"page": res.Page, "page_size": res.PageSize, "has_more": res.HasMore,
	}
	if res.LosslessCounts != nil {
		out["lossless_counts"] = core.Obj{
			"real": res.LosslessCounts.Real, "suspect": res.LosslessCounts.Suspect,
			"fake": res.LosslessCounts.Fake, "unchecked": res.LosslessCounts.Unchecked,
			"total": res.LosslessCounts.Total,
		}
	}
	WriteJSON(w, 200, out)
}
