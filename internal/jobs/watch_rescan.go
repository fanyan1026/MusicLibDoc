package jobs

// 「已经自己搬过文件」的接口登记的补扫队列：接口不能直接起扫描任务，否则会和
// 实时会话重复扫，也会在测试里留下后台遍历、把临时目录清不干净。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	rescanMu       sync.Mutex
	rescanPending  = map[string]bool{}
	rescanLoopOnce sync.Once
)

// RequestRescan 登记「这些目录需要补一次增量扫描」。手动入库、撤销入库这类
// 由接口自己移动文件的操作调用它：实时监控管不到远程挂载，也可能被用户关掉，
// 只靠 inotify 会让曲库停在旧状态。常驻循环每 5 秒取走一次。
func RequestRescan(dirs ...string) {
	rescanMu.Lock()
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if d != "" {
			rescanPending[filepath.Clean(d)] = true
		}
	}
	rescanMu.Unlock()
}

func takeRescanDirs() []string {
	rescanMu.Lock()
	defer rescanMu.Unlock()
	if len(rescanPending) == 0 {
		return nil
	}
	out := make([]string, 0, len(rescanPending))
	for d := range rescanPending {
		out = append(out, d)
		delete(rescanPending, d)
	}
	sort.Strings(out)
	return out
}

func requeueRescan(dirs []string) {
	rescanMu.Lock()
	for _, d := range dirs {
		rescanPending[d] = true
	}
	rescanMu.Unlock()
}

// startRescanLoop 由 StartMusicWatcher 启动一次：把 RequestRescan 登记的目录
// 交给增量扫描；扫描槽位被占时放回队列，下一轮（5 秒后）再试。
func startRescanLoop() {
	rescanLoopOnce.Do(func() {
		go func() {
			t := time.NewTicker(5 * time.Second)
			defer t.Stop()
			for range t.C {
				// 单轮兜底：一次 panic 只该丢这一轮，循环必须活着，
				// 否则搬过文件的目录再也不会有增量补扫。
				func() {
					defer store.RecoverLog("重扫循环", nil)
					dirs := takeRescanDirs()
					if len(dirs) == 0 {
						return
					}
					if StartWatchScan(dirs) == nil {
						requeueRescan(dirs)
					}
				}()
			}
		}()
	})
}
