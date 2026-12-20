package jobs

// 入队闸门的回归测试（r23 P3-09）：闸门必须与入队在同一把锁里判，
// 「先 ActiveCount 再 Submit」那两步之间能挤进任意多个请求。

import "testing"

func TestSubmitCapRejectsOverLimit(t *testing.T) {
	m := &Manager{Jobs: map[string]*Job{}, Running: map[string]*Job{}}
	// 直接塞 3 个「运行中」的同类型任务：闸门只看数量，不关心它们干什么。
	for _, id := range []string{"busy-a", "busy-b", "busy-c"} {
		m.Running[id] = &Job{ID: id, Kind: "cap_probe"}
	}
	j := NewJob("测试任务", "cap_probe")
	if got := m.submit(j, 3, func(*Job) {}); got != nil {
		t.Fatalf("达到上限时必须返回 nil，实际 %v", got)
	}
	// 闸门按类型计：别的类型不该被这条上限挡住。
	other := NewJob("测试任务", "cap_probe_other")
	if got := m.submit(other, 3, func(j *Job) { j.SetStatus("done") }); got == nil {
		t.Fatal("别的类型不该被拒")
	}
}

func TestActiveOfKindLockedCountsRunningAndQueued(t *testing.T) {
	m := &Manager{Jobs: map[string]*Job{}, Running: map[string]*Job{}}
	m.Running["r1"] = &Job{ID: "r1", Kind: "k"}
	m.Queue = append(m.Queue, &Job{ID: "q1", Kind: "k"}, &Job{ID: "q2", Kind: "other"})
	if got := m.activeOfKindLocked("k"); got != 2 {
		t.Fatalf("运行 + 排队应计 2，实际 %d", got)
	}
	if got := m.activeOfKindLocked("other"); got != 1 {
		t.Fatalf("other 应计 1，实际 %d", got)
	}
}
