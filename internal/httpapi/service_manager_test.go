package httpapi

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
)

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
