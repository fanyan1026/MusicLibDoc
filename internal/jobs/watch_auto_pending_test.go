package jobs

import "testing"

func TestWatchAutoPendingKeepsRemainingBatches(t *testing.T) {
	watchAutoPendingMu.Lock()
	watchAutoPending = nil
	watchAutoPendingMu.Unlock()
	t.Cleanup(func() {
		watchAutoPendingMu.Lock()
		watchAutoPending = nil
		watchAutoPendingMu.Unlock()
	})

	// 某一批失败后，把本批及后续批次放回队列；重复 ID 只保留一次。
	enqueueWatchAutoPending([]string{"t2", "t3", "t2", ""})
	enqueueWatchAutoPending([]string{"t3", "t4"})
	queued := takeWatchAutoPending()
	if len(queued) != 3 || queued[0] != "t2" || queued[1] != "t3" || queued[2] != "t4" {
		t.Fatalf("待处理 ID 队列不正确：%v", queued)
	}
	if got := takeWatchAutoPending(); len(got) != 0 {
		t.Fatalf("取走后队列应为空，实际 %v", got)
	}
	// 新事件到来时与旧队列合并去重，且保持旧待处理项在前。
	enqueueWatchAutoPending([]string{"t1"})
	merged := mergeWatchAutoIDs(takeWatchAutoPending(), []string{"t1", "t5"}, []string{"t5", "t6"})
	want := []string{"t1", "t5", "t6"}
	if len(merged) != len(want) {
		t.Fatalf("合并后应为 %v，实际 %v", want, merged)
	}
	for i := range want {
		if merged[i] != want[i] {
			t.Fatalf("合并后应为 %v，实际 %v", want, merged)
		}
	}
}
