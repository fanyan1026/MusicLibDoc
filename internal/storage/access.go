// Package storage 是文件系统边界：目录可用性、错误分类和跨盘搬移。
//
// 这里不读配置、不碰曲库，只接收调用方给的绝对路径。这样扫描、整理、修复
// 和配置保存可以共享同一套 errno 口径，又不会把配置/数据库依赖带进底层。
package storage

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const probeFilePrefix = ".mld-write-test-"

// ErrEmptyPath / ErrNotDir 是目录探测的结构化错误，调用方可用 errors.Is 分流。
var (
	ErrEmptyPath = errors.New("目录为空")
	ErrNotDir    = errors.New("路径不是目录")
)

// RootKind 是目录不可用的原因分类。提示文案和任务中止原因都从这里派生，
// 避免每个调用点各自判断 errno 后给出不一致的说法。
type RootKind string

const (
	RootOK           RootKind = "ok"
	RootMissing      RootKind = "missing"
	RootOffline      RootKind = "offline"
	RootPermission   RootKind = "permission"
	RootReadOnly     RootKind = "readonly"
	RootDeleteDenied RootKind = "delete_denied"
	RootNotDir       RootKind = "not_dir"
	RootEmpty        RootKind = "empty"
	RootUnknown      RootKind = "unknown"
)

// RootHealth 是一次目录探测的结果。Err 保留底层错误，Kind 给调用方分流，
// Message 给用户看。健康结果不需要 Err。
type RootHealth struct {
	Path string
	Kind RootKind
	Err  error
}

func (h RootHealth) OK() bool { return h.Kind == RootOK }

func (h RootHealth) Message(needWrite bool) string {
	if h.OK() {
		return ""
	}
	return DescribeFSAccessError(h.Err, h.Path, needWrite)
}

// LibraryFS 是一组音乐根的只读/可写预检。任务启动时一次性检查所有根，
// 避免跑到一半才发现某个卷未挂载。
type LibraryFS struct {
	Roots []string
}

func NewLibraryFS(roots []string) LibraryFS {
	out := make([]string, 0, len(roots))
	seen := map[string]bool{}
	for _, root := range roots {
		root = strings.TrimSpace(root)
		if root == "" || seen[root] {
			continue
		}
		seen[root] = true
		out = append(out, root)
	}
	return LibraryFS{Roots: out}
}

// Probe 返回每个根的探测结果；空配置返回空切片。
func (f LibraryFS) Probe(needWrite bool) []RootHealth {
	return f.ProbeWithLog(needWrite, nil)
}

// ProbeWithLog 与 Probe 相同，额外把探测文件残留交给调用方记日志。
func (f LibraryFS) ProbeWithLog(needWrite bool, logf func(string)) []RootHealth {
	out := make([]RootHealth, 0, len(f.Roots))
	for _, root := range f.Roots {
		out = append(out, ProbeWithLog(root, needWrite, logf))
	}
	return out
}

// Check 把所有失败根合并成一条可执行提示；全部可用时返回 nil。
func (f LibraryFS) Check(needWrite bool) error {
	return f.CheckWithLog(needWrite, nil)
}

// CheckWithLog 与 Check 相同，额外把探测文件残留交给调用方记日志。
func (f LibraryFS) CheckWithLog(needWrite bool, logf func(string)) error {
	var msgs []string
	for _, h := range f.ProbeWithLog(needWrite, logf) {
		if !h.OK() {
			msgs = append(msgs, h.Message(needWrite))
		}
	}
	if len(msgs) == 0 {
		return nil
	}
	return fmt.Errorf("%s", strings.Join(msgs, "；"))
}

// Probe 单点探测一个目录：先看存在/是目录/能列目录，需要写时再建删临时文件。
func Probe(dir string, needWrite bool) RootHealth {
	return ProbeWithLog(dir, needWrite, nil)
}

// ProbeWithLog 与 Probe 相同，额外把探测文件残留交给调用方记日志。
func ProbeWithLog(dir string, needWrite bool, logf func(string)) RootHealth {
	err := CheckDirAccessWithLog(dir, needWrite, logf)
	if err == nil {
		return RootHealth{Path: dir, Kind: RootOK}
	}
	return RootHealth{Path: dir, Kind: Classify(err), Err: err}
}

// Classify 把底层错误归到 RootKind。顺序有讲究：
// “能建不能删”也是权限错误，必须先于通用 permission 判断；离线错误常被
// 包成 PathError，必须先于 not-exist 判断，否则 NAS 掉线会被误报成路径填错。
func Classify(err error) RootKind {
	if err == nil {
		return RootOK
	}
	if errors.Is(err, ErrEmptyPath) {
		return RootEmpty
	}
	if errors.Is(err, ErrNotDir) {
		return RootNotDir
	}
	if isOffline(err) {
		return RootOffline
	}
	if errors.Is(err, fs.ErrNotExist) {
		return RootMissing
	}
	if isReadOnlyFS(err) {
		return RootReadOnly
	}
	if isDeleteDenied(err) {
		return RootDeleteDenied
	}
	if errors.Is(err, fs.ErrPermission) || isPermissionText(err) {
		return RootPermission
	}
	return RootUnknown
}

// CheckDirAccess 单点检查目录能否读取（扫描需要）或写入（整理/写标签需要）。
// needWrite 会建一个临时文件再删除；只应在任务启动、保存新增目录、手动体检时调用。
func CheckDirAccess(dir string, needWrite bool) error {
	return checkDirAccess(dir, needWrite, nil)
}

// CheckDirAccessWithLog 与 CheckDirAccess 相同，额外把「探测文件删不掉但
// 不属于权限问题」的残留路径交给调用方记日志。全库体检用这个入口，
// 普通预检不需要。
func CheckDirAccessWithLog(dir string, needWrite bool, logf func(string)) error {
	return checkDirAccess(dir, needWrite, logf)
}

var (
	probeRenameFile = os.Rename
	probeCreateTemp = os.CreateTemp
	probeRemoveFile = os.Remove
)

func removeProbeTemp(name string, logf func(string)) error {
	if err := probeRemoveFile(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		// 这个文件删不掉就只能留在用户目录里；体检入口把完整路径写进日志。
		if logf != nil {
			logf("Failed to delete the write-probe temporary file (can be cleaned manually): " + name + " " + err.Error())
		}
		if isReadOnlyFS(err) {
			return err
		}
		if errors.Is(err, fs.ErrPermission) || isPermissionText(err) {
			return &dirDeleteDeniedError{err: err}
		}
		return fmt.Errorf("删除写探测临时文件失败：%w", err)
	}
	return nil
}

func checkDirAccess(dir string, needWrite bool, logf func(string)) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ErrEmptyPath
	}
	st, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return ErrNotDir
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
	f, err := probeCreateTemp(dir, probeFilePrefix+"*")
	if err != nil {
		return err
	}
	name := f.Name()
	if _, err := f.WriteString("probe\n"); err != nil {
		_ = f.Close()
		_ = removeProbeTemp(name, logf)
		return fmt.Errorf("写入写探测临时文件失败：%w", err)
	}
	if err := f.Close(); err != nil {
		_ = removeProbeTemp(name, logf)
		return fmt.Errorf("关闭写探测临时文件失败：%w", err)
	}
	// 原子写最终靠 rename 覆盖已有文件；只测「新建 + 删除」会漏掉目录允许
	// 创建、却拒绝改名覆盖（sticky bit/ACL/SMB 只读目标）的情况。这里先建
	// 一个探测目标，再用刚写的临时文件覆盖它，然后删除目标。
	targetFile, terr := probeCreateTemp(dir, probeFilePrefix+"*")
	if terr != nil {
		_ = removeProbeTemp(name, logf)
		return terr
	}
	target := targetFile.Name()
	_ = targetFile.Close()
	if err := probeRenameFile(name, target); err != nil {
		_ = removeProbeTemp(name, logf)
		_ = removeProbeTemp(target, logf)
		return fmt.Errorf("写探测临时文件改名覆盖失败：%w", err)
	}
	// 删除失败不能一律当成功：飞牛的 ACL 可能允许「新建」但不允许「删除/改名」，
	// 这时体检说「可写」，封面落盘、整理改名照样失败，用户会以为权限已修好。
	return removeProbeTemp(target, logf)
}

// isPermissionText 兜底识别不带 errno 的权限错误：标签库/歌词库有时只返回
// errors.New("permission denied")，没有 *os.PathError，无法用 errors.Is 判断。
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
type dirDeleteDeniedError struct {
	err error
}

func (e *dirDeleteDeniedError) Error() string { return e.err.Error() }
func (e *dirDeleteDeniedError) Unwrap() error { return e.err }

// isDeleteDenied 判断是否为「能建不能删」的 ACL 场景。
func isDeleteDenied(err error) bool {
	var d *dirDeleteDeniedError
	return errors.As(err, &d)
}

// DescribeFSAccessError 把底层 errno 翻译成管理员能直接照做的中文提示。
// 只读（EROFS/写保护）、EACCES/EPERM（ACL 没授权）和网络离线修法不同，必须分开说。
func DescribeFSAccessError(err error, dir string, needWrite bool) string {
	if err == nil {
		return ""
	}
	action := "读取"
	if needWrite {
		action = "写入"
	}
	switch Classify(err) {
	case RootMissing:
		return "目录不存在：" + dir + "（存储池未挂载或路径填错）"
	case RootOffline:
		return dir + " 所在的网络存储当前不可达/已离线（" + err.Error() +
			"）；请检查 NAS 电源、网络、SMB/NFS 挂载后重试"
	case RootReadOnly:
		return dir + " 所在存储当前为只读（只读挂载 / EROFS / 写保护），应用无法" + action +
			"；如果是 SMB/NFS 远程挂载，请改为可写挂载后重试；如果是本地存储，请检查飞牛存储池是否降级或写保护"
	case RootDeleteDenied:
		// 按飞牛官方术语给出要勾的项：只给「授权该目录」会让人反复重试仍失败。
		return dir + " 允许新建文件但禁止删除/改名（ACL 缺少删除权限）；请到飞牛「设置 → 应用 → 乐库医生 → 访问权限」勾选「删除自身」「删除子文件夹及文件」，或直接改为「读写」后重试"
	case RootPermission:
		return "应用账号无权" + action + " " + dir +
			"。请到飞牛「设置 → 应用 → 乐库医生 → 访问权限」授权该目录后重试"
	case RootNotDir:
		return "路径不是目录：" + dir
	case RootEmpty:
		return "目录为空：" + dir
	default:
		return "无法" + action + " " + dir + "：" + err.Error()
	}
}

// dirWriteError 让 WrapDirWriteError 幂等：底层已经包过一层授权提示时，
// 任务层再包不会叠出两段完全相同的文案。
type dirWriteError struct {
	msg string
	err error
}

func (e *dirWriteError) Error() string { return e.msg + ": " + e.err.Error() }
func (e *dirWriteError) Unwrap() error { return e.err }

// WrapDirWriteError 给写盘错误补上「哪个目录、哪种权限、怎么修」的上下文；
// 与权限/只读/离线无关的错误原样返回。保留 %w，调用方仍可用 errors.Is 判断根因。
func WrapDirWriteError(err error, path string) error {
	return WrapDirWriteErrorDir(err, filepath.Dir(path))
}

// WrapDirWriteErrorDir 与 WrapDirWriteError 相同，但 dir 本身就是出错的目录。
func WrapDirWriteErrorDir(err error, dir string) error {
	if err == nil {
		return nil
	}
	var already *dirWriteError
	if errors.As(err, &already) {
		return err
	}
	kind := Classify(err)
	if kind != RootPermission && kind != RootReadOnly && kind != RootDeleteDenied && kind != RootOffline {
		return err
	}
	return &dirWriteError{msg: DescribeFSAccessError(err, dir, true), err: err}
}
