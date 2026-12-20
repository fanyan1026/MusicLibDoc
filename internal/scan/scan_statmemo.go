package scan

// 单次扫描内的 os.Stat 复用。同一首曲目会为同一份音频反复查状态：内存预算、
// 音频签名、记录里的 mtime，歌词再查一次；在 NAS 上每次都是一趟系统调用。
// 只在扫描期间开启，扫描结束立刻清空，扫描之外的调用（修复、单曲复检）仍然直查，
// 不会读到过期结果。

import (
	"os"
	"sync"
)

type statMemoStore struct {
	mu sync.Mutex
	// depth 是活跃扫描层数，而不是布尔开关：监控扫描与全量扫描可能同时跑，
	// 先结束的一方不能把另一方的缓存关掉（那会让命中率骤降，只是性能问题，
	// 但大库上的差别很直观）。归零时才清空路径表。
	depth int
	limit int
	items map[string]os.FileInfo
}

var statMemo = &statMemoStore{limit: 4096, items: map[string]os.FileInfo{}}

// beginStatMemo 进入一层扫描复用；必须与 endStatMemo 成对使用。
func beginStatMemo() {
	statMemo.mu.Lock()
	statMemo.depth++
	if statMemo.depth == 1 {
		statMemo.items = make(map[string]os.FileInfo, 256)
	}
	statMemo.mu.Unlock()
}

func endStatMemo() {
	statMemo.mu.Lock()
	if statMemo.depth > 0 {
		statMemo.depth--
	}
	if statMemo.depth == 0 {
		statMemo.items = map[string]os.FileInfo{}
	}
	statMemo.mu.Unlock()
}

// statScan 在扫描期间返回缓存的状态，其余时间等价于 os.Stat。
// 只缓存成功结果：失败（权限、被占用）仍旧每次直查，保留原来的重试余地。
// 条数超过上限时整体清空，避免大库把路径表撑大。
func statScan(path string) (os.FileInfo, error) {
	statMemo.mu.Lock()
	if statMemo.depth <= 0 {
		statMemo.mu.Unlock()
		return os.Stat(path)
	}
	if fi, ok := statMemo.items[path]; ok {
		statMemo.mu.Unlock()
		return fi, nil
	}
	statMemo.mu.Unlock()
	fi, err := os.Stat(path)
	if err != nil {
		return fi, err
	}
	statMemo.mu.Lock()
	if statMemo.depth > 0 {
		if len(statMemo.items) >= statMemo.limit {
			statMemo.items = make(map[string]os.FileInfo, 256)
		}
		statMemo.items[path] = fi
	}
	statMemo.mu.Unlock()
	return fi, nil
}
