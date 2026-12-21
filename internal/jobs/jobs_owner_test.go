package jobs

import "testing"

func TestNewJobRegistersInOwningManager(t *testing.T) {
	m := &Manager{Jobs: map[string]*Job{}, Running: map[string]*Job{}, MaxPar: 1}
	j := m.NewJob("测试任务", "owner_probe")
	if j == nil || m.Get(j.ID) == nil {
		t.Fatalf("任务未注册到自己的 Manager：%#v", j)
	}
	if Default.Get(j.ID) != nil {
		t.Fatalf("自定义 Manager 的任务泄漏到 Default：%s", j.ID)
	}
}

func TestRequestCancelUsesOwningManager(t *testing.T) {
	m := &Manager{Jobs: map[string]*Job{}, Running: map[string]*Job{}, MaxPar: 1}
	j := m.NewJob("测试任务", "owner_cancel")
	if j.owner != m {
		t.Fatal("任务创建时应记录所属 Manager")
	}
	if !j.RequestCancel() {
		t.Fatal("排队任务应可取消")
	}
	if j.GetStatus() != string(JobCancelled) {
		t.Fatalf("取消后状态=%s", j.GetStatus())
	}
}
