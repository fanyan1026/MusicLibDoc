package store

// 音乐目录边界校验：判断某个路径是否落在配置的音乐目录内。
// 放在 store 是因为 main 与 internal/fix 都需要同一份实现，不能各复制一套。

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
)

// evalSymlinks 区分「路径不存在」与「解析失败」。
//
// 之前把所有 EvalSymlinks 错误都当成「不存在」继续向上回退，于是一个已经存在
// 但解析失败的软链（环、权限不足、Windows 上的异常联接）会被当成普通目录名
// 拼回库内路径，越界软链就可能被放行。只有 fs.ErrNotExist 才允许回退，
// 其它错误一律失败关闭。
//
// Windows 上还出现过「软链存在、解析却返回 ErrNotExist」的情况：此时若直接
// 回退，会把尚未展开的软链名当作普通目录拼回库内。因此 ErrNotExist 时先
// Lstat + Readlink 一次：看到软链/junction 就失败关闭；确实不存在才允许回退；
// Lstat 的其它错误（权限等）同样失败关闭。
// Windows 的最终路径由 safeFinalPath 用句柄解析，可同时展开符号链接与 junction。
func evalSymlinks(p string) (string, bool, bool) {
	real, err := safeFinalPath(p)
	if err == nil {
		return filepath.Clean(real), true, false
	}
	if errors.Is(err, fs.ErrNotExist) {
		if pathBlocksFallback(p) {
			return "", false, true
		}
		return "", false, false
	}
	return "", false, true // 解析失败：调用方必须拒绝
}

// pathBlocksFallback 判断 ErrNotExist 之后的 Lstat/Readlink 结果是否必须失败关闭。
// 只有「确实不存在」才允许继续向上找祖先；看到软链、junction（Windows 上
// Lstat 只显示普通目录）或无法确认都拒绝。
func pathBlocksFallback(p string) bool {
	fi, lerr := os.Lstat(p)
	if lerr != nil {
		return !errors.Is(lerr, fs.ErrNotExist)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return true
	}
	// junction 和软链都能 Readlink；普通文件/目录会返回错误。
	_, rerr := os.Readlink(p)
	return rerr == nil
}

// ResolveWalkRoot 返回遍历目录时应使用的真实路径。
// 根目录自身、以及根路径中的任一父目录是软链/junction 时，都解析到真实目录；
// 普通目录也走同一条解析路径，保证 /link/sub（父目录是软链）不会与 /real/sub
// 被当成两个不同的真实根。解析失败返回错误，调用方必须把该根记成坏根/跳过，
// 不能退回 filepath.Walk 的字面软链路径——那会把软链当普通文件，遍历出 0 个
// 条目却返回成功。
func ResolveWalkRoot(dir string) (string, error) {
	clean := filepath.Clean(dir)
	real, exists, failed := evalSymlinks(clean)
	if failed {
		return clean, errors.New("路径无法解析（悬空软链、成环或权限不足）")
	}
	if !exists {
		return clean, fs.ErrNotExist
	}
	if real == "" {
		return clean, errors.New("软链接解析为空路径")
	}
	real = filepath.Clean(real)
	if real == clean {
		return clean, nil
	}
	return real, nil
}

// resolveForCheck 把路径解析成绝对路径，并尽量展开符号链接。
//
// 目标本身或它的若干层父目录可能还不存在（新建专辑目录、准备新建的 .lrc）。
// 这时向上找到最近的已存在祖先，解析它的软链，再把尚不存在的层级拼回去：
//   - 不能因为「目录还没建」就把库内的合法新路径判成库外（手动入库/整理落位
//     的目标目录几乎都还不存在）；
//   - 指向库外的软链仍然会在解析已存在祖先时暴露出来，越界照样被拒。
func resolveForCheck(p string) (string, bool) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", false
	}
	abs = filepath.Clean(abs)
	if real, ok, failed := evalSymlinks(abs); failed {
		return "", false
	} else if ok {
		return real, true
	}
	// rest 累积「不存在的那一段」，cur 向上退到最近一个能解析的祖先。
	rest := ""
	cur := abs
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			// 退到卷根仍不存在：路径本身有问题（比如跨盘或 UNC 异常）。
			return "", false
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
		if real, ok, failed := evalSymlinks(cur); failed {
			return "", false
		} else if ok {
			return filepath.Clean(filepath.Join(real, rest)), true
		}
	}
}

// SafeInside 判断路径是否在允许的音乐目录内。
// 必须解析符号链接：NAS 音乐目录里常有软链，直接比较字面路径会让
// 「音乐目录内的软链」被误拒，或让「指向目录外的软链」被误放行。
func SafeInside(path string, dirs []string) bool {
	if path == "" || len(dirs) == 0 {
		return false
	}
	pa, ok := resolveForCheck(path)
	if !ok {
		return false
	}
	for _, d := range dirs {
		if strings.TrimSpace(d) == "" {
			continue
		}
		da, ok := resolveForCheck(d)
		if !ok {
			continue
		}
		rel, err := filepath.Rel(da, pa)
		if err != nil || filepath.IsAbs(rel) {
			continue
		}
		if rel == "." {
			return true
		}
		if rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

// literalInside 只按字面路径判断是否落在配置根内，不解析软链。
// 用于库内软链专辑的兜底：扫描跟进库内软链目录后按逻辑路径入库，其真实目标
// 可能在另一个卷；这里只认「逻辑路径本身就在配置根内」，库外路径不会被放行。
func literalInside(path string, dirs []string) bool {
	if path == "" || len(dirs) == 0 {
		return false
	}
	clean := filepath.Clean(path)
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		rel, err := filepath.Rel(filepath.Clean(d), clean)
		if err != nil || filepath.IsAbs(rel) {
			continue
		}
		if rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))) {
			return true
		}
	}
	return false
}

// allowedSymlinkTargets 是管理员显式授权的软链目标根（config 的
// allowed_symlink_dirs）。库内目录软链只有真实目标落在已配置音乐根或这个
// 白名单里才放行，避免音乐目录可被低权限用户写入时，放一个任意目录软链就
// 把应用对库外的读写引出去。空列表 = 仅允许指向已配置音乐根内。
var allowedSymlinkTargets atomic.Value // []string

// setAllowedSymlinkTargets 由配置加载/保存路径调用，维护白名单快照。
// 传空重置为空列表；存储副本避免调用方后续修改切片影响快照。
func setAllowedSymlinkTargets(dirs []string) {
	clean := make([]string, 0, len(dirs))
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if d == "" || !filepath.IsAbs(d) {
			continue
		}
		clean = append(clean, filepath.Clean(d))
	}
	allowedSymlinkTargets.Store(clean)
}

func allowedSymlinkTargetsSnapshot() []string {
	if v, ok := allowedSymlinkTargets.Load().([]string); ok {
		return v
	}
	return nil
}

// symlinkTargetAllowed 判断已经确认是目录软链的路径，其真实目标是否落在
// 管理员显式授权的软链目标目录内。这里必须走严格 SafeInside（解析软链后
// 比较真实路径），不能再用字面路径兜底，否则等于没有限制。
func symlinkTargetAllowed(path string) bool {
	allowed := allowedSymlinkTargetsSnapshot()
	if len(allowed) == 0 {
		return false
	}
	return SafeInside(path, allowed)
}

// IsPathAbsentError 判断路径查询错误是否等价于「末级路径不存在」。
// POSIX 上父路径被普通文件占住时 Lstat/Stat 返回 ENOTDIR，而不是 ENOENT；
// 它和 Windows 上对应的 ERROR_PATH_NOT_FOUND 一样，都不存在可检查的末级节点。
// 其它错误（权限不足、软链环等）仍返回 false，调用方保持失败关闭。
func IsPathAbsentError(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// looseLeafAllows 检查末级组件是不是指向文件的软链。
// 库内软链专辑（末级是目录软链）要保留；但末级文件软链会让读取/改标签跟随到
// 库外目标，扫描器又明确跳过文件软链、保留旧记录，必须在路径入口拒绝。
// 路径尚不存在（新建文件/目录）时仍放行，越界父软链由 SafeInside 拦截。
func looseLeafAllows(path string) bool {
	clean := filepath.Clean(path)
	fi, err := os.Lstat(clean)
	if err != nil {
		return IsPathAbsentError(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		return true
	}
	target, err := os.Stat(clean)
	if err != nil {
		return false
	}
	return target.IsDir()
}

// SafeInsideLoose 与 SafeInside 口径一致，额外放行「逻辑路径在配置根内、
// 真实目标落在管理员显式授权的 allowed_symlink_dirs」的库内软链专辑。
// 先按真实路径解析（拦截库外软链逃逸）；不通过时再按字面根兜底，且必须
// 再核对软链目标在 allowed_symlink_dirs 内。试听、歌词、标签、CUE 等内容
// 入口统一走这里，避免出现「同一首歌能读不能播」或「能播不能写」的口径分裂。
// 末级文件软链（含断链）一律拒绝；末级目录软链按上述白名单放行。
func SafeInsideLoose(path string, dirs []string) bool {
	if path == "" || !looseLeafAllows(path) {
		return false
	}
	if SafeInside(path, dirs) {
		return true
	}
	if !literalInside(path, dirs) {
		return false
	}
	return symlinkTargetAllowed(path)
}
