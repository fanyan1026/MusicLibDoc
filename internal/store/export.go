package store

import (
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// 手工维护：本文件只保留必须导出的别名与真实现，勿由迁移脚本覆盖。

// AudioExt 返回受支持音频扩展名集合的副本，调用方改动不会影响包内共享状态。
func AudioExt() map[string]bool {
	cp := make(map[string]bool, len(audioExt))
	for ext, ok := range audioExt {
		cp[ext] = ok
	}
	return cp
}

// IsAudioExt 报告 ext 是否为受支持的音频扩展名。
// 生产热路径用它，避免每次调用都构造一份副本。
func IsAudioExt(ext string) bool { return audioExt[ext] }

func DataDir() string    { return dataPath() }
func LogFile() string    { return logPath() }
func ConfigFile() string { return cfgPath() }
func InitPathsForTest()  { InitPaths() }

// ResetDBForTest 丢弃内存里的曲库快照（连同损坏保护标记与数据版本），
// 让测试改写 dbFile 之后从新位置重新加载。InitPaths 只换路径，不动内存库，
// 用例之间会带着上一份曲库继续跑。
func ResetDBForTest() {
	dbMu.Lock()
	defer dbMu.Unlock()
	currentDB = nil
	dataVersion.Store(0)
	dbCorrupt.Store(false)
}

// WaitDirCheckIdle 等待后台的「新增目录写权限探测」批次全部执行完，最多等 timeout。
// 探测会在被检查的目录里建一个 .mld-write-test-* 探针文件再删掉。测试把同一个
// 临时目录既当数据目录又当音乐目录时，如果不等后台收敛就结束测试，探针可能刚好
// 落在 t.TempDir 的 RemoveAll 窗口里，清理会报 "directory not empty"（CI 上偶发）。
// 返回 false 表示超时：worker 被坏存储卡住，调用方自行决定是否视为失败。
func WaitDirCheckIdle(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		dirCheckMu.Lock()
		idle := !dirCheckRunning && len(dirCheckQueue) == 0
		dirCheckMu.Unlock()
		if idle {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(time.Millisecond)
	}
}

// pathLocks 用带引用计数的普通 map 管理写路径锁：最后一个使用者释放后立刻删除条目，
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

// PathLockHeld 报告该路径当前是否还留有锁条目，供测试验证引用计数释放。
func PathLockHeld(path string) bool {
	pathLocksMu.Lock()
	defer pathLocksMu.Unlock()
	_, ok := pathLocks[normalizeLockKey(path)]
	return ok
}

// NormalizeLockKey 归一化路径锁键，供跨包测试验证等价路径落到同一把锁。
func NormalizeLockKey(path string) string { return normalizeLockKey(path) }
