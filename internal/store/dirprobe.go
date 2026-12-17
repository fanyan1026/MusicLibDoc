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
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const dirProbeFilePrefix = ".mld-write-test-"

// DirProbeFailure 记录一个不可访问的目录及可执行的中文原因。
type DirProbeFailure struct {
	Dir    string `json:"dir"`
	Reason string `json:"reason"`
}

// DirProbe 是单个音乐根的体检结果。
type DirProbe struct {
	Dir      string            `json:"dir"`       // 音乐根的绝对路径
	Readable bool              `json:"readable"`  // 能否列出目录内容（扫描需要）
	Writable bool              `json:"writable"`  // 根目录能否建/删临时文件
	SubTotal int               `json:"sub_total"` // 发现的子目录数（不含根）
	Checked  int               `json:"checked"`   // 实际检查过的目录数（含根）
	Failed   []DirProbeFailure `json:"failed"`    // 不可读/不可写的目录
	// FailedTotal 是该根真实的失败目录总数。接口只返回前 N 条时，
	// 前端仍能显示「Total N 个」，完整清单走 /api/dirprobe/failed 下载。
	FailedTotal     int    `json:"failed_total"`
	FailedTruncated bool   `json:"failed_truncated,omitempty"`
	At              string `json:"at"` // 体检完成时间
}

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

// CheckDirAccess 单点检查目录能否读取（扫描需要）或写入（整理/写标签需要）。
// needWrite 会建一个临时文件再删除；只应在任务启动、保存新增目录、手动体检时调用。
func CheckDirAccess(dir string, needWrite bool) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return fmt.Errorf("目录为空")
	}
	st, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("路径不是目录")
	}
	// 只验证「能不能列出内容」：不能把整个目录条目表读进内存。
	// 大单根库（几万个专辑目录）用 os.ReadDir 会在扫描启动瞬间分配一整份切片。
	d, err := os.Open(dir) // #nosec G304 -- dir 来自配置的音乐根，只做一次只读列举
	if err != nil {
		return err
	}
	_, rerr := d.Readdirnames(1)
	_ = d.Close()
	if rerr != nil && !errors.Is(rerr, io.EOF) {
		return rerr
	}
	if !needWrite {
		return nil
	}
	f, err := os.CreateTemp(dir, dirProbeFilePrefix+"*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close() // 只读探测句柄，关闭失败不影响探测结果
	// 删除失败不能一律当成功：飞牛的 ACL 可能允许「新建」但不允许「删除/改名」，
	// 这时体检说「可写」, got 封面落盘、整理改名照样失败，用户会以为权限已修好。
	// EBUSY 之类（杀毒/索引临时占用）不改变权限结论，只记日志。
	if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		// 这个文件删不掉就只能留在用户目录里，必须把完整路径写进日志：
		// 体检界面只显示目录级原因，不写这里的话修好 ACL 后没人知道还有残留。
		Logf("WARN", "Failed to delete the write-probe temporary file (can be cleaned manually): "+name+" "+err.Error())
		if errors.Is(err, fs.ErrPermission) || isReadOnlyFS(err) || isPermissionText(err) {
			// 只读挂载走 EROFS 提示；权限类再区分「能建不能删」，给出要勾的 ACL 项。
			if isReadOnlyFS(err) {
				return err
			}
			return &dirDeleteDeniedError{err: err}
		}
	}
	return nil
}

// isPermissionText 兜底识别不带 errno 的权限错误：标签库/歌词库有时只返回
// errors.New("permission denied")，没有 *os.PathError，无法用 errors.Is 判断。
// 不识别的话，用户只能看到裸的 permission denied，拿不到目录和授权位置。
func isPermissionText(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, s := range []string{"permission denied", "access is denied", "operation not permitted"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// dirDeleteDeniedError 标记「目录允许新建，但删除探测文件被拒」。
// 飞牛的 ACL 把「删除自身 / 删除子文件夹及文件」和创建分开授权（官方文档明确
// 支持「可上传但不可删除」），这种目录对我们其实不可写：原子写封面要 rename
// 覆盖、整理要移除源文件、失败回滚要删临时文件。带上标记是为了给出可照做的提示。
type dirDeleteDeniedError struct{ err error }

func (e *dirDeleteDeniedError) Error() string { return e.err.Error() }
func (e *dirDeleteDeniedError) Unwrap() error { return e.err }

// isDeleteDenied 判断是否为「能建不能删」的 ACL 场景。
func isDeleteDenied(err error) bool {
	var d *dirDeleteDeniedError
	return errors.As(err, &d)
}

// DescribeFSAccessError 把底层 errno 翻译成管理员能直接照做的中文提示。
// EROFS（存储池只读）与 EACCES/EPERM（ACL 没授权）修法不同，必须分开说。
func DescribeFSAccessError(err error, dir string, needWrite bool) string {
	if err == nil {
		return ""
	}
	action := "读取"
	if needWrite {
		action = "写入"
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "目录不存在：" + dir + "（存储池未挂载或路径填错）"
	case isReadOnlyFS(err):
		return dir + " 所在存储池当前为只读挂载（EROFS），应用无法" + action +
			"；请检查飞牛存储池状态（是否降级/写保护）后重试"
	case isDeleteDenied(err):
		// 按飞牛官方术语给出要勾的项：只给「授权该目录」会让人反复重试仍失败。
		return dir + " 允许新建文件但禁止删除/改名（ACL 缺少删除权限）；请到飞牛「设置 → 应用 → 乐库医生 → 访问权限」勾选「删除自身」「删除子文件夹及文件」，或直接改为「读写」后重试"
	case errors.Is(err, fs.ErrPermission) || isPermissionText(err):
		return "应用账号无权" + action + " " + dir +
			"。请到飞牛「设置 → 应用 → 乐库医生 → 访问权限」授权该目录后重试"
	default:
		return "无法" + action + " " + dir + "：" + err.Error()
	}
}

// dirWriteError 让 WrapDirWriteError 幂等：底层（如 store.AtomicWrite）已经
// 包过一层授权提示时，任务层再包不会叠出两段完全相同的文案。
type dirWriteError struct {
	msg string
	err error
}

func (e *dirWriteError) Error() string { return e.msg + ": " + e.err.Error() }
func (e *dirWriteError) Unwrap() error { return e.err }

// WrapDirWriteError 给写盘错误补上「哪个目录、哪种权限、怎么修」的上下文；
// 与权限无关的错误原样返回。保留 %w，调用方仍可用 errors.Is 判断根因。
// path 是文件路径，提示里用它的父目录。
func WrapDirWriteError(err error, path string) error {
	return WrapDirWriteErrorDir(err, filepath.Dir(path))
}

// WrapDirWriteErrorDir 与 WrapDirWriteError 相同，但 dir 本身就是出错的目录。
// 目录场景（MkdirAll、目录 rename、sidecar 复制）必须用它，否则提示会指到
// 上一级目录，用户按提示授权也修不好。
func WrapDirWriteErrorDir(err error, dir string) error {
	if err == nil {
		return nil
	}
	var already *dirWriteError
	if errors.As(err, &already) {
		return err
	}
	if !errors.Is(err, fs.ErrPermission) && !isReadOnlyFS(err) && !isPermissionText(err) {
		return err
	}
	return &dirWriteError{msg: DescribeFSAccessError(err, dir, true), err: err}
}

// CheckMusicRoots 在任务启动时检查一组根目录，把所有失败原因合并成一条提示。
// needWrite=false 用于扫描（只需要读），true 用于整理/写标签。
func CheckMusicRoots(dirs []string, needWrite bool) error {
	var msgs []string
	for _, d := range dirs {
		if strings.TrimSpace(d) == "" {
			continue
		}
		if err := CheckDirAccess(d, needWrite); err != nil {
			msgs = append(msgs, DescribeFSAccessError(err, d, needWrite))
		}
	}
	if len(msgs) == 0 {
		return nil
	}
	return fmt.Errorf("%s", strings.Join(msgs, "；"))
}

// probeOneRootFull 完整体检一个音乐根：根 + 全部子目录，不设数量上限。
func probeOneRootFull(root string, excludes map[string]bool) DirProbe {
	p := DirProbe{Dir: root}
	if err := CheckDirAccess(root, false); err != nil {
		p.Failed = append(p.Failed, DirProbeFailure{Dir: root, Reason: DescribeFSAccessError(err, root, false)})
		p.At = time.Now().Format("2006-01-02 15:04:05")
		return p
	}
	p.Readable = true
	dirProbeChecked.Add(1)
	if err := CheckDirAccess(root, true); err != nil {
		p.Failed = append(p.Failed, DirProbeFailure{Dir: root, Reason: DescribeFSAccessError(err, root, true)})
	} else {
		p.Writable = true
	}
	p.Checked = 1

	// 音乐根允许配成软链（如 /mnt/music -> 真实池目录）。CheckDirAccess 走 os.Stat
	// 会跟随软链，但 WalkDir 不跟随，直接遍历软链根只会得到「1 directories、全绿」的假结论。
	// 这里按真实路径遍历，报告时再把前缀换回用户配置的路径。
	walkRoot := root
	if li, err := os.Lstat(root); err == nil && li.Mode()&os.ModeSymlink != 0 {
		real, err := filepath.EvalSymlinks(root)
		if err != nil || real == "" {
			// 软链解析不了（目标不存在/中途断开）时不能退回 WalkDir(root)：
			// 那样只会遍历到 1 directories，用户看到的是假的「全绿」。
			reason := "软链接无法解析（目标不存在或当前账号无权访问），未能检查子目录"
			if err != nil {
				reason += "：" + err.Error()
			}
			p.Failed = append(p.Failed, DirProbeFailure{Dir: root, Reason: reason})
			p.At = time.Now().Format("2006-01-02 15:04:05")
			return p
		}
		walkRoot = filepath.Clean(real)
	}
	display := func(p string) string {
		switch {
		case walkRoot == root, p == walkRoot:
			return p
		case strings.HasPrefix(p, walkRoot+string(os.PathSeparator)):
			return root + p[len(walkRoot):]
		}
		return p
	}

	// WalkDir 保证字典序，失败列表稳定可复现。排除判定与扫描/watch 同口径：
	// exclude_dirs 存目录名（basename），且跳过隐藏目录——否则 @eaDir、#recycle、
	// .git 这类目录会被逐个探测，只读系统目录还会被误报成「不可写」。
	var children []string
	_ = filepath.WalkDir(walkRoot, func(path string, d fs.DirEntry, err error) error {
		if dirProbeCancel.Load() {
			return fs.SkipAll
		}
		if err != nil {
			// 子目录不可读本身就是要报的问题：静默跳过会让体检全绿，
			// 而扫描/写歌词仍在该目录失败。计入 Failed 并跳过整棵子树。
			if d == nil || d.IsDir() {
				p.Failed = append(p.Failed, DirProbeFailure{Dir: display(path), Reason: DescribeFSAccessError(err, display(path), false)})
				return fs.SkipDir
			}
			return nil
		}
		if !d.IsDir() || path == walkRoot {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || excludes[d.Name()] {
			return fs.SkipDir
		}
		children = append(children, path)
		p.SubTotal++
		return nil
	})
	for _, path := range children {
		if dirProbeCancel.Load() {
			break
		}
		// 计数放在真正 CheckDirAccess 之后：录取目录时先加会让取消/中途失败
		// 时前端「已探测 N 个」大于实际检查数，看起来像体检漏跑。
		err := CheckDirAccess(path, true)
		p.Checked++
		dirProbeChecked.Add(1)
		if err != nil {
			p.Failed = append(p.Failed, DirProbeFailure{Dir: display(path), Reason: DescribeFSAccessError(err, display(path), true)})
		}
	}
	p.At = time.Now().Format("2006-01-02 15:04:05")
	return p
}

// runFullDirProbe 同步体检所有音乐根。调用方负责放到 goroutine 里。
func runFullDirProbe(cfg Obj) {
	dirs := MusicDirs(cfg)
	excludes := ExcludeDirs(cfg)
	out := make([]DirProbe, 0, len(dirs))
	for _, d := range dirs {
		if dirProbeCancel.Load() {
			break
		}
		out = append(out, probeOneRootFull(d, excludes))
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
		defer func() {
			dirProbeRunning.Store(false)
			dirProbeBusy.Unlock()
		}()
		runFullDirProbe(LoadConfig())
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

// DirProbeResultsCapped 返回深拷贝，并把每个根的 Failed 截断到 limit 条，
// 同时保留真实总数（FailedTotal）和截断标记。整库只读时失败目录可能有几千个，
// 全量塞进 /api/dirprobe 的 JSON 会明显变慢；完整清单由下载接口单独提供。
// limit<=0 表示不截断。
func DirProbeResultsCapped(limit int) []DirProbe {
	dirProbeMu.Lock()
	defer dirProbeMu.Unlock()
	return capDirProbeResultsLocked(limit)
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

// DirProbeAt 返回上次体检完成时间；零值表示还没体检过。
func DirProbeAt() time.Time {
	dirProbeMu.Lock()
	defer dirProbeMu.Unlock()
	return dirProbeAt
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

// SameMusicDirs 比较两个配置的 music_dirs 是否一致（忽略顺序、空项与首尾空格）。
func SameMusicDirs(a, b Obj) bool {
	return sameDirSet(MusicDirs(a), MusicDirs(b))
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
