package store

// 新音乐目录的后台体检：入队、批处理循环、超时看门狗与待取警告。
import (
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/storage"
)

// enqueueDirCheck 追加一批目录检查。正常情况下全局只有一个 worker；
// 若它被存储卡死，看门狗会放弃这一代并交给新 worker，最多放弃 dirCheckMaxStuck 个。
func enqueueDirCheck(dirs []string, silent bool) *dirCheckBatch {
	if len(dirs) == 0 {
		return nil
	}
	dirCheckMu.Lock()
	if len(dirCheckQueue) >= dirCheckQueueMax || dirCheckAbandoned >= dirCheckMaxStuck {
		dirCheckMu.Unlock()
		return nil
	}
	b := &dirCheckBatch{dirs: dirs, silent: silent, ready: make(chan struct{})}
	dirCheckQueue = append(dirCheckQueue, b)
	start := !dirCheckRunning
	if start {
		dirCheckRunning = true
		dirCheckGen++
	}
	gen := dirCheckGen
	dirCheckMu.Unlock()
	if start {
		go dirCheckLoop(gen)
		go dirCheckWatchdog(gen)
	}
	return b
}

func dirCheckLoop(gen int) {
	for {
		dirCheckMu.Lock()
		if dirCheckGen != gen {
			// 已被看门狗放弃：不再消费队列（避免和新 worker 重复执行）。
			dirCheckMu.Unlock()
			return
		}
		if len(dirCheckQueue) == 0 {
			dirCheckRunning = false
			dirCheckInFlight = nil
			dirCheckMu.Unlock()
			return
		}
		b := dirCheckQueue[0]
		dirCheckQueue = dirCheckQueue[1:]
		dirCheckInFlight = b
		dirCheckInFlightAt = time.Now()
		fn := dirCheckFn // 在锁内取快照，避免与测试替换钩子并发读写
		dirCheckMu.Unlock()

		warns := fn(b.dirs)

		dirCheckMu.Lock()
		if dirCheckGen == gen {
			dirCheckInFlight = nil
		} else if dirCheckAbandoned > 0 {
			// 被放弃的 worker 终于返回：归还一个并发配额（存储重新响应）。
			dirCheckAbandoned--
		}
		dirCheckMu.Unlock()

		if b.silent {
			continue
		}
		// 结果先落到批次里再关 ready，等待方无论何时被唤醒都能读到。
		b.mu.Lock()
		b.result = warns
		toPending := b.late
		b.done = true
		b.mu.Unlock()
		close(b.ready)
		if toPending {
			// 调用方已经超时离开：结果先存着，设置页下次拉取体检结果时展示。
			dirCheckMu.Lock()
			appendDirCheckPendingLocked(warns)
			dirCheckMu.Unlock()
		}
	}
}

// dirCheckWatchdog 监视某一代 worker；单批超过 dirCheckStuckAfter 就判定卡死，
// 放弃该代并把队列交给新 worker。被放弃的 goroutine 无法强制取消（阻塞的
// syscall 只有进程退出才能解除），但数量被 dirCheckMaxStuck 严格限制。
func dirCheckWatchdog(gen int) {
	dirCheckMu.Lock()
	stuckAfter := dirCheckStuckAfter
	dirCheckMu.Unlock()
	tick := stuckAfter / 3
	if tick < 5*time.Millisecond {
		tick = 5 * time.Millisecond
	}
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for range ticker.C {
		dirCheckMu.Lock()
		if dirCheckGen != gen || !dirCheckRunning {
			dirCheckMu.Unlock()
			return
		}
		if dirCheckInFlight == nil || time.Since(dirCheckInFlightAt) < stuckAfter {
			dirCheckMu.Unlock()
			continue
		}
		// 当前这一代卡死：作废它。
		dirCheckAbandoned++
		dirCheckInFlight = nil
		if dirCheckAbandoned >= dirCheckMaxStuck || len(dirCheckQueue) == 0 {
			// 不再重启（可能存储已离线）：排队批次立刻写回明确原因，
			// 不让保存请求白等 2 秒超时；已超时离开的转 pending。
			failDirCheckQueueLocked()
			dirCheckQueue = nil
			dirCheckRunning = false
			dirCheckGen++
			dirCheckMu.Unlock()
			return
		}
		// 还有配额：换一代 worker 继续处理队列。
		dirCheckGen++
		newGen := dirCheckGen
		dirCheckMu.Unlock()
		go dirCheckLoop(newGen)
		go dirCheckWatchdog(newGen)
		return
	}
}

// waitDirCheck 等待本次检查最多 2 秒。超时不取消检查（阻塞的 syscall 无法取消），
// 迟到结果会转成 pending 提示；存储彻底卡死时由看门狗兜底并返回明确提示。
func waitDirCheck(dirs []string) []string {
	if len(dirs) == 0 {
		return nil
	}
	b := enqueueDirCheck(dirs, false)
	if b == nil {
		return []string{"目录权限检查暂不可用（存储可能长时间无响应或排队过多），配置已保存；请检查存储后在设置页手动全库体检"}
	}
	dirCheckMu.Lock()
	wait := dirCheckWait
	dirCheckMu.Unlock()
	select {
	case <-b.ready:
		b.mu.Lock()
		out := b.result
		b.mu.Unlock()
		return out
	case <-time.After(wait):
		b.mu.Lock()
		if b.done {
			// 结果其实已经就绪，只是刚好撞上超时分支：直接取走。
			out := b.result
			b.mu.Unlock()
			return out
		}
		b.late = true
		b.mu.Unlock()
		return []string{"新增目录权限检查超时（目录可能在休眠的网络盘上），配置已保存；检查结果稍后显示在设置页「目录权限体检」区"}
	}
}

// WaitDirCheckIdle 等待后台的「新增目录写权限探测」批次全部执行完，最多等 timeout。
// 探测会在被检查的目录里建一个 .mld-write-test-* 探针文件再删掉。CLI 保存目录后
// 需要等它收尾再退出，测试也需要在 t.TempDir 清理前等它收尾，否则清理会报
// "directory not empty"（CI 上偶发）。
// 返回 false 表示超时：worker 被坏存储卡住或仍有被看门狗放弃、尚未返回的探测，
// 调用方自行决定是否视为失败；此时不能返回 true，否则调用方会误以为目录已安全。
func WaitDirCheckIdle(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		dirCheckMu.Lock()
		idle := !dirCheckRunning && len(dirCheckQueue) == 0 &&
			dirCheckInFlight == nil && dirCheckAbandoned == 0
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

// TakePendingDirWarnings 返回并清空超时批次后来才完成的失败提示，
// 由 /api/dirprobe 随体检结果一起带给前端。
func TakePendingDirWarnings() []string {
	dirCheckMu.Lock()
	defer dirCheckMu.Unlock()
	out := dirCheckPending
	dirCheckPending = nil
	return out
}

// cachedConfigOrLoad 取当前配置（优先缓存，未命中落盘读一次）；仅用于
// 保存配置前后的新增目录对比，保存是低频操作，多一次读取可忽略。
// cachedConfigOrLoadLocked 供已持有 cfgMu 的保存路径使用，避免 cache miss
// 时 loadConfig 在损坏隔离分支重复加同一把非重入锁。
func cachedConfigOrLoadLocked() Obj {
	if cfg, ok := cachedConfig(); ok {
		return cfg
	}
	return loadConfig(true)
}

// checkNewMusicDirs 只检查本次新增的音乐目录能否写入，不遍历子目录。
// 返回每条失败提示，供保存接口原样展示给用户。
func checkNewMusicDirs(dirs []string) []string {
	var warns []string
	for _, d := range dirs {
		if err := storage.CheckDirAccessWithLog(d, true, func(msg string) { Logf("WARN", msg) }); err != nil {
			msg := "新增音乐目录权限检查未通过：" + storage.DescribeFSAccessError(err, d, true)
			Logf("WARN", msg)
			warns = append(warns, msg)
		}
	}
	return warns
}
