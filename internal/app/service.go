package app

// 应用服务层：HTTP 只做「读参数、写响应」，读模型（缓存 + 视图投影）在这里收口。
//
// 为什么需要这一层：httpapi 里 81 个 handler 都是包级函数，直接调 store / scan /
// jobs 的包级全局，想加一层缓存或换一种取数方式，只能在 handler 里挨个改。
// 服务层把「一次请求要算出什么」和「怎么取出来」分开：handler 调方法，方法内部
// 决定走缓存还是回源；以后要换实现，改的是这里的实现，不是 27 个 handler 文件。
//
// 本片只搬「曲库读取」这一域（library / album / tracks / track），写路径和任务
// 编排仍留在原处；缓存只缓存投影结果，不缓存源数据。

import (
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// Service 是应用服务入口。零值可用（内部缓存懒初始化）。
type Service struct {
	lib libCache
}

// New 造一个服务实例；httpapi 用一个包级实例，测试可以各造各的。
func New() *Service { return &Service{} }

// libCache 缓存「最近一次投影结果」。
//
// 投影本身是纯函数，但代价是全库深拷贝：大库首屏每次请求都要复制上千张专辑
// 和它们的艺人子树。曲库没变化（Revision 相同）且视图参数相同，就直接复用同一份。
// 只留一条，避免按 (viewer, skeleton, user) 组合无限增长。
type libCache struct {
	mu     sync.RWMutex
	rev    string
	viewer bool
	skel   bool
	obj    core.Obj
	valid  bool
}

func (c *libCache) get(rev string, viewer, skel bool) (core.Obj, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.valid || c.rev != rev || c.viewer != viewer || c.skel != skel {
		return nil, false
	}
	return c.obj, true
}

func (c *libCache) put(rev string, viewer, skel bool, obj core.Obj) {
	c.mu.Lock()
	c.rev, c.viewer, c.skel, c.obj, c.valid = rev, viewer, skel, obj, true
	c.mu.Unlock()
}

// LibraryRevision 返回曲库版本号，用于 ETag 与缓存判定。
func (s *Service) LibraryRevision() string { return scan.LibraryCache.Revision() }

// LibrarySnapshot 返回按 viewer/skeleton 投影后的曲库。
// 返回的对象是只读的：调用方只能序列化或读取，不能改字段（改了会污染缓存）。
func (s *Service) LibrarySnapshot(viewer, skel bool) core.Obj {
	rev := s.LibraryRevision()
	if obj, ok := s.lib.get(rev, viewer, skel); ok {
		return obj
	}
	raw := scan.LibraryCache.Get()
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
		out = raw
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
	tracks := jobs.TrackList()
	out := make([]interface{}, 0, len(tracks))
	for _, t := range tracks {
		if viewer {
			t = TrackForViewer(t)
		}
		out = append(out, t)
	}
	return out
}

// Track 取单首曲目。第二个返回值 false 表示曲目不存在。
func (s *Service) Track(id string, viewer bool) (core.Obj, bool) {
	rec := jobs.TrackByID(id)
	if rec == nil {
		return nil, false
	}
	if viewer {
		rec = TrackForViewer(rec)
	}
	return rec, true
}

// InvalidateLibrary 在曲库被改写后清掉投影缓存。
// 目前 Revision 已经能覆盖「曲库结构变化」，这条留给「Revision 不变但投影要重算」
// 的场景（例如鉴权口径变化），handler 里改完数据顺手调一次即可。
func (s *Service) InvalidateLibrary() {
	s.lib.mu.Lock()
	s.lib.valid = false
	s.lib.mu.Unlock()
}

