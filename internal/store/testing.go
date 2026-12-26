package store

import (
	"time"
)

// 本文件只放「跨包测试需要、但生产路径不调用」的入口。
//
// 为什么不放 export_test.go：cmd/musiclibdoc 的集成测试在别的包，_test.go 里的
// 符号对外不可见。这里的函数没有任何生产调用点，链接器会把它们丢掉，不进二进制。
// 同包测试专用的入口仍然放 export_test.go，不要往这里加。
// 生产代码真的需要的访问器（DataDir/LogFile/IsAudioExt/LockPath）放在
// config.go、pathlock.go 的定义处，不要在这里做转发壳。

// ConfigFile 返回配置文件路径，供配置损坏场景的测试改写后重读。
func ConfigFile() string { return cfgPath() }

// InitPathsForTest 按测试给的目录重设路径，并丢弃内存里的曲库快照：
// 路径换了但 currentDB 还是上一个用例的，后续读库和落盘都会串到旧数据。
func InitPathsForTest() {
	InitPaths()
	ResetDBForTest()
}

// ResetDBForTest 丢弃内存里的曲库快照（连同损坏保护标记与数据版本），
// 让测试改写 dbFile 之后从新位置重新加载。InitPaths 只换路径，不动内存库，
// 用例之间会带着上一份曲库继续跑。
func ResetDBForTest() {
	dbMu.Lock()
	defer dbMu.Unlock()
	currentDB = nil
	// 测试换库时保持单调递增：派生缓存按 dataVersion 失效，归零会让
	// 上一个临时库的缓存键与下一个库重合。
	dataVersion.Add(1)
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

// PathLockHeld 报告该路径当前是否还留有锁条目，供测试验证引用计数释放。
func PathLockHeld(path string) bool {
	pathLocksMu.Lock()
	defer pathLocksMu.Unlock()
	_, ok := pathLocks[normalizeLockKey(path)]
	return ok
}

// NormalizeLockKey 归一化路径锁键，供跨包测试验证等价路径落到同一把锁。
func NormalizeLockKey(path string) string { return normalizeLockKey(path) }

// SetAllowedSymlinkTargetsForTest 直接重置软链目标白名单快照，供不走配置
// 保存路径的跨包测试模拟管理员授权；生产代码通过配置加载/保存维护快照。
func SetAllowedSymlinkTargetsForTest(dirs []string) { setAllowedSymlinkTargets(dirs) }

// NewChange 创建一个空的显式变更集，供跨包测试直接构造变更。
func NewChange() *Change { return newChange() }

// ResetWriteTempSweepGateForTest 清空写入临时文件清扫节流状态，供跨包测试在
// 同一目录连续触发清扫。
func ResetWriteTempSweepGateForTest() { resetWriteTempSweepGate() }
