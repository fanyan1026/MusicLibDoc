package httpapi

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
)

func TestServerRepoFollowsInjectedApp(t *testing.T) {
	repo := &trackRepoSpy{TrackRepository: library.Tracks}
	s := &Server{App: app.NewWithTracks(repo)}
	if got := s.repo(); got != repo {
		t.Fatal("Server.repo 应跟随 Server.App 注入的仓储")
	}
	if got := (&Server{}).repo(); got != library.Tracks {
		t.Fatal("零值 Server 的 repo 应回退到默认仓储")
	}
}

func TestNewServerWithManagerInjectsJobs(t *testing.T) {
	m := jobs.NewManager()
	s := NewServerWithManager(m)
	if s.manager() != m {
		t.Fatal("NewServerWithManager 应注入自定义 Manager")
	}
	j := s.manager().NewJob("写入歌词", "save")
	if m.Get(j.ID) != j {
		t.Fatal("任务应登记在注入的 Manager 中")
	}
	if jobs.Default.Get(j.ID) != nil {
		t.Fatal("注入 Manager 创建的任务不应泄漏到 jobs.Default")
	}
}
