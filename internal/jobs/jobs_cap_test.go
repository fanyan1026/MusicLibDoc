package jobs

// 入队闸门的回归测试：闸门必须与入队在同一把锁里判，
// 「先 ActiveCount 再 Submit」那两步之间能挤进任意多个请求。

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestSubmitCapRejectsOverLimit(t *testing.T) {
	m := &Manager{Jobs: map[string]*Job{}, Running: map[string]*Job{}}
	// 直接塞 3 个「运行中」的同类型任务：闸门只看数量，不关心它们干什么。
	for _, id := range []string{"busy-a", "busy-b", "busy-c"} {
		m.Running[id] = &Job{ID: id, Kind: "cap_probe"}
	}
	j := Default.NewJob("测试任务", "cap_probe")
	if got := m.submit(j, 3, func(*Job) {}); got != nil {
		t.Fatalf("达到上限时必须返回 nil，实际 %v", got)
	}
	// 闸门按类型计：别的类型不该被这条上限挡住。
	other := Default.NewJob("测试任务", "cap_probe_other")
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

// 被入队上限拒绝的任务不能留在任务表里：NewJob 已经把它挂进 Jobs/Order，
// 只返回 nil 会留下永远 queued 的幽灵任务，前端列表里看得到但永远不会执行。
func TestSubmitCapDropsRejectedJob(t *testing.T) {
	newTestManager(t)
	m := Default
	for i := 0; i < 8; i++ {
		id := "busy-cap-" + string(rune('a'+i))
		m.Running[id] = &Job{ID: id, Kind: "cap_probe"}
	}
	j := Default.NewJob("应被拒绝", "cap_probe")
	if got := m.submit(j, 8, func(*Job) {}); got != nil {
		t.Fatalf("达到上限时应返回 nil，实际 %v", got)
	}
	if got := m.Get(j.ID); got != nil {
		t.Fatalf("被上限拒绝的任务不应留在任务表：%#v", got.Snapshot())
	}
	for _, id := range m.Order {
		if id == j.ID {
			t.Fatalf("被上限拒绝的任务不应留在 Order：%v", m.Order)
		}
	}
	if j.getRun() != nil {
		t.Fatal("被拒绝任务的闭包应释放，避免捕获的请求参数常驻内存")
	}
}

func TestStartLyricSaveRejectsOverQueueCap(t *testing.T) {
	newTestManager(t)
	for i := 0; i < lyricSaveQueueCap; i++ {
		id := "busy-save-" + string(rune('a'+i))
		Default.Running[id] = &Job{ID: id, Kind: "save"}
	}
	got := Default.StartLyricSave("track-1", model.Track{}, model.Track{},
		&core.Candidate{Text: "[00:00.00]测试"}, true, LyricConfig{}, core.LyricWriteOptions{})
	if got != nil {
		t.Fatalf("达到同类任务上限时必须返回 nil，实际 %v", got.Snapshot())
	}
}
