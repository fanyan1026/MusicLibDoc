package app

// 曲库读取：library / 单专辑 / 曲目列表。
// 只读不写；写路径在 tracks.go。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// LibrarySnapshot 返回按 viewer/skeleton 投影后的曲库。
// 返回的对象是只读的：调用方只能序列化或读取，不能改字段（改了会污染缓存）。
func (s *Service) LibrarySnapshot(viewer, skel bool) *LibraryView {
	// 先取原始曲库再采样 revision：LibraryCache 冷启动重建时会把 version 更新
	// 到当前 DataVersion，若先采样会拿到旧 revision，导致首读后第二次请求误判
	// 为缓存失效并重算整份投影。
	raw := scan.LibraryCache.Get()
	rev := s.LibraryRevision()
	if obj, ok := s.lib.get(rev, viewer, skel); ok {
		return obj
	}
	var out map[string]any
	switch {
	case skel && viewer:
		// 骨架 + 只读访客合并处理：一次复制同时脱敏与剥离曲目。
		out = viewerSkeletonObj(raw)
	case skel:
		out = skeletonObj(raw)
	case viewer:
		out = libraryForViewerObj(raw)
	default:
		// 原始曲库是扫描层那份缓存对象的引用，直接交出去的话任何一个 handler
		// 顺手改一下字段（或增删键）就会污染全局缓存。这里至少做一层浅拷贝
		// 兜底（逐专辑/曲目对象按只读约定共享，成本只在顶层键上）。
		out = map[string]any{}
		for k, v := range raw {
			out[k] = v
		}
	}
	view := libraryViewFromObj(out)
	s.lib.put(rev, viewer, skel, view)
	return view
}

// Album 取单张专辑（可按访客脱敏）。第二个返回值 false 表示专辑不存在。
func (s *Service) Album(id string, viewer bool) (*AlbumView, bool) {
	lib := scan.LibraryCache.Get()
	if viewer {
		lib = libraryForViewerObj(lib)
	}
	al := albumByIDObj(lib, id)
	if al == nil {
		return nil, false
	}
	view := albumViewFromObj(al)
	return &view, true
}

// Tracks 返回全部曲目（可按访客脱敏）。
func (s *Service) Tracks(viewer bool) []TrackView {
	src := s.repo().ListTracks()
	out := make([]TrackView, 0, len(src))
	for _, t := range src {
		if viewer {
			out = append(out, TrackForViewer(t))
			continue
		}
		out = append(out, trackViewFromObj(t.Obj()))
	}
	return out
}

// Track 按 id 读取单首曲目（可按访客脱敏），供 /api/track 兼容入口使用。
func (s *Service) Track(id string, viewer bool) (TrackView, bool) {
	t, ok := s.repo().GetTrack(id)
	if !ok {
		return TrackView{}, false
	}
	if viewer {
		return TrackForViewer(t), true
	}
	return trackViewFromObj(t.Obj()), true
}

// TrackPageView 是服务端分页读取的类型化结果。
type TrackPageView struct {
	Tracks         []TrackView
	Total          int
	Page           int
	PageSize       int
	HasMore        bool
	LosslessCounts *store.LosslessCounts
}

// TracksPage 按目录/搜索/无损结论在 SQLite 索引上分页查询曲目。
// 只读访客会逐条裁剪敏感路径字段，与全量 Tracks 的脱敏口径一致。
func (s *Service) TracksPage(viewer bool, q store.TrackPageQuery) (TrackPageView, error) {
	res, err := store.TrackPage(q)
	if err != nil {
		return TrackPageView{}, err
	}
	out := TrackPageView{
		Tracks: make([]TrackView, 0, len(res.Tracks)),
		Total:  res.Total, Page: res.Page, PageSize: res.PageSize,
		HasMore: res.HasMore, LosslessCounts: res.LosslessCounts,
	}
	for _, t := range res.Tracks {
		if viewer {
			out.Tracks = append(out.Tracks, TrackForViewer(t))
			continue
		}
		out.Tracks = append(out.Tracks, trackViewFromObj(t.Obj()))
	}
	return out, nil
}
