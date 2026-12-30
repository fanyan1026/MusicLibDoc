package store

// 目录访问权限：懒检测 + 手动全库体检。
//
// 历史实现会在启动和保存配置时自动遍历全部音乐目录、逐个建/删临时文件探测。
// 大库（几百上千个专辑目录）等于每次启动都把磁盘挨个叫醒一遍，而真正的权限
// 问题往往只发生在个别目录上。现在改成：
//
//   - 任务真正开始时只检查本任务涉及的根目录（扫描查可读，整理/写标签查可写），
//     失败直接中止并给出「哪个目录、哪种权限、怎么修」的中文提示；
//   - 子目录写入直接捕获真实错误，包装成同样的提示，只影响当前这一首/这张专辑；
//   - 只有用户主动点「全库体检」才遍历整库，不设目录上限，后台执行、可取消、
//     有进度；没体检过时 UI 显示「未体检」，不默认给全库打绿勾。
//
// 探测 = CreateTemp + Remove（每个目录 2 次块层 IO），只用于低频路径，绝不放进
// 任何轮询接口。

import (
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/dirprobe"
)

// DirProbeFailure 记录一个不可访问的目录及可执行的中文原因。
// 探测结果与引擎类型复用 internal/dirprobe，store 只保留状态机与配置适配。
type DirProbeFailure = dirprobe.Failure

// DirProbe 是单个音乐根的体检结果。
type DirProbe = dirprobe.Result

var (
	dirProbeMu      sync.Mutex
	dirProbeResults []DirProbe
	dirProbeAt      time.Time
	dirProbeBusy    sync.Mutex
	dirProbeRunning atomic.Bool
	dirProbeCancel  atomic.Bool
	dirProbeChecked atomic.Int64
	// dirProbeStartMu 串行化「启动体检 / 取消体检 / 作废旧结果」的状态切换，
	// 避免保存配置与用户点「全库体检」几乎同时发生时互相覆盖。
	dirProbeStartMu sync.Mutex
)

// probeLogf 把探测残留交给业务日志；storage 包本身不依赖日志实现。
func probeLogf(msg string) { Logf("WARN", msg) }

// probeOneRootFull 把 store 的取消标记、进度计数与根策略适配到探测引擎。
func probeOneRootFull(root string, dirs []string, excludes map[string]bool) DirProbe {
	policy := NewRootPolicy(dirs)
	return dirprobe.ProbeRootFull(dirprobe.Options{
		Root:     root,
		Excludes: excludes,
		AllowLink: func(logical string) bool {
			return policy.CheckLoose(logical).Allow
		},
		Logf:      probeLogf,
		Cancelled: dirProbeCancel.Load,
		OnChecked: func() { dirProbeChecked.Add(1) },
	})
}

// runFullDirProbe 同步体检所有音乐根。调用方负责放到 goroutine 里。
func runFullDirProbe(cfg *Config) {
	dirs := cfg.MusicDirs
	excludes := make(map[string]bool, len(cfg.ExcludeDirs))
	for _, d := range cfg.ExcludeDirs {
		excludes[d] = true
	}
	if dirs == nil {
		dirs = []string{}
	}
	out := make([]DirProbe, 0, len(dirs))
	for _, d := range dirs {
		if dirProbeCancel.Load() {
			break
		}
		out = append(out, probeOneRootFull(d, dirs, excludes))
	}
	// 取消检查和结果写入必须在同一把锁里完成：配置变更会先置取消标记，
	// 再等这把锁清空结果。这样旧体检要么先写完再被清空，要么直接放弃，
	// 不会在 MarkDirProbeStale 之后把旧目录结果重新写回来。
	dirProbeMu.Lock()
	if dirProbeCancel.Load() {
		dirProbeMu.Unlock()
		Logf("WARN", "Full-library health check cancelled; result not written")
		return
	}
	dirProbeResults = out
	dirProbeAt = time.Now()
	dirProbeMu.Unlock()
	total := 0
	for _, p := range out {
		total += p.Checked
	}
	Logf("INFO", "Full-library health check complete; checked "+strconv.Itoa(total)+" directories")
}

// StartDirProbe 手动全库体检入口：原子地「抢锁 + 起后台体检」，抢到才算
// started。返回 false 表示已有一轮在跑，API 据此返回准确的 already_running。
func StartDirProbe() bool {
	dirProbeStartMu.Lock()
	defer dirProbeStartMu.Unlock()
	if !dirProbeBusy.TryLock() {
		return false
	}
	dirProbeRunning.Store(true)
	dirProbeCancel.Store(false)
	dirProbeChecked.Store(0)
	go func() {
		// 体检崩了也要把 running/busy 复位，否则以后再点「体检」永远 TryLock 失败。
		defer RecoverLog("目录体检", nil)
		defer func() {
			dirProbeRunning.Store(false)
			dirProbeBusy.Unlock()
		}()
		runFullDirProbe(LoadConfigSnapshot())
	}()
	return true
}

// CancelDirProbe 请求中止正在进行的全库体检；未在运行时是空操作。
func CancelDirProbe() {
	dirProbeStartMu.Lock()
	defer dirProbeStartMu.Unlock()
	cancelDirProbeLocked()
}

func cancelDirProbeLocked() {
	dirProbeCancel.Store(true)
}

// DirProbeRunning 报告当前是否有一轮体检正在进行。
func DirProbeRunning() bool {
	return dirProbeRunning.Load()
}

// DirProbeChecked 返回本轮体检已检查的目录数（用于进度显示）。
func DirProbeChecked() int64 {
	return dirProbeChecked.Load()
}

// DirProbeResults 返回缓存的上次体检结果（克隆）；从未体检过时为空。
func DirProbeResults() []DirProbe {
	dirProbeMu.Lock()
	defer dirProbeMu.Unlock()
	return cloneDirProbeResultsLocked()
}

func cloneDirProbeResultsLocked() []DirProbe {
	if dirProbeResults == nil {
		return nil
	}
	out := make([]DirProbe, len(dirProbeResults))
	for i, p := range dirProbeResults {
		// Failed 切片也要拷一份：浅拷贝会让调用方与缓存共享底层数组。
		if len(p.Failed) > 0 {
			p.Failed = append([]DirProbeFailure(nil), p.Failed...)
		}
		out[i] = p
	}
	return out
}

func capDirProbeResultsLocked(limit int) []DirProbe {
	out := cloneDirProbeResultsLocked()
	for i := range out {
		out[i].FailedTotal = len(out[i].Failed)
		if limit > 0 && len(out[i].Failed) > limit {
			out[i].Failed = out[i].Failed[:limit]
			out[i].FailedTruncated = true
		}
	}
	return out
}

// DirProbeSnapshot 在同一把锁内取结果、完成时间和运行状态。分开调用时，
// 体检完成或 MarkDirProbeStale 清理的瞬间会读到「旧结果 + 零时间」或
// 「空结果 + 有时间」，前端会短暂显示「已体检但没有结果」或旧结果。
func DirProbeSnapshot(limit int) ([]DirProbe, time.Time, bool) {
	dirProbeMu.Lock()
	defer dirProbeMu.Unlock()
	return capDirProbeResultsLocked(limit), dirProbeAt, dirProbeRunning.Load()
}

// NewMusicDirs 返回本次配置里新增的音乐目录（旧配置没有的），
// 供保存配置时只对新增目录做一次单点写检查。
func NewMusicDirs(prev, cur Obj) []string {
	old := map[string]bool{}
	for _, d := range MusicDirs(prev) {
		old[strings.TrimSpace(d)] = true
	}
	var out []string
	seen := map[string]bool{}
	for _, d := range MusicDirs(cur) {
		d = strings.TrimSpace(d)
		if d == "" || old[d] || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out
}

// MarkDirProbeStale 配置变更（music_dirs 或 exclude_dirs 变化）后调用，清空旧体检结果。
// 同进程内用户改完目录配置，上一次体检的输入已经不匹配，继续显示会误导。
// 不删目录内容，只清 dirProbeResults / dirProbeAt，让 UI 回到「未体检」状态。
func MarkDirProbeStale() {
	// 与 StartDirProbe 共用一把锁：保证「检查是否在跑 + 置取消」不会被
	// 同时启动的体检绕过，避免旧一轮带着旧配置继续跑并回写结果。
	dirProbeStartMu.Lock()
	defer dirProbeStartMu.Unlock()
	if DirProbeRunning() {
		cancelDirProbeLocked()
	}
	dirProbeMu.Lock()
	dirProbeResults = nil
	dirProbeAt = time.Time{}
	dirProbeMu.Unlock()
	// 进度数字也归零：否则接口会返回「未体检 + checked=N」的自相矛盾状态。
	dirProbeChecked.Store(0)
}

// SameDirProbeInputs 比较两次体检的输入是否等价：music_dirs + exclude_dirs。
// 两者都做 TrimSpace、排序后比较——只重排不算变，只改排除目录必须算变。
func SameDirProbeInputs(a, b Obj) bool {
	return sameDirSet(MusicDirs(a), MusicDirs(b)) && sameDirMap(ExcludeDirs(a), ExcludeDirs(b))
}

func sameDirMap(a, b map[string]bool) bool {
	na, nb := normalizeDirMap(a), normalizeDirMap(b)
	if len(na) != len(nb) {
		return false
	}
	for k := range na {
		if !nb[k] {
			return false
		}
	}
	return true
}

func normalizeDirMap(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in))
	for k, v := range in {
		if k = strings.TrimSpace(k); k != "" && v {
			out[k] = true
		}
	}
	return out
}

func sameDirSet(a, b []string) bool {
	na, nb := normalizeDirList(a), normalizeDirList(b)
	if len(na) != len(nb) {
		return false
	}
	for i := range na {
		if na[i] != nb[i] {
			return false
		}
	}
	return true
}

func normalizeDirList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, d := range in {
		d = strings.TrimSpace(d)
		if d != "" {
			out = append(out, d)
		}
	}
	sort.Strings(out)
	return out
}
