package jobs

import (
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func setMaxParallelForSchedulerTest(t *testing.T, n int) {
	t.Helper()
	cfg := store.LoadConfig()
	cfg["jobs"] = map[string]any{"max_parallel": n}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存 max_parallel=%d 失败：%v", n, err)
	}
}

func waitJobFinished(t *testing.T, j *Job) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !j.finished.Load() {
		if time.Now().After(deadline) {
			t.Fatalf("等待任务收尾超时：%s status=%s", j.ID, j.GetStatus())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSubmitKeepsQueueOrderWhenSlotAvailable(t *testing.T) {
	newTestManager(t)
	setMaxParallelForSchedulerTest(t, 1)
	m := NewManager()
	qStarted := make(chan struct{})
	releaseQ := make(chan struct{})
	waiting := m.NewJob("等待任务", "sched_order")
	waiting.setRun(func(*Job) {
		close(qStarted)
		<-releaseQ
	})
	m.Queue.Append(waiting)

	submitted := m.NewJob("新任务", "sched_order")
	m.Submit(submitted, func(j *Job) { j.SetStatus(string(JobDone)) })

	select {
	case <-qStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("有空闲槽位时应先启动已在队列中的任务")
	}
	if submitted.GetStatus() != string(JobQueued) {
		t.Fatalf("新提交任务不能越过等待队列直接运行，status=%s", submitted.GetStatus())
	}
	m.mu.Lock()
	queueLen := m.Queue.Len()
	_, runningNew := m.Running[submitted.ID]
	m.mu.Unlock()
	if queueLen != 1 || runningNew {
		t.Fatalf("队列应只保留新任务：len=%d runningNew=%v", queueLen, runningNew)
	}
	close(releaseQ)
	waitJobFinished(t, waiting)
	waitJobFinished(t, submitted)
}

func TestRefreshParallelismStartsQueuedJobsWhenRaised(t *testing.T) {
	newTestManager(t)
	setMaxParallelForSchedulerTest(t, 1)
	m := NewManager()
	blocker := m.NewJob("运行中", "sched_raise")
	blocker.SetStatus(string(JobRunning))
	m.Running[blocker.ID] = blocker
	queued := m.NewJob("等待", "sched_raise")
	queued.setRun(func(j *Job) { j.SetStatus(string(JobDone)) })
	m.Queue.Append(queued)

	setMaxParallelForSchedulerTest(t, 2)
	m.RefreshParallelism()
	waitJobFinished(t, queued)
	if queued.GetStatus() != string(JobDone) {
		t.Fatalf("调高并发后应唤醒等待任务，status=%s", queued.GetStatus())
	}
}

func TestFinishHonorsLoweredMaxParallel(t *testing.T) {
	newTestManager(t)
	setMaxParallelForSchedulerTest(t, 2)
	m := NewManager()
	r1 := m.NewJob("运行1", "sched_lower")
	r1.SetStatus(string(JobRunning))
	r2 := m.NewJob("运行2", "sched_lower")
	r2.SetStatus(string(JobRunning))
	m.Running[r1.ID] = r1
	m.Running[r2.ID] = r2
	queued := m.NewJob("排队", "sched_lower")
	queued.setRun(func(j *Job) { j.SetStatus(string(JobDone)) })
	m.Queue.Append(queued)

	setMaxParallelForSchedulerTest(t, 1)
	m.finish(r1)
	m.mu.Lock()
	_, r2Running := m.Running[r2.ID]
	queueLen := m.Queue.Len()
	m.mu.Unlock()
	if !r2Running || queueLen != 1 || queued.GetStatus() != string(JobQueued) {
		t.Fatalf("调低并发后收尾不应继续拉起队列任务：r2=%v queue=%d queuedStatus=%s",
			r2Running, queueLen, queued.GetStatus())
	}

	m.finish(r2)
	waitJobFinished(t, queued)
}
