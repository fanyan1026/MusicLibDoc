package store

import (
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/pathguard"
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

// normalizeLockKey 把路径统一成「绝对 + 解析软链 + 大小写不敏感文件系统归一」
// 的锁键（Windows、macOS、Linux 上的 SMB/CIFS 等共用 pathguard 判定）。
// 只影响锁的 key，不改变实际写入路径；否则同一文件经软链或大小写不同的路径
// 并发写入会拿到两把不同的锁，互相覆盖。
func normalizeLockKey(path string) string {
	return normalizeLockKeyFor(path, pathguard.CaseInsensitive)
}

func normalizeLockKeyFor(path string, caseInsensitive func(string) bool) string {
	key, err := filepath.Abs(path)
	if err != nil {
		key = filepath.Clean(path)
	}
	if resolved, err := pathguard.ResolveSymlinks(key); err == nil {
		key = resolved
	} else if resolvedDir, err := pathguard.ResolveSymlinks(filepath.Dir(key)); err == nil {
		// 新建 .lrc 时目标还不存在，解析会失败；至少解析父目录的软链/junction。
		key = filepath.Join(resolvedDir, filepath.Base(key))
	}
	if caseInsensitive(key) {
		key = strings.ToLower(key)
	}
	return key
}

// LockPath 返回同路径互斥的解锁函数，供改写歌词/音频前后串行化。
func LockPath(path string) func() {
	return LockPaths(path)
}

// LockPaths 按排序后的归一化键一次锁住多条路径，供改名这类同时涉及
// 旧路径、新路径、随行歌词的操作使用。所有多路径调用都按同一顺序加锁，
// 单路径调用也只拿一把锁，因此不会出现 A 等 B、B 等 A 的死锁。
// 返回的解锁函数可安全重复调用。
func LockPaths(paths ...string) func() {
	seen := make(map[string]struct{}, len(paths))
	keys := make([]string, 0, len(paths))
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		key := normalizeLockKey(p)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return func() {}
	}
	sort.Strings(keys)
	pathLocksMu.Lock()
	entries := make([]*pathLockEntry, len(keys))
	for i, key := range keys {
		e := pathLocks[key]
		if e == nil {
			e = &pathLockEntry{}
			pathLocks[key] = e
		}
		e.refs++
		entries[i] = e
	}
	pathLocksMu.Unlock()

	for _, e := range entries {
		e.mu.Lock()
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			for i := len(entries) - 1; i >= 0; i-- {
				entries[i].mu.Unlock()
			}
			pathLocksMu.Lock()
			for i, e := range entries {
				e.refs--
				if e.refs == 0 && pathLocks[keys[i]] == e {
					delete(pathLocks, keys[i])
				}
			}
			pathLocksMu.Unlock()
		})
	}
}
