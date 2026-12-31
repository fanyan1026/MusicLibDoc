package dirprobe

// 目录访问权限探测引擎：纯文件系统遍历与 CreateTemp/Remove 探测，
// 不持有全局状态、不依赖 store 配置；状态机与配置适配由调用方显式注入。

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/fswalk"
	"github.com/fanyan1026/MusicLibDoc/internal/pathguard"
	"github.com/fanyan1026/MusicLibDoc/internal/storage"
)

// Failure 记录一个不可访问的目录及可执行的中文原因。
type Failure struct {
	Dir    string `json:"dir"`
	Reason string `json:"reason"`
}

// DirProbe 是单个音乐根的体检结果。
type Result struct {
	Dir      string    `json:"dir"`       // 音乐根的绝对路径
	Readable bool      `json:"readable"`  // 能否列出目录内容（扫描需要）
	Writable bool      `json:"writable"`  // 根目录能否建/删临时文件
	SubTotal int       `json:"sub_total"` // 发现的子目录数（不含根）
	Checked  int       `json:"checked"`   // 实际检查过的目录数（含根）
	Failed   []Failure `json:"failed"`    // 不可读/不可写的目录
	// FailedTotal 是该根真实的失败目录总数。接口只返回前 N 条时，
	// 前端仍能显示「Total N 个」，完整清单走 /api/dirprobe/failed 下载。
	FailedTotal     int    `json:"failed_total"`
	FailedTruncated bool   `json:"failed_truncated,omitempty"`
	At              string `json:"at"` // 体检完成时间
}

// Options 是一次根目录完整体检所需的显式输入与回调。
type Options struct {
	Root      string
	Excludes  map[string]bool
	AllowLink func(logical string) bool
	Logf      func(msg string)
	Cancelled func() bool
	OnChecked func()
}

// child 同时记录物理路径（实际探测用）与逻辑路径（展示给用户看）。
type child struct {
	phys    string
	logical string
}

// walker 收集需要写入探测的子目录。遍历、软链跟进、按文件标识去重都由
// fswalk 统一实现；这里只把回调翻译成体检结果：逻辑路径展示、失败原因归类、
// 排除项与软链白名单沿用体检自己的口径。
type walker struct {
	p           *Result
	allowLink   func(string) bool
	excludes    map[string]bool
	walkRoot    string
	logicalRoot string
	children    []child
	cancelled   func() bool
}

func (w *walker) addFail(dir, reason string) {
	w.p.Failed = append(w.p.Failed, Failure{Dir: dir, Reason: reason})
}

// logicalPath 把物理遍历路径映射回用户配置根下的逻辑路径；根是软链时两者前缀不同。
func (w *walker) logicalPath(phys string) string {
	if w.walkRoot == w.logicalRoot {
		return phys
	}
	rel, err := filepath.Rel(w.walkRoot, phys)
	if err != nil || rel == "." {
		return w.logicalRoot
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return phys
	}
	return filepath.Join(w.logicalRoot, rel)
}

// onDirRead 只在子目录成功读取后记录；不可读目录由 onError 记失败且不计数。
func (w *walker) onDirRead(e fswalk.Entry) {
	if e.IsRoot {
		return
	}
	logical := w.logicalPath(e.Path)
	w.children = append(w.children, child{phys: e.Path, logical: logical})
	w.p.SubTotal++
}

func (w *walker) onError(e fswalk.Entry, err error) {
	logical := w.logicalPath(e.Path)
	if e.Kind == fswalk.KindBrokenLink {
		w.addFail(logical, "软链接无法解析（目标不存在或当前账号无权访问）："+err.Error())
		return
	}
	w.addFail(logical, storage.DescribeFSAccessError(err, logical, false))
}

func (w *walker) walk() {
	_ = fswalk.Walk(w.walkRoot, fswalk.Options{
		FollowDirLinks: true,
		LinkAllowed: func(phys string) bool {
			// 体检会实际建临时文件，库内软链只能指向已配置根或白名单目标。
			return w.allowLink(w.logicalPath(phys))
		},
		SkipName: func(name string, _ bool) bool {
			return strings.HasPrefix(name, ".") || w.excludes[name]
		},
		Stop: w.cancelled,
		OnDirRead: func(e fswalk.Entry, _ []os.DirEntry) error {
			w.onDirRead(e)
			return nil
		},
		OnError: func(e fswalk.Entry, err error) error {
			w.onError(e, err)
			return nil
		},
	})
}

// ProbeRootFull 完整体检一个音乐根：根 + 全部子目录，不设数量上限。
// opts.AllDirs 是全部已配置音乐根（含当前根），用于校验子目录软链是否仍在允许范围内。
func ProbeRootFull(opts Options) Result {
	root := opts.Root
	logf := opts.Logf
	if logf == nil {
		logf = func(string) {}
	}
	probeLog := logf
	cancelled := opts.Cancelled
	if cancelled == nil {
		cancelled = func() bool { return false }
	}
	onChecked := opts.OnChecked
	if onChecked == nil {
		onChecked = func() {}
	}
	allowLink := opts.AllowLink
	if allowLink == nil {
		allowLink = func(string) bool { return false }
	}
	p := Result{Dir: root}
	if h := storage.ProbeWithLog(root, false, probeLog); !h.OK() {
		p.Failed = append(p.Failed, Failure{Dir: root, Reason: h.Message(false)})
		p.FailedTotal = len(p.Failed)
		p.At = time.Now().Format("2006-01-02 15:04:05")
		return p
	}
	p.Readable = true
	onChecked()
	if h := storage.ProbeWithLog(root, true, probeLog); !h.OK() {
		p.Failed = append(p.Failed, Failure{Dir: root, Reason: h.Message(true)})
	} else {
		p.Writable = true
	}
	p.Checked = 1

	// 音乐根允许配成软链（如 /mnt/music -> 真实池目录）。目录探测走 os.Stat
	// 会跟随软链，但 WalkDir 不跟随，直接遍历软链根只会得到「1 directories、全绿」的假结论。
	// 这里按真实路径遍历，报告时用逻辑路径显示回用户配置的根。
	walkRoot := root
	if li, err := os.Lstat(root); err == nil && (li.Mode()&os.ModeSymlink != 0 || atomicfs.MaybeDirLink(li)) {
		real, err := pathguard.ResolveSymlinks(root)
		if err != nil || real == "" {
			// 软链解析不了（目标不存在/中途断开）时不能退回 WalkDir(root)：
			// 那样只会遍历到 1 directories，用户看到的是假的「全绿」。
			reason := "软链接无法解析（目标不存在或当前账号无权访问），未能检查子目录"
			if err != nil {
				reason += "：" + err.Error()
			}
			p.Failed = append(p.Failed, Failure{Dir: root, Reason: reason})
			p.FailedTotal = len(p.Failed)
			p.At = time.Now().Format("2006-01-02 15:04:05")
			return p
		}
		walkRoot = filepath.Clean(real)
	}
	// 字典序：os.ReadDir 已按文件名排序，DFS 收集结果稳定可复现。排除判定与
	// 扫描/watch 同口径：exclude_dirs 存目录名（basename），且跳过隐藏目录。
	w := &walker{
		p: &p, allowLink: allowLink, excludes: opts.Excludes,
		walkRoot: walkRoot, logicalRoot: root, cancelled: cancelled,
	}
	w.walk()
	for _, c := range w.children {
		if cancelled() {
			break
		}
		// 计数放在真正 Probe 之后：录取目录时先加会让取消/中途失败
		// 时前端「已探测 N 个」大于实际检查数，看起来像体检漏跑。
		h := storage.ProbeWithLog(c.phys, true, probeLog)
		p.Checked++
		onChecked()
		if !h.OK() {
			p.Failed = append(p.Failed, Failure{
				Dir: c.logical, Reason: storage.DescribeFSAccessError(h.Err, c.logical, true),
			})
		}
	}
	p.FailedTotal = len(p.Failed)
	p.At = time.Now().Format("2006-01-02 15:04:05")
	return p
}
