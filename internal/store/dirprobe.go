package store

// 目录写权限自检：run-as package 降权部署下，管理员很容易漏勾某个目录/子目录
// 的 ACL——扫描（读）正常、写歌词/封面时才批量失败，且错误是泛化的
// permission denied，不知道是哪个目录、哪一层权限不够。
//
// 设计要点（避免副作用）：
//   - 只在「启动」和「music_dirs 配置变化」时后台探测，结果缓存在内存；
//     /api/dirprobe 只读缓存，前端轮询路径（/api/health、/api/library）绝不写盘，
//     不破坏 2.3.04 起的降频/防唤醒设计。
//   - 探测 = CreateTemp + Remove，每个目录 2 次块层 IO；每个音乐根最多探测
//     dirProbeMaxDirs 个目录，超大库不会一次写几千个临时文件。
//   - 探测结果只代表「目录能建/删新文件」，不代表目录里每个已有文件都可写
//     （写已存在文件看文件本身的 ACL，POSIX/Windows 都如此）；UI 需注明。
//   - 临时文件删除失败只记日志，文件名带固定前缀 .mld-write-test- 便于识别清理。

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

const (
	dirProbeFilePrefix = ".mld-write-test-"
	// 每个音乐根最多探测的目录数（含根本身）。子目录超过这个数就标记 truncated，
	// 提示管理员用「重新探测」或人工检查剩余目录。
	dirProbeMaxDirs     = 500
	dirProbeMaxFailList = 8
)

// DirProbe 是单个音乐根的探测结果。
type DirProbe struct {
	Dir       string   `json:"dir"`       // 音乐根的绝对路径
	Readable  bool     `json:"readable"`  // 能否列出目录内容（扫描需要）
	Writable  bool     `json:"writable"`  // 根目录能否建/删临时文件
	SubTotal  int      `json:"sub_total"` // 发现的子目录数（不含根）；截断时为下界（≥），非精确总数
	Checked   int      `json:"checked"`   // 实际写探测过的目录数（含根）
	Truncated bool     `json:"truncated"` // 子目录超过上限，未全部探测/计数
	Failed    []string `json:"failed"`    // 前 N 个不可写的目录绝对路径（含根，若根不可写）
	At        string   `json:"at"`        // 探测完成时间
}

var (
	dirProbeMu      sync.Mutex
	dirProbeResults []DirProbe
	dirProbeBusy    sync.Mutex
	dirProbeRunning atomic.Bool
	dirProbeAt      time.Time
	// dirProbeDirty 表示「配置变化过，但自动重探被 guard 推迟还没跑」。
	// 任务槽位释放时由 MaybeRetryDirProbe 补跑，避免提示了探测却永远没发生。
	dirProbeDirty atomic.Bool
)

// AutoProbeEnabled 控制自动重探（保存配置触发的那轮）是否生效。生产入口
// main.go 置位；测试不置位——测试用 t.TempDir 做 music_dirs 再调 SaveConfig，
// 后台探测 goroutine 会往里建临时文件，与 TempDir 清理 RemoveAll 打架
// （Linux/CI 偶发 "directory is not empty"）。手动 /api/dirprobe/refresh 不受此开关影响。
var AutoProbeEnabled atomic.Bool

// AutoProbeGuard 由上层（main.go）注入：返回 false 表示现在不适合探测
// （如扫描 / 修复任务正在写音乐目录，避免叠加 IO / 撞目录）。nil 表示不设限。
var AutoProbeGuard func() bool

// probeDirWritable 在 dir 里建一个临时文件再删掉，报告该目录是否可写。
func probeDirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, dirProbeFilePrefix+"*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close() // 只读探测句柄，关闭失败不影响探测结果
	// 删除失败只留日志级痕迹：前缀固定，sweepStaleTxFiles 类清理可识别。
	if err := os.Remove(name); err != nil {
		Logf("WARN", "写权限探测临时文件删除失败（可手工清理）: "+name+" "+err.Error())
	}
	return true
}

// probeOneRoot 探测一个音乐根：根 + 前 dirProbeMaxDirs-1 个子目录。
func probeOneRoot(root string, excludes map[string]bool) DirProbe {
	p := DirProbe{Dir: root}
	// 可读性：能列出目录内容（扫描的最基本前提）。ReadDir 失败后面也无从谈起。
	if _, err := os.ReadDir(root); err != nil {
		p.Failed = append(p.Failed, root)
		p.At = time.Now().Format("2006-01-02 15:04:05")
		return p
	}
	p.Readable = true
	p.Writable = probeDirWritable(root)
	p.Checked = 1
	if !p.Writable {
		p.Failed = append(p.Failed, root)
	}
	// WalkDir 保证字典序，失败列表稳定可复现。排除判定与扫描/watch 同口径：
	// exclude_dirs 存的是目录名（basename），且跳过隐藏目录——否则 @eaDir、
	// #recycle、.git 这类目录会被逐个 CreateTemp 探测，只读系统目录还会被
	// 误报成「不可写」。命中排除/隐藏即 SkipDir，整棵子树不再下钻。
	var children []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			// 子目录不可读本身就是要报的问题：静默跳过会让自检全绿，
			// 而扫描/写歌词仍在该目录失败。计入 Failed 并跳过整棵子树。
			if d == nil || d.IsDir() {
				if len(p.Failed) < dirProbeMaxFailList {
					p.Failed = append(p.Failed, path)
				}
				return fs.SkipDir
			}
			return nil
		}
		if !d.IsDir() || path == root {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || excludes[d.Name()] {
			return fs.SkipDir
		}
		if len(children) >= dirProbeMaxDirs-1 {
			return fs.SkipAll
		}
		children = append(children, path)
		p.SubTotal++
		return nil
	})
	if len(children) >= dirProbeMaxDirs-1 {
		p.Truncated = true
	}
	for _, path := range children {
		if probeDirWritable(path) {
			continue
		}
		if len(p.Failed) < dirProbeMaxFailList {
			p.Failed = append(p.Failed, path)
		}
	}
	p.Checked += len(children)
	p.At = time.Now().Format("2006-01-02 15:04:05")
	return p
}

// runDirProbes 同步探测所有音乐根。调用方负责放到 goroutine 里。
func runDirProbes(cfg Obj) {
	dirs := MusicDirs(cfg)
	if len(dirs) == 0 {
		dirProbeMu.Lock()
		dirProbeResults = nil
		dirProbeAt = time.Now()
		dirProbeMu.Unlock()
		return
	}
	excludes := ExcludeDirs(cfg)
	out := make([]DirProbe, 0, len(dirs))
	for _, d := range dirs {
		out = append(out, probeOneRoot(d, excludes))
	}
	dirProbeMu.Lock()
	dirProbeResults = out
	dirProbeAt = time.Now()
	dirProbeMu.Unlock()
	total := 0
	for _, p := range out {
		total += p.Checked
	}
	Logf("INFO", "目录写权限自检完成，共探测 "+strconv.Itoa(total)+" 个目录")
}

// ProbeMusicDirs 在后台探测音乐目录写权限（启动 / 配置变化 / 手动刷新共用）。
// 已有一轮在跑时不重复起；DirProbeRunning 让调用方（API/前端）能区分
// 「新起了一轮」和「已被拒绝（探测进行中）」。
func probeMusicDirsSync() {
	if !dirProbeBusy.TryLock() {
		return
	}
	dirProbeRunning.Store(true)
	defer func() {
		dirProbeRunning.Store(false)
		dirProbeBusy.Unlock()
		retryDirProbeIfDirty()
	}()
	// 拿到锁就保证会完整跑一轮，此时清 dirty 才安全：若清完锁没抢到
	// （TryLock 失败），这轮补探会被静默丢弃且再也不会发生。抢锁失败时
	// dirty 保持置位，由下一个任务槽位释放继续补跑。期间若又有配置变化，
	// SaveConfig 会重新置 dirty，探测结束后由 retryDirProbeIfDirty 补跑。
	dirProbeDirty.Store(false)
	runDirProbes(LoadConfig())
}

// ProbeMusicDirsOnce 手动刷新入口：原子地「抢锁 + 起后台探测」，抢到才算
// started。返回 false 表示已有一轮在跑（本轮被拒绝），API 据此返回准确的
// already_running，消除先查询后启动之间的 TOCTOU 窗口。
func ProbeMusicDirsOnce() bool {
	if !dirProbeBusy.TryLock() {
		return false
	}
	dirProbeRunning.Store(true)
	go func() {
		defer func() {
			dirProbeRunning.Store(false)
			dirProbeBusy.Unlock()
			retryDirProbeIfDirty()
		}()
		// 手动刷新也是完整的一轮，同样清 dirty：否则配置变更触发的排队
		// 状态在手动探测完成后会一直挂着（UI 永远显示「等任务结束补探」）。
		dirProbeDirty.Store(false)
		runDirProbes(LoadConfig())
	}()
	return true
}

// retryDirProbeIfDirty 一轮探测完成后，若期间又有配置变化被记成 dirty，
// 用最新配置再补一轮；guard 拒绝时留给 MaybeRetryDirProbe 在槽位释放时补。
func retryDirProbeIfDirty() {
	if !AutoProbeEnabled.Load() || !dirProbeDirty.Load() {
		return
	}
	if AutoProbeGuard != nil && !AutoProbeGuard() {
		return
	}
	go probeMusicDirsSync()
}

// DirProbeRunning 报告当前是否有一轮探测正在进行。
func DirProbeRunning() bool {
	return dirProbeRunning.Load()
}

// maybeReprobeMusicDirs 自动重探的统一入口：开关 + 上层安全判断都过了才起。
// guard 拒绝（有扫描/修复等任务在写盘）时置 dirty 标志，等任务结束后由
// MaybeRetryDirProbe 补跑——而不是悄悄丢掉这轮探测。
func maybeReprobeMusicDirs() {
	if !AutoProbeEnabled.Load() {
		return
	}
	if AutoProbeGuard != nil && !AutoProbeGuard() {
		dirProbeDirty.Store(true)
		return
	}
	// 抢不到锁说明已有一轮在跑；置 dirty，让那轮结束后用新配置补跑，
	// 不能静默丢失这次配置变化（此前直接 go probeMusicDirsSync() 失败就丢了）。
	if !ProbeMusicDirsOnce() {
		dirProbeDirty.Store(true)
	}
}

// MaybeRetryDirProbe 在任务槽位释放后调用：补跑被 guard 推迟的自动重探。
// 不在这里提前清 dirty——清了再起 goroutine，若此刻恰有一轮探测在跑，
// 新起的这轮会被 TryLock 拒绝，dirty 已清，这轮补探就永久丢了。
// 真正的清理由 probeMusicDirsSync 拿到锁后完成。
func MaybeRetryDirProbe() {
	if !AutoProbeEnabled.Load() || !dirProbeDirty.Load() {
		return
	}
	if AutoProbeGuard != nil && !AutoProbeGuard() {
		return
	}
	go probeMusicDirsSync()
}

// DirProbeDirty 报告是否有「被推迟、还没补跑」的自动重探。
func DirProbeDirty() bool {
	return dirProbeDirty.Load()
}

// DirProbeResults 返回缓存的上次探测结果（克隆）；从未探测过时为空。
func DirProbeResults() []DirProbe {
	dirProbeMu.Lock()
	defer dirProbeMu.Unlock()
	if dirProbeResults == nil {
		return nil
	}
	out := make([]DirProbe, len(dirProbeResults))
	for i, p := range dirProbeResults {
		// Failed 切片也要拷一份：浅拷贝会让调用方与缓存共享底层数组。
		if len(p.Failed) > 0 {
			p.Failed = append([]string(nil), p.Failed...)
		}
		out[i] = p
	}
	return out
}

// DirProbeAt 返回上次探测完成时间；零值表示还没探测过。
func DirProbeAt() time.Time {
	dirProbeMu.Lock()
	defer dirProbeMu.Unlock()
	return dirProbeAt
}

// musicDirsSignature 计算音乐目录 + 排除目录的稳定签名，用于判断配置是否变了。
// 排除集合排序后拼接，同集合不同顺序签名一致。
func musicDirsSignature(cfg Obj) string {
	sig := ""
	for _, d := range MusicDirs(cfg) {
		sig += core.Str(d) + "\x00"
	}
	sig += "|excl:"
	keys := make([]string, 0, 8)
	for k := range ExcludeDirs(cfg) {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		sig += k + "\x00"
	}
	return sig
}
