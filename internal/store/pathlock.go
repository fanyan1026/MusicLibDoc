package store

import (
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// 写路径锁：同一路径（含软链、Windows 大小写等价写法）在进程内互斥。
// 改写歌词/音频、写封面这类「读-改-写」必须串起来，否则并发会互相覆盖。

// pathLockEntry 用带引用计数的条目管理一把锁：最后一个使用者释放后立刻删除条目，
// 避免长跑服务每写一个新文件就永久留一把锁。
type pathLockEntry struct {
	mu   sync.Mutex
	refs int
}

var (
	pathLocksMu sync.Mutex
	pathLocks   = map[string]*pathLockEntry{}
)

// normalizeLockKey 把路径统一成「绝对 + 解析软链 + Windows 大小写归一」的锁键。
// 只影响锁的 key，不改变实际写入路径；否则同一文件经软链或大小写不同的路径
// 并发写入会拿到两把不同的锁，互相覆盖。
func normalizeLockKey(path string) string {
	key, err := filepath.Abs(path)
	if err != nil {
		key = filepath.Clean(path)
	}
	if resolved, err := filepath.EvalSymlinks(key); err == nil {
		key = resolved
	} else if resolvedDir, err := filepath.EvalSymlinks(filepath.Dir(key)); err == nil {
		// 新建 .lrc 时目标还不存在，EvalSymlinks 会失败；至少解析父目录的软链。
		key = filepath.Join(resolvedDir, filepath.Base(key))
	}
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	return key
}

// LockPath 返回同路径互斥的解锁函数，供改写歌词/音频前后串行化。
func LockPath(path string) func() {
	key := normalizeLockKey(path)
	pathLocksMu.Lock()
	e := pathLocks[key]
	if e == nil {
		e = &pathLockEntry{}
		pathLocks[key] = e
	}
	e.refs++
	pathLocksMu.Unlock()

	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		pathLocksMu.Lock()
		e.refs--
		if e.refs == 0 {
			delete(pathLocks, key)
		}
		pathLocksMu.Unlock()
	}
}
