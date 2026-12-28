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
	if IsPathAbsentError(err) {
		if pathBlocksFallback(p) {
			return "", false, true
		}
		return "", false, false
	}
	return "", false, true // 解析失败：调用方必须拒绝
}

// pathBlocksFallback 判断「末级不存在」之后的 Lstat/Readlink 结果是否必须失败关闭。
// 只有确实不存在（ENOENT / 父路径是普通文件的 ENOTDIR）才允许继续向上找祖先；
// 看到软链、junction（Windows 上 Lstat 只显示普通目录）或无法确认都拒绝。
func pathBlocksFallback(p string) bool {
	fi, lerr := os.Lstat(p)
	if lerr != nil {
		return !IsPathAbsentError(lerr)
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

// PathRelation 表示路径相对某个根目录的位置关系。
// PathOutside 表示已确认不在根内；PathUnknown 表示无法确认，调用方必须失败关闭。
type PathRelation int

const (
	PathOutside PathRelation = iota
	PathInside
	PathSame
	PathUnknown
)

// Relate 判断 path 相对 root 的位置关系。先清理做精确比较，再解析软链后用
// filepath.Rel 判断；字符串比较不成立时用同层祖先目录身份兜底，覆盖 CIFS/exFAT
// 大小写不敏感和 macOS NFC/NFD 归一化差异。兜底阶段只 stat 祖先目录，不依赖
// 大小写折叠，也不再整条解析软链。
func Relate(path, root string) PathRelation {
	return relatePaths(path, root, true)
}

// RelateLexical 与 Relate 相同，但不解析路径里的软链，供 literalInside 这类
// 按逻辑路径判断的入口使用；身份兜底只比较同层祖先目录。
func RelateLexical(path, root string) PathRelation {
	return relatePaths(path, root, false)
}

func relatePaths(path, root string, resolveLinks bool) PathRelation {
	if path == "" || root == "" {
		return PathUnknown
	}
	p, ok := absCleanPath(path)
	if !ok {
		return PathUnknown
	}
	r, ok := absCleanPath(root)
	if !ok {
		return PathUnknown
	}
	if p == r {
		return PathSame
	}
	if resolveLinks {
		p, ok = resolveForCheck(p)
		if !ok {
			return PathUnknown
		}
		r, ok = resolveForCheck(r)
		if !ok {
			return PathUnknown
		}
		if p == r {
			return PathSame
		}
	}
	if rel, err := filepath.Rel(r, p); err == nil {
		if rel == "." {
			return PathSame
		}
		if relWithinRoot(rel) {
			return PathInside
		}
	}
	return relateByAncestor(p, r)
}

func absCleanPath(path string) (string, bool) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}
	return filepath.Clean(abs), true
}

func relWithinRoot(rel string) bool {
	if rel == "" || rel == "." || rel == ".." || filepath.IsAbs(rel) {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// relateByAncestor 只比较与 root 同层级的祖先目录身份，不整条解析软链。
// 两侧都必须是真实目录，SameFile 为真才算同一目录；不做任何路径名大小写折叠。
func relateByAncestor(path, root string) PathRelation {
	pvol, pparts, ok := splitAbsComponents(path)
	if !ok {
		return PathUnknown
	}
	rvol, rparts, ok := splitAbsComponents(root)
	if !ok {
		return PathUnknown
	}
	if !strings.EqualFold(pvol, rvol) {
		return PathOutside
	}
	if len(pparts) < len(rparts) {
		return PathOutside
	}
	ri, err := os.Stat(root)
	if err != nil || !ri.IsDir() {
		return PathUnknown
	}
	ancestor := joinVolumeParts(pvol, pparts[:len(rparts)])
	ai, err := os.Stat(ancestor)
	if err != nil {
		if IsPathAbsentError(err) {
			return PathOutside
		}
		return PathUnknown
	}
	if !ai.IsDir() {
		return PathOutside
	}
	if !os.SameFile(ai, ri) {
		return PathOutside
	}
	if len(pparts) == len(rparts) {
		return PathSame
	}
	return PathInside
}

func splitAbsComponents(path string) (string, []string, bool) {
	if !filepath.IsAbs(path) {
		return "", nil, false
	}
	vol := filepath.VolumeName(path)
	rest := strings.TrimLeft(path[len(vol):], string(os.PathSeparator))
	if rest == "" {
		return vol, nil, true
	}
	parts := strings.Split(rest, string(os.PathSeparator))
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", nil, false
		}
	}
	return vol, parts, true
}

func joinVolumeParts(vol string, parts []string) string {
	sep := string(os.PathSeparator)
	if len(parts) == 0 {
		if vol == "" {
			return sep
		}
		return vol + sep
	}
	joined := strings.Join(parts, sep)
	if vol == "" {
		return sep + joined
	}
	return vol + sep + joined
}

func relationWithinRoot(rel PathRelation) bool {
	return rel == PathInside || rel == PathSame
}

// SafeInside 判断路径是否在允许的音乐目录内。
// 必须解析符号链接：NAS 音乐目录里常有软链，直接比较字面路径会让
// 「音乐目录内的软链」被误拒，或让「指向目录外的软链」被误放行。
func SafeInside(path string, dirs []string) bool {
	if path == "" || len(dirs) == 0 {
		return false
	}
	pAbs, ok := absCleanPath(path)
	if !ok {
		return false
	}
	var pReal string
	pResolved, pResolveTried := false, false
	for _, d := range dirs {
		if unsafeRootPath(d) {
			continue
		}
		rAbs, ok := absCleanPath(d)
		if !ok {
			continue
		}
		if pAbs == rAbs {
			return true
		}
		if !pResolveTried {
			pReal, pResolved = resolveForCheck(pAbs)
			pResolveTried = true
		}
		if !pResolved {
			continue
		}
		rReal, ok := resolveForCheck(rAbs)
		if !ok {
			continue
		}
		if relationWithinRoot(relateResolvedPaths(pReal, rReal)) {
			return true
		}
	}
	return false
}

// relateResolvedPaths 在 path/root 均已做绝对化与软链解析后判断关系，
// 与 Relate 解析后的判定顺序一致（先相等，再路径前缀，最后祖先目录身份兜底）。
func relateResolvedPaths(path, root string) PathRelation {
	if path == root {
		return PathSame
	}
	if rel, err := filepath.Rel(root, path); err == nil {
		if rel == "." {
			return PathSame
		}
		if relWithinRoot(rel) {
			return PathInside
		}
	}
	return relateByAncestor(path, root)
}

// literalInside 只按字面路径判断是否落在配置根内，不解析软链。
// 用于库内软链专辑的兜底：扫描跟进库内软链目录后按逻辑路径入库，其真实目标
// 可能在另一个卷；这里只认「逻辑路径本身就在配置根内」，库外路径不会被放行。
func literalInside(path string, dirs []string) bool {
	if path == "" || len(dirs) == 0 {
		return false
	}
	pAbs, ok := absCleanPath(path)
	if !ok {
		return false
	}
	for _, d := range dirs {
		if unsafeRootPath(d) {
			continue
		}
		rAbs, ok := absCleanPath(d)
		if !ok {
			continue
		}
		if relationWithinRoot(relateResolvedPaths(pAbs, rAbs)) {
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

// resolveAllowedSymlinkRoot 解析白名单目录的真实路径；不存在、不是目录、
// 或真实路径落到文件系统根/卷根时返回 false，不能拿来做越界目标的白名单。
func resolveAllowedSymlinkRoot(p string) (string, bool) {
	st := inspectMusicRoot(p)
	if st.class != musicRootReady {
		return "", false
	}
	return st.real, true
}

// AllowedSymlinkRoots 返回解析后的软链白名单真实目录快照，供定时监听重试
// 等调用方复用同一套边界口径。
func AllowedSymlinkRoots() []string {
	allowed := allowedSymlinkTargetsSnapshot()
	out := make([]string, 0, len(allowed))
	for _, d := range allowed {
		if real, ok := resolveAllowedSymlinkRoot(d); ok {
			out = append(out, real)
		}
	}
	return out
}

// setAllowedSymlinkTargets 由配置加载/保存路径调用，维护白名单快照。
// 传空重置为空列表；存储副本避免调用方后续修改切片影响快照。
func setAllowedSymlinkTargets(dirs []string) {
	clean := make([]string, 0, len(dirs))
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if d == "" || !filepath.IsAbs(d) {
			continue
		}
		literal := filepath.Clean(d)
		st := inspectMusicRoot(literal)
		if st.class == musicRootReady {
			clean = append(clean, st.real)
			continue
		}
		// 已存在但解析失败（如指向根目录/普通文件）的项直接丢弃；只有
		// 暂时离线不存在的目录才保留字面值，等挂载后由 symlinkTargetAllowed 再解析。
		if st.class == musicRootInvalid {
			if _, err := os.Stat(literal); err == nil {
				continue
			}
		}
		clean = append(clean, literal)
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
	for _, d := range allowed {
		real, ok := resolveAllowedSymlinkRoot(d)
		if !ok {
			continue
		}
		if relationWithinRoot(Relate(path, real)) {
			return true
		}
	}
	return false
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
