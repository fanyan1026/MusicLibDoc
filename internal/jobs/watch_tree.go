package jobs

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/fsnotify/fsnotify"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// watchPathInsideDirs 判断事件路径是否属于音乐库。先按真实路径解析
// （拦截库外软链），再按配置逻辑根做字面兜底（允许库内软链专辑目录，
// 与扫描跟进软链的策略保持一致）。口径与 store.SafeInsideLoose 一致。
func watchPathInsideDirs(path string, dirs []string) bool {
	return store.SafeInsideLoose(path, dirs)
}

// allowedSymlinkSig 把 allowed_symlink_dirs 归一成会话重建签名：授权变化后
// 监听树要重新遍历，否则新授权的软链专辑不会补订阅、撤销的仍会被监听。
func allowedSymlinkSig(cfg map[string]any) string {
	dirs := core.ParseStringList(cfg["allowed_symlink_dirs"])
	cleaned := make([]string, 0, len(dirs))
	for _, d := range dirs {
		if d = strings.TrimSpace(d); d != "" {
			cleaned = append(cleaned, filepath.Clean(d))
		}
	}
	sort.Strings(cleaned)
	return strings.Join(cleaned, "\x00")
}

// watchRootReady 判断配置里的音乐根当前是否可订阅：不存在的根保持等待，
// 已存在但解析后落到文件系统根/卷根的根（旧配置或手改配置里的根软链）
// 必须和扫描层一样拒绝，否则监听会递归订阅整盘。
func watchRootReady(dir string) bool {
	st, err := os.Stat(dir)
	if err != nil || st == nil || !st.IsDir() {
		return false
	}
	return store.ValidMusicDir(dir)
}

// watchAllowedRoots 汇集监听目录软链允许指向的根：当前遍历根、配置音乐根；
// 库外目标是否再被管理员 authorization allowed_symlink_dirs 放行由 SafeInsideLoose 判断。
func watchAllowedRoots(root string, dirs []string) []string {
	out := make([]string, 0, len(dirs)+1)
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		p = filepath.Clean(p)
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	add(root)
	for _, d := range dirs {
		add(d)
	}
	return out
}

// watchRetryAllowedRoots 汇集失败目录重试时的允许根：既包括配置的逻辑音乐根，
// 也包括其解析后的真实根（失败路径由 inotify 记录为真实路径），还包括已解析
// 的软链白名单目标（运行期新增软链专辑的目标树内失败路径）。不能把待重试
// 目录自身加入允许根，否则未授权软链会被重新放行。
func watchRetryAllowedRoots(dirs []string) []string {
	out := make([]string, 0, len(dirs)*2)
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		p = filepath.Clean(p)
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, d := range dirs {
		add(d)
		add(watchRealRoot(d))
	}
	for _, d := range store.AllowedSymlinkRoots() {
		add(d)
	}
	return out
}

func retryFailedWatches(watcher *fsnotify.Watcher, watched map[string]bool, excludes map[string]bool, dirs []string) {
	allowedRoots := watchRetryAllowedRoots(dirs)
	for _, dir := range failedWatchDirs() {
		if watched[dir] {
			clearWatchFailed(dir)
			continue
		}
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			// 目录已经被删/移走，失败记录也清掉；父目录的重命名事件会安排重扫。
			clearWatchFailed(dir)
			continue
		}
		base := filepath.Base(dir)
		if strings.HasPrefix(base, ".") || excludes[base] {
			clearWatchFailed(dir)
			continue
		}
		// 失败目录可能是软链，也可能是软链树内的真实子目录；重试前统一复核
		// 边界，白名单撤销后不能把之前失败的库外软链重新订阅回来。
		if len(dirs) > 0 && !store.SafeInsideLoose(dir, allowedRoots) {
			clearWatchFailed(dir)
			continue
		}
		if err := watcher.Add(dir); err == nil {
			watched[dir] = true
			clearWatchFailed(dir)
		} else {
			markWatchFailed(dir, err)
		}
	}
}

func addWatchTree(watcher *fsnotify.Watcher, root string, watched map[string]bool, excludes map[string]bool) {
	// 测试/单根入口默认只允许本根内的软链；生产会话走 addWatchTreeWithAllowed
	// 传入全部配置音乐根，库外目标再由 store 的 allowed_symlink_dirs 放行。
	addWatchTreeWithAllowed(watcher, root, watched, excludes, nil)
}

func addWatchTreeWithAllowed(watcher *fsnotify.Watcher, root string, watched map[string]bool, excludes map[string]bool, dirs []string) {
	root = filepath.Clean(root)
	// 和扫描层 walkFollow 对齐：文件库常把专辑软链到另一个卷，filepath.Walk
	// 不跟目录软链，会让这些专辑目录里的后续变化永远收不到事件。
	// 递归由 watchWalkNode 负责：订阅键使用调用方传入的路径（可能是真实路径），
	// 事件再由 roots.toLogicalAll 映射回配置里的逻辑路径。
	allowedRoots := watchAllowedRoots(root, dirs)
	var visited []os.FileInfo
	watchWalkNode(watcher, root, true, watched, excludes, allowedRoots, &visited)
}

// watchWalkNode 递归订阅一个目录节点。isRoot 时按 Lstat 不跟随软链根（调用方
// 应先解析成真实路径）；子目录里的专辑软链用 Stat 跟进并按文件标识查重防环。
// 子目录软链只有真实目标落在允许根或 allowed_symlink_dirs 内才订阅，未授权目标
// 直接跳过且不递归，和扫描层保持同一访问边界。
func watchWalkNode(watcher *fsnotify.Watcher, p string, isRoot bool, watched map[string]bool, excludes map[string]bool, allowedRoots []string, visited *[]os.FileInfo) {
	var st os.FileInfo
	var err error
	if isRoot {
		// 根由调用方先经 roots.add 解析成真实路径；若调用方直接传入软链根，
		// 这里按 Lstat 语义不跟随，避免把未解析的软链根当成真实目录订阅。
		// 子目录里的专辑软链仍在下面的递归分支用 Stat 跟进。
		st, err = os.Lstat(p)
		if err != nil || st == nil || !st.IsDir() {
			return
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return
		}
	} else {
		st, err = os.Stat(p)
		if err != nil || st == nil || !st.IsDir() {
			return
		}
	}
	if !isRoot {
		name := filepath.Base(p)
		if strings.HasPrefix(name, ".") || excludes[name] {
			return
		}
		// 目录软链/junction 必须指向已配置音乐根或显式授权的 allowed_symlink_dirs；
		// 未授权目标（例如指向 / 或库外大目录）不订阅、不递归。
		if watchIsDirLink(p) {
			if !store.SafeInsideLoose(p, allowedRoots) {
				return
			}
			// 软链/junction 指向已遍历目录时跳过，避免环路和重复订阅。
			if watchDirVisited(st, *visited) {
				return
			}
		}
	}
	*visited = append(*visited, st)
	if !watched[p] {
		if err := watcher.Add(p); err == nil {
			watched[p] = true
			clearWatchFailed(p)
		} else {
			// 不能静默丢订阅：inotify 达到上限、权限不足或目录消失都会让
			// 该目录内的变化永久漏掉。记录失败并在会话内周期性重试。
			markWatchFailed(p, err)
		}
	}
	watchChildren(watcher, p, watched, excludes, allowedRoots, visited)
}

// watchChildren 遍历目录的子目录节点，跳过隐藏项与排除项，软链目录按标识查重。
func watchChildren(watcher *fsnotify.Watcher, p string, watched map[string]bool, excludes map[string]bool, allowedRoots []string, visited *[]os.FileInfo) {
	ents, err := os.ReadDir(p)
	if err != nil {
		return
	}
	for _, e := range ents {
		name := e.Name()
		if strings.HasPrefix(name, ".") || excludes[name] {
			continue
		}
		child := filepath.Join(p, name)
		cst, cerr := os.Stat(child)
		if cerr != nil || cst == nil || !cst.IsDir() {
			continue
		}
		// 所有子目录都按文件标识查重，不只软链：软链名先于真实目录被遍历时，
		// 真实目录晚到也不能被 Add 第二遍，否则同一物理目录收到重复 inotify 事件。
		if watchDirVisited(cst, *visited) {
			continue
		}
		watchWalkNode(watcher, child, false, watched, excludes, allowedRoots, visited)
	}
}

func watchDirVisited(st os.FileInfo, visited []os.FileInfo) bool {
	for _, v := range visited {
		if os.SameFile(st, v) {
			return true
		}
	}
	return false
}

func watchIsDirLink(p string) bool {
	li, err := os.Lstat(p)
	if err != nil {
		return false
	}
	return li.Mode()&os.ModeSymlink != 0 || (runtime.GOOS == "windows" && !li.IsDir())
}

// watchRootMap 维护「真实路径 -> 配置里的逻辑路径」映射，只在软链根时两者不同。
// 订阅、watched、removeWatchTree 必须用真实路径（inotify 上报的也是真实路径），
// 而 SafeInside、schedule、日志都用用户配置的逻辑路径，所以事件一进循环先映射回来。
type watchRootMap struct {
	pairs []watchRootPair
}

type watchRootPair struct {
	real    string
	logical string
}

// add 登记一个配置目录并返回其真实路径。
func (m *watchRootMap) add(dir string) string {
	logical := filepath.Clean(dir)
	real := watchRealRoot(logical)
	if real == logical {
		return real
	}
	m.addPair(real, logical)
	return real
}

// addRuntime 登记运行期新发现的目录软链/junction：真实目标路径订阅后，
// 事件名称是真实路径，必须能映射回库内逻辑路径，否则漏扫。
func (m *watchRootMap) addRuntime(real, logical string) {
	real = filepath.Clean(real)
	logical = filepath.Clean(logical)
	if real == "" || logical == "" || watchPathEqual(real, logical) {
		return
	}
	m.addPair(real, logical)
}

func (m *watchRootMap) addPair(real, logical string) {
	for _, p := range m.pairs {
		if watchPathEqual(p.real, real) && watchPathEqual(p.logical, logical) {
			return
		}
	}
	m.pairs = append(m.pairs, watchRootPair{real: real, logical: logical})
	// 长前缀优先：配置了 /lib 与 /lib/sub 这类嵌套根时按最具体的根映射。
	sort.Slice(m.pairs, func(i, j int) bool { return len(m.pairs[i].real) > len(m.pairs[j].real) })
}

// hasLogical 判断逻辑路径是否登记了运行期软链映射。
func (m *watchRootMap) hasLogical(logical string) bool {
	clean := filepath.Clean(logical)
	for _, p := range m.pairs {
		if watchPathEqual(p.logical, clean) {
			return true
		}
	}
	return false
}

// removeLogicalTree 删除被移除的逻辑路径（含其下嵌套软链）的映射，返回被删掉的 pair。
func (m *watchRootMap) removeLogicalTree(logical string) []watchRootPair {
	clean := filepath.Clean(logical)
	var removed []watchRootPair
	kept := m.pairs[:0]
	for _, p := range m.pairs {
		if watchPathEqual(p.logical, clean) || watchPathHasPrefix(p.logical, clean+string(os.PathSeparator)) {
			removed = append(removed, p)
			continue
		}
		kept = append(kept, p)
	}
	m.pairs = kept
	return removed
}

// hasReal 判断真实目标路径是否还有其它逻辑别名引用（例如用户配置了两个
// 软链目录指向同一真实专辑目录，删除其中一个不能取消另一个的监听）。
func (m *watchRootMap) hasReal(real string) bool {
	for _, p := range m.pairs {
		if watchPathEqual(p.real, real) {
			return true
		}
	}
	return false
}

// watchPathEqual 与 core.SamePath 共用同一平台语义，兼容 Windows 及 Unix
// 上大小写不敏感的 CIFS/exFAT 挂载。
func watchPathEqual(a, b string) bool {
	return core.SamePath(filepath.Clean(a), filepath.Clean(b))
}

// watchPathHasPrefix 与 watchPathEqual 保持同样的平台语义。
func watchPathHasPrefix(p, prefix string) bool {
	cleanPrefix := filepath.Clean(prefix)
	if core.SamePath(p, cleanPrefix) {
		return true
	}
	return core.PathHasPrefix(p, cleanPrefix)
}

// watchPathSuffix 返回 path 位于 dir 之下时的相对后缀（不含前导分隔符）。
// 不按 len(dir) 切 path：Unix 大小写不敏感挂载上，Unicode 大小写折叠后
// 字节长度可能与 dir 不同，按字节长度偏移会切错甚至越界。
func watchPathSuffix(path, dir string) (string, bool) {
	cleanPath := filepath.Clean(path)
	cleanDir := filepath.Clean(dir)
	if !core.PathHasPrefix(cleanPath, cleanDir) {
		return "", false
	}
	cur := cleanPath
	var parts []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false
		}
		parts = append(parts, filepath.Base(cur))
		cur = parent
		if !core.SamePath(cur, cleanDir) {
			continue
		}
		for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
			parts[i], parts[j] = parts[j], parts[i]
		}
		return filepath.Join(parts...), true
	}
}

// toLogicalAll 返回真实路径对应的全部逻辑路径。允许用户同时配置同一个真实目录的
// 两个软链逻辑根，事件要分别映射回去，否则第二个逻辑根下的曲目不会增量更新。
func (m *watchRootMap) toLogicalAll(p string) []string {
	clean := filepath.Clean(p)
	// 保留嵌套配置根的全部逻辑映射（测试与行为约定：父根与子根都要返回），
	// 同一真实目录有多个逻辑别名时事件分别映射回每个逻辑根。
	out := make([]string, 0, len(m.pairs))
	seen := map[string]bool{}
	for _, pair := range m.pairs {
		var logical string
		switch {
		case watchPathEqual(clean, pair.real):
			logical = pair.logical
		default:
			suffix, ok := watchPathSuffix(clean, pair.real)
			if !ok {
				continue
			}
			sep := string(os.PathSeparator)
			logical = strings.TrimRight(pair.logical, sep) + sep + suffix
		}
		if !seen[logical] {
			seen[logical] = true
			out = append(out, logical)
		}
	}
	if len(out) == 0 {
		return []string{clean}
	}
	return out
}
