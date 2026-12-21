package app

// 曲库读取：library / 单专辑 / 曲目列表 / 单曲。
// 只读不写；写路径在 tracks.go。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// LibrarySnapshot 返回按 viewer/skeleton 投影后的曲库。
// 返回的对象是只读的：调用方只能序列化或读取，不能改字段（改了会污染缓存）。
func (s *Service) LibrarySnapshot(viewer, skel bool) core.Obj {
	// 先取原始曲库再采样 revision：LibraryCache 冷启动重建时会把 version 更新
	// 到当前 DataVersion，若先采样会拿到旧 revision，导致首读后第二次请求误判
	// 为缓存失效并重算整份投影。
	raw := scan.LibraryCache.Get()
	rev := s.LibraryRevision()
	if obj, ok := s.lib.get(rev, viewer, skel); ok {
		return obj
	}
	var out core.Obj
	switch {
	case skel && viewer:
		// 骨架 + 只读访客合并处理：一次复制同时脱敏与剥离曲目。
		out = ViewerSkeleton(raw)
	case skel:
		out = scan.Skeleton(raw)
	case viewer:
		out = LibraryForViewer(raw)
	default:
		// 原始曲库是扫描层那份缓存对象的引用，直接交出去的话任何一个 handler
		// 顺手改一下字段（或增删键）就会污染全局缓存。这里至少做一层浅拷贝
		// 兜底（逐专辑/曲目对象按只读约定共享，成本只在顶层键上）。
		out = core.Obj{}
		for k, v := range raw {
			out[k] = v
		}
	}
	s.lib.put(rev, viewer, skel, out)
	return out
}

// Album 取单张专辑（可按访客脱敏）。第二个返回值 false 表示专辑不存在。
func (s *Service) Album(id string, viewer bool) (core.Obj, bool) {
	lib := scan.LibraryCache.Get()
	if viewer {
		lib = LibraryForViewer(lib)
	}
	al := scan.AlbumByID(lib, id)
	if al == nil {
		return nil, false
	}
	return al, true
}

// Tracks 返回全部曲目（可按访客脱敏）。
func (s *Service) Tracks(viewer bool) []interface{} {
	var tracks []core.Obj
	if typed, ok := s.repo().(library.TypedTrackRepository); ok {
		for _, t := range typed.ListTracks() {
			tracks = append(tracks, t.Obj())
		}
	} else {
		tracks = s.repo().List()
	}
	out := make([]interface{}, 0, len(tracks))
	for _, t := range tracks {
		if viewer {
			t = TrackForViewer(t)
		}
		out = append(out, t)
	}
	return out
}

// TracksPage 按目录/搜索/无损结论在 SQLite 索引上分页查询曲目。
// 只读访客会逐条裁剪敏感路径字段，与全量 Tracks 的脱敏口径一致。
func (s *Service) TracksPage(viewer bool, q store.TrackPageQuery) (store.TrackPageResult, error) {
	res, err := store.TrackPage(q)
	if err != nil {
		return res, err
	}
	if viewer {
		for i := range res.Tracks {
			res.Tracks[i] = TrackForViewer(res.Tracks[i])
		}
	}
	return res, nil
}

// Track 取单首曲目。第二个返回值 false 表示曲目不存在。
func (s *Service) Track(id string, viewer bool) (core.Obj, bool) {
	var rec core.Obj
	if typed, ok := s.repo().(library.TypedTrackRepository); ok {
		t, found := typed.GetTrack(id)
		if !found {
			return nil, false
		}
		rec = t.Obj()
	} else {
		rec = s.repo().Get(id)
		if rec == nil {
			return nil, false
		}
	}
	if viewer {
		rec = TrackForViewer(rec)
	}
	return rec, true
}
