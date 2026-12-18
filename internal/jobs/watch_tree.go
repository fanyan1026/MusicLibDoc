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
// （拦截库外软链），再按配置逻辑根做字面判断（允许库内软链专辑目录，
// 与扫描跟进软链的策略保持一致）。
func watchPathInsideDirs(path string, dirs []string) bool {
	if store.SafeInside(path, dirs) {
		return true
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

func AddWatchTree(watcher *fsnotify.Watcher, root string, watched map[string]bool, excludes map[string]bool) {
	root = filepath.Clean(root)
	// 和扫描层 walkFollow 对齐：文件库常把专辑软链到另一个卷，filepath.Walk
	// 不跟目录软链，会让这些专辑目录里的后续变化永远收不到事件。
	// 递归用 os.Stat 判定目录，并按目录文件标识给软链查重防环；订阅键使用
	// 调用方传入的路径（可能是真实路径），事件再由 roots.toLogicalAll 映射回
	// 配置里的逻辑路径。
	var visited []os.FileInfo
	var walk func(p string, isRoot bool)
	walk = func(p string, isRoot bool) {
		st, err := os.Stat(p)
		if err != nil || st == nil || !st.IsDir() {
			return
		}
		if !isRoot {
			name := filepath.Base(p)
			if strings.HasPrefix(name, ".") || excludes[name] {
				return
			}
			// 软链/junction 指向已遍历目录时跳过，避免环路和重复订阅。
			if li, lerr := os.Lstat(p); lerr == nil {
				isDirLink := li.Mode()&os.ModeSymlink != 0 || (runtime.GOOS == "windows" && !li.IsDir())
				if isDirLink && watchDirVisited(st, visited) {
					return
				}
			}
		}
		visited = append(visited, st)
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
			if e.Type()&os.ModeSymlink != 0 && watchDirVisited(cst, visited) {
				continue
			}
			walk(child, false)
		}
	}
	walk(root, true)
}

func watchDirVisited(st os.FileInfo, visited []os.FileInfo) bool {
	for _, v := range visited {
		if os.SameFile(st, v) {
			return true
		}
	}
	return false
}
