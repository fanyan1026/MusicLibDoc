package scan

// 单次扫描内的 os.Stat 复用。同一首曲目会为同一份音频反复查状态：内存预算、
// 音频签名、记录里的 mtime，歌词再查一次；在 NAS 上每次都是一趟系统调用。
// 缓存实例随 scanCtx 创建，只属于本次扫描；扫描结束随上下文丢弃，不会泄露给
// 并发运行的监控扫描或全量扫描，也不会让扫描之外的调用读到过期结果。

import (
	"os"
	"sync"
)

type statMemo struct {
	mu    sync.Mutex
	limit int
	items map[string]os.FileInfo
	order []string
	head  int
}

func newStatMemo(limit int) *statMemo {
	if limit <= 0 {
		limit = 4096
	}
	return &statMemo{
		limit: limit,
		items: make(map[string]os.FileInfo, 256),
		order: make([]string, 0, 256),
	}
}

// compactLocked 丢掉已经出队的键，避免 order 在长期大库里无限增长。
func (m *statMemo) compactLocked() {
	if m.head == 0 || (m.head < m.limit && m.head*2 < len(m.order)) {
		return
	}
	m.order = append([]string(nil), m.order[m.head:]...)
	m.head = 0
}

// stat 在扫描期间返回本次扫描缓存的状态；memo 为 nil 时等价于 os.Stat。
// 只缓存成功结果：失败（权限、被占用）仍旧每次直查，保留原来的重试余地。
// 条数超过上限时按插入顺序小批淘汰最旧条目，而不是整表清空，避免大库反复
// 重新 stat 最近仍在处理的曲目。
func statWithMemo(path string, memo *statMemo) (os.FileInfo, error) {
	if memo == nil {
		return os.Stat(path)
	}
	memo.mu.Lock()
	if fi, ok := memo.items[path]; ok {
		memo.mu.Unlock()
		return fi, nil
	}
	memo.mu.Unlock()
	fi, err := os.Stat(path)
	if err != nil {
		return fi, err
	}
	memo.mu.Lock()
	if _, ok := memo.items[path]; ok {
		// 并发 worker 可能在 os.Stat 期间已经写入同一条，保留已有缓存并不重复入队。
		memo.mu.Unlock()
		return fi, nil
	}
	if len(memo.items) >= memo.limit {
		batch := memo.limit / 4
		if batch < 1 {
			batch = 1
		}
		removed := 0
		for removed < batch && memo.head < len(memo.order) {
			old := memo.order[memo.head]
			memo.head++
			if _, ok := memo.items[old]; ok {
				delete(memo.items, old)
				removed++
			}
		}
		memo.compactLocked()
	}
	memo.items[path] = fi
	memo.order = append(memo.order, path)
	memo.mu.Unlock()
	return fi, nil
}

// statScan 是扫描之外的直查入口，行为与 os.Stat 一致。
func statScan(path string) (os.FileInfo, error) {
	return os.Stat(path)
}
