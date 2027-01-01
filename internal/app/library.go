package app

// 曲库读取：library / 单专辑 / 曲目列表。
// 只读不写；写路径在 tracks.go。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/readmodel"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// LibrarySnapshot 返回按 viewer/skeleton 投影后的曲库。
// 返回的对象是只读的：调用方只能序列化或读取，不能改字段（改了会污染缓存）。
// 可选 compact 仅在 skeleton 模式下生效：去掉前端列表页不用的重复字段
// （artists[].albums / album_ids、专辑的 track_ids / merged_ids），显著减小大库首屏 JSON。
func (s *CatalogService) LibrarySnapshot(viewer, skel bool, compact ...bool) *readmodel.LibraryView {
	small := skel && len(compact) > 0 && compact[0]
	if skel {
		// 列表页只走专用骨架构建，不再先拼十万首完整 TrackView 再剥掉；
		// 原始骨架缓存在 store，投影缓存仍按同一 revision 复用。
		if raw, rev, ok := store.LibraryCache().SkeletonWithRevision(small); ok {
			if obj, ok := s.lib.get(rev, viewer, true, small); ok {
				return obj
			}
			if out, ok := s.lib.getRaw(rev, viewer, true, small); ok {
				view := readmodel.LibraryViewFromObj(out)
				s.lib.put(rev, viewer, true, small, view, out)
				return view
			}
			out := map[string]any(raw)
			if viewer {
				out = readmodel.ViewerSkeletonObj(out, small)
			}
			view := readmodel.LibraryViewFromObj(out)
			s.lib.put(rev, viewer, true, small, view, out)
			return view
		}
	}
	// 同一次读取里拿到原始曲库和对应 revision，避免两次读取之间发生写入，
	// 把旧投影按新 revision 缓存下来。
	raw, rev := store.LibraryCache().GetWithRevision()
	if obj, ok := s.lib.get(rev, viewer, skel, small); ok {
		return obj
	}
	out, ok := s.lib.getRaw(rev, viewer, skel, small)
	if !ok {
		out = projectLibraryRaw(raw, viewer, skel, small)
	}
	view := readmodel.LibraryViewFromObj(out)
	s.lib.put(rev, viewer, skel, small, view, out)
	return view
}

// LibraryRaw 返回 /api/library 实际要序列化的原始投影（只读）。
// HTTP JSON 只使用这份 map（LibraryView.MarshalJSON 也是直接编码 raw），
// 大库不必为了一次响应构造十万级类型化 TrackView/AlbumView/ArtistView；
// Go 侧需要类型化字段时仍走 LibrarySnapshot。缓存键与 LibrarySnapshot 共享，
// 先到者构建原始投影，后到的类型化视图直接复用，不再重复复制/脱敏。
func (s *CatalogService) LibraryRaw(viewer, skel bool, compact ...bool) readmodel.LibraryRawView {
	small := skel && len(compact) > 0 && compact[0]
	if skel {
		if raw, rev, ok := store.LibraryCache().SkeletonWithRevision(small); ok {
			if out, ok := s.lib.getRaw(rev, viewer, true, small); ok {
				return readmodel.NewLibraryRawView(out)
			}
			out := map[string]any(raw)
			if viewer {
				out = readmodel.ViewerSkeletonObj(out, small)
			}
			s.lib.putRaw(rev, viewer, true, small, out)
			return readmodel.NewLibraryRawView(out)
		}
	}
	raw, rev := store.LibraryCache().GetWithRevision()
	if out, ok := s.lib.getRaw(rev, viewer, skel, small); ok {
		return readmodel.NewLibraryRawView(out)
	}
	out := projectLibraryRaw(raw, viewer, skel, small)
	s.lib.putRaw(rev, viewer, skel, small, out)
	return readmodel.NewLibraryRawView(out)
}

// projectLibraryRaw 把 store 里的原始曲库按 viewer/skel 投影成只读 JSON 数据。
// 默认分支至少浅拷贝顶层 map：原始曲库是扫描层缓存引用，不能把可修改的
// 顶层 map 直接交出去污染全局缓存（逐专辑/曲目对象按只读约定共享）。
func projectLibraryRaw(raw map[string]any, viewer, skel, small bool) map[string]any {
	switch {
	case skel && viewer:
		// 骨架 + 只读访客合并处理：一次复制同时脱敏与剥离曲目。
		return readmodel.ViewerSkeletonObj(raw, small)
	case skel:
		return readmodel.SkeletonObj(raw, small)
	case viewer:
		return readmodel.LibraryForViewerObj(raw)
	default:
		out := make(map[string]any, len(raw))
		for k, v := range raw {
			out[k] = v
		}
		return out
	}
}

// buildAlbumIndex 按 id 建专辑索引，兼容生产原始投影的 []map[string]any
// 与 JSON 解码后的 []any。
func buildAlbumIndex(lib map[string]any) map[string]map[string]any {
	idx := map[string]map[string]any{}
	add := func(albums []map[string]any) {
		for _, a := range albums {
			if id := core.Str(a["id"]); id != "" {
				idx[id] = a
			}
		}
	}
	switch albums := lib["albums"].(type) {
	case []map[string]any:
		add(albums)
	case []any:
		for _, item := range albums {
			if a, ok := item.(map[string]any); ok {
				if id := core.Str(a["id"]); id != "" {
					idx[id] = a
				}
			}
		}
	}
	return idx
}

// albumByID 取按 revision 缓存的专辑索引中的原始对象（只读）。
func (s *CatalogService) albumByID(id string) map[string]any {
	if id == "" {
		return nil
	}
	s.albumMu.Lock()
	defer s.albumMu.Unlock()
	lib, rev := store.LibraryCache().GetWithRevision()
	if s.albumIdx == nil || s.albumRev != rev {
		s.albumIdx = buildAlbumIndex(lib)
		s.albumRev = rev
	}
	return s.albumIdx[id]
}

// Album 取单张专辑（可按访客脱敏）。第二个返回值 false 表示专辑不存在。
func (s *CatalogService) Album(id string, viewer bool) (*readmodel.AlbumView, bool) {
	al := s.albumByID(id)
	if al == nil {
		return nil, false
	}
	if viewer {
		al = readmodel.ViewerAlbumObj(al)
	}
	view := readmodel.AlbumViewFromObj(al)
	return &view, true
}

// Tracks 返回全部曲目（可按访客脱敏）。
func (s *CatalogService) Tracks(viewer bool) []readmodel.TrackView {
	src := s.repo().ListTracks()
	out := make([]readmodel.TrackView, 0, len(src))
	for _, t := range src {
		if viewer {
			out = append(out, readmodel.TrackForViewer(t))
			continue
		}
		out = append(out, readmodel.TrackViewFromObj(codec.Obj(t)))
	}
	return out
}

// Track 按 id 读取单首曲目（可按访客脱敏），供 /api/track 兼容入口使用。
func (s *CatalogService) Track(id string, viewer bool) (readmodel.TrackView, bool) {
	t, ok := s.repo().GetTrack(id)
	if !ok {
		return readmodel.TrackView{}, false
	}
	if viewer {
		return readmodel.TrackForViewer(t), true
	}
	return readmodel.TrackViewFromObj(codec.Obj(t)), true
}

// TrackPageView 是服务端分页读取的类型化结果。
type TrackPageView struct {
	Tracks         []readmodel.TrackView
	Total          int
	Page           int
	PageSize       int
	HasMore        bool
	Skipped        int
	LosslessCounts *store.LosslessCounts
}

// TracksPage 按目录/搜索/无损结论在 SQLite 索引上分页查询曲目。
// 只读访客会逐条裁剪敏感路径字段，与全量 Tracks 的脱敏口径一致。
func (s *CatalogService) TracksPage(viewer bool, q store.TrackPageQuery) (TrackPageView, error) {
	if viewer {
		// 访客只能搜索不含 path 的公开字段，且不接受目录前缀过滤，避免
		// 通过 total/命中变化推断 NAS 绝对路径。
		q.PublicSearch = true
		q.Dir = ""
	}
	res, err := store.TrackPage(q)
	if err != nil {
		return TrackPageView{}, err
	}
	out := TrackPageView{
		Tracks: make([]readmodel.TrackView, 0, len(res.Tracks)),
		Total:  res.Total, Page: res.Page, PageSize: res.PageSize,
		HasMore: res.HasMore, Skipped: res.Skipped, LosslessCounts: res.LosslessCounts,
	}
	for _, t := range res.Tracks {
		if viewer {
			out.Tracks = append(out.Tracks, readmodel.TrackForViewer(t))
			continue
		}
		out.Tracks = append(out.Tracks, readmodel.TrackViewFromObj(codec.Obj(t)))
	}
	return out, nil
}
