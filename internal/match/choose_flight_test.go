package match

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 确定性覆盖 albumCalcFor 的 singleflight 等待分支：
//   - 同代次已完成 flight：等待者直接复用结果；
//   - 曲库版本已变化的旧 flight：等待者丢弃旧结果并按新代次重算。
//
// 原并发用例是否命中等待分支取决于 goroutine 调度，覆盖率会随机抖动；
// 这里通过预置 flight + 等待者栈状态确认阻塞点，完全确定。
func TestAlbumCalcWaitBranchesDeterministic(t *testing.T) {
	oldTrackList, oldSlotMap := trackList, TrackSlotMap
	t.Cleanup(func() {
		trackList, TrackSlotMap = oldTrackList, oldSlotMap
		AlbumCalcCacheReset()
	})
	AlbumCalcCacheReset()
	meta := map[string]model.Album{}

	reused := &albumCalc{}
	SeedAlbumCalcFlightForTest("same", meta, reused, true)
	if got := albumCalcFor("same", meta); got != reused {
		t.Fatalf("同代次 flight 等待者应直接复用结果：%#v", got)
	}

	stale := &albumCalc{}
	key := SeedAlbumCalcFlightForTest("stale", meta, stale, false)
	trackList = func() []model.Track { return nil }
	result := make(chan *albumCalc, 1)
	go func() { result <- albumCalcFor("stale", meta) }()
	waitForAlbumCalcWaiter(t)
	RemoveAlbumCalcFlightForTest(key)
	select {
	case got := <-result:
		if got == nil || got == stale {
			t.Fatalf("版本变化后的旧 flight 不应被复用，应重算得到新结果：%#v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("旧 flight 唤醒后未按新代次重算返回")
	}
}

func waitForAlbumCalcWaiter(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		for _, block := range strings.Split(string(buf[:n]), "\n\n") {
			if strings.Contains(block, "match.albumCalcFor(") && strings.Contains(block, "chan receive") {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待者未进入 singleflight 等待分支：\n%s", buf[:n])
		}
		runtime.Gosched()
	}
}
