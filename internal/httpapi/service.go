package httpapi

import (
	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
)

// Server 是 HTTP 层的依赖载体：handler 都是它的方法，依赖从字段进来。
// 测试可自己 NewServer() 后替换 App，不必改包级全局。
type Server struct {
	App    *app.Service
	tracks library.TrackRepository
	jobs   *jobs.Manager
}

// NewServer 返回生产实现：应用服务层用默认真实实现。
func NewServer() *Server {
	return &Server{App: app.New(), tracks: library.Tracks, jobs: jobs.Default}
}

func (s *Server) manager() *jobs.Manager {
	if s.jobs == nil {
		return jobs.Default
	}
	return s.jobs
}

func (s *Server) repo() library.TrackRepository {
	if s.tracks == nil {
		return library.Tracks
	}
	return s.tracks
}
