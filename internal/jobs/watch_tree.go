package jobs

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/fsnotify/fsnotify"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// watchPathInsideDirs 判断事件路径是否属于音乐库。先按真实路径解析
// （拦截库外软链），再按配置逻辑根做字面兜底（允许库内软链专辑目录，
// 与扫描跟进软链的策略保持一致）。口径与 store.SafeInsideLoose 一致。
func watchPathInsideDirs(path string, dirs []string) bool {
	return store.SafeInsideLoose(path, dirs)
}

func addWatchTree(watcher *fsnotify.Watcher, root string, watched map[string]bool, excludes map[string]bool) {
	root = filepath.Clean(root)
	// 和扫描层 walkFollow 对齐：文件库常把专辑软链到另一个卷，filepath.Walk
	// 不跟目录软链，会让这些专辑目录里的后续变化永远收不到事件。
	// 递归由 watchWalkNode 负责：订阅键使用调用方传入的路径（可能是真实路径），
	// 事件再由 roots.toLogicalAll 映射回配置里的逻辑路径。
	var visited []os.FileInfo
	watchWalkNode(watcher, root, true, watched, excludes, &visited)
}

// watchWalkNode 递归订阅一个目录节点。isRoot 时按 Lstat 不跟随软链根（调用方
// 应先解析成真实路径）；子目录里的专辑软链用 Stat 跟进并按文件标识查重防环。
func watchWalkNode(watcher *fsnotify.Watcher, p string, isRoot bool, watched map[string]bool, excludes map[string]bool, visited *[]os.FileInfo) {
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
		// 软链/junction 指向已遍历目录时跳过，避免环路和重复订阅。
		if li, lerr := os.Lstat(p); lerr == nil {
			isDirLink := li.Mode()&os.ModeSymlink != 0 || (runtime.GOOS == "windows" && !li.IsDir())
			if isDirLink && watchDirVisited(st, *visited) {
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
	watchChildren(watcher, p, watched, excludes, visited)
}

// watchChildren 遍历目录的子目录节点，跳过隐藏项与排除项，软链目录按标识查重。
func watchChildren(watcher *fsnotify.Watcher, p string, watched map[string]bool, excludes map[string]bool, visited *[]os.FileInfo) {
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
		watchWalkNode(watcher, child, false, watched, excludes, visited)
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
