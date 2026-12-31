package jobs

import (
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// busy 期间到达的实时监控事件必须入 pending 并 arm 定时器，不能直接丢弃，
// 也不能等下一批文件事件才重新安排。
func TestWatchAutoScrapeBusyQueuesAndArmsRetry(t *testing.T) {
	setupAutoScrapeEnv(t)
	if err := store.SaveConfig(store.Obj{"auto_scrape": map[string]any{"enabled": true}}); err != nil {
		t.Fatalf("保存自动刮削测试配置失败：%v", err)
	}
	oldDelay := watchAutoRetryDelay
	watchAutoRetryDelay = time.Hour
	t.Cleanup(func() {
		watchAutoRetryDelay = oldDelay
		stopWatchAutoRetryTimer()
		_ = takeWatchAutoPending()
		AutoScrapeBusy.Store(false)
	})
	AutoScrapeBusy.Store(true)
	_ = takeWatchAutoPending()
	stopWatchAutoRetryTimer()

	t1 := model.Track{ID: "t1"}
	t1.Sig = "sig-1"
	t2 := model.Track{ID: "t2"}
	t2.Sig = "sig-2"
	triggerWatchAutoScrape(nil, []model.Track{t1, t2})

	watchAutoPendingMu.Lock()
	pending := append([]string(nil), watchAutoPending...)
	watchAutoPendingMu.Unlock()
	if len(pending) != 2 || pending[0] != "t1" || pending[1] != "t2" {
		t.Fatalf("busy 分支应把事件并入 pending，实际 %v", pending)
	}
	watchAutoRetryMu.Lock()
	armed := watchAutoRetryTimer != nil
	watchAutoRetryMu.Unlock()
	if !armed {
		t.Fatal("busy 分支应 arm 重试定时器，不能等下一次事件")
	}
	// 再次 busy 到达不重复创建第二个定时器。
	triggerWatchAutoScrape(nil, []model.Track{t1})
	watchAutoRetryMu.Lock()
	stillOne := watchAutoRetryTimer != nil
	watchAutoRetryMu.Unlock()
	if !stillOne {
		t.Fatal("重复事件应保持单个重试定时器")
	}
}

func TestRetryWatchAutoPendingRearmsWhileBusyAndClearsWhenDisabled(t *testing.T) {
	setupAutoScrapeEnv(t)
	if err := store.SaveConfig(store.Obj{"auto_scrape": map[string]any{"enabled": true}}); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}
	oldDelay := watchAutoRetryDelay
	watchAutoRetryDelay = time.Hour
	t.Cleanup(func() {
		watchAutoRetryDelay = oldDelay
		stopWatchAutoRetryTimer()
		_ = takeWatchAutoPending()
		AutoScrapeBusy.Store(false)
	})
	stopWatchAutoRetryTimer()
	_ = takeWatchAutoPending()
	AutoScrapeBusy.Store(true)
	enqueueWatchAutoPending([]string{"pending-1"})
	retryWatchAutoPending(nil)
	watchAutoRetryMu.Lock()
	armed := watchAutoRetryTimer != nil
	watchAutoRetryMu.Unlock()
	if !armed {
		t.Fatal("槽位仍忙时重试应重新 arm 定时器，不能丢 pending")
	}
	if !hasWatchAutoPending() {
		t.Fatal("槽位仍忙时 pending 应保留")
	}
	// 配置已关闭：重试应清空 pending，不留下永久残留。
	stopWatchAutoRetryTimer()
	AutoScrapeBusy.Store(false)
	if err := store.SaveConfig(store.Obj{"auto_scrape": map[string]any{"enabled": false}}); err != nil {
		t.Fatalf("保存关闭配置失败：%v", err)
	}
	retryWatchAutoPending(nil)
	if hasWatchAutoPending() {
		t.Fatal("自动刮削关闭后重试应清空 pending")
	}
	watchAutoRetryMu.Lock()
	armed = watchAutoRetryTimer != nil
	watchAutoRetryMu.Unlock()
	if armed {
		t.Fatal("配置关闭后不应继续 arm 定时器")
	}
}
