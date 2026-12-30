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
// NewServer 返回使用默认依赖的 Server，供测试和默认装配使用。
func NewServer() *Server {
	return &Server{App: app.New(), tracks: library.Tracks, jobs: jobs.Default}
}

// NewServerWithManager 返回注入指定任务管理器的 Server，生产装配走这里，
// 避免 HTTP 层与后台任务各自持有不同的 Manager。
func NewServerWithManager(m *jobs.Manager) *Server {
	s := NewServer()
	if m != nil {
		s.jobs = m
	}
	return s
}

// appSvc 返回应用服务；零值 Server 下惰性创建默认实例，避免 handler 解引用 nil。
func (s *Server) appSvc() *app.Service {
	if s.App == nil {
		return app.New()
	}
	return s.App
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
