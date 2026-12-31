package repo

// 曲库仓储对宿主的少数依赖通过 Hooks 注入，避免子包反向 import store：
// 当前数据目录路径、日志、配置/曲库共用的原子写与损坏留档命名。

import (
	"fmt"
	"os"
	"sync"
	"time"
)

// Hooks 是仓储子包从装配层接收的外部依赖。未设置的字段保留内置默认值
// （默认值只用于仓储子包单测与独立调用，生产装配由 store 注入完整实现）。
type Hooks struct {
	LibraryPath       func() string
	Logf              func(level, msg string)
	AtomicWrite       func(path, data string) error
	CorruptBackupName func(path string) string
}

var (
	hooksMu sync.RWMutex
	hooks   = Hooks{
		LibraryPath:       func() string { return "" },
		Logf:              func(string, string) {},
		AtomicWrite:       func(path, data string) error { return os.WriteFile(path, []byte(data), 0o644) }, // #nosec G306 -- 仅仓储包单测默认实现，生产由 store 注入原子写与权限策略
		CorruptBackupName: defaultCorruptBackupName,
	}
)

// Configure 注入宿主实现。store 在包初始化时调用一次；仓储包单测用它
// 注入临时目录路径。未提供的字段不覆盖已有实现。
func Configure(h Hooks) {
	hooksMu.Lock()
	defer hooksMu.Unlock()
	if h.LibraryPath != nil {
		hooks.LibraryPath = h.LibraryPath
	}
	if h.Logf != nil {
		hooks.Logf = h.Logf
	}
	if h.AtomicWrite != nil {
		hooks.AtomicWrite = h.AtomicWrite
	}
	if h.CorruptBackupName != nil {
		hooks.CorruptBackupName = h.CorruptBackupName
	}
}

func libraryPath() string {
	hooksMu.RLock()
	fn := hooks.LibraryPath
	hooksMu.RUnlock()
	return fn()
}

func logf(level, msg string) {
	hooksMu.RLock()
	fn := hooks.Logf
	hooksMu.RUnlock()
	fn(level, msg)
}

func writeAtomic(path, data string) error {
	hooksMu.RLock()
	fn := hooks.AtomicWrite
	hooksMu.RUnlock()
	return fn(path, data)
}

func corruptBackupName(path string) string {
	hooksMu.RLock()
	fn := hooks.CorruptBackupName
	hooksMu.RUnlock()
	return fn(path)
}

// defaultCorruptBackupName 生成纳秒级唯一留档名，并在极端情况下（时钟精度不足或
// 同名文件已存在）追加序号，避免同一秒内连续两次损坏时改名互相覆盖/失败。
func defaultCorruptBackupName(path string) string {
	base := fmt.Sprintf("%s.corrupt-%d", path, time.Now().UnixNano())
	name := base
	for i := 1; i < 100; i++ {
		if _, err := os.Stat(name); os.IsNotExist(err) {
			return name
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
	return fmt.Sprintf("%s-%d", base, time.Now().UnixNano())
}
