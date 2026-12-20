package jobs

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"path/filepath"
)

// 本文件只在测试编译时存在（文件名以 _test.go 结尾），生产构建完全不含。
// 这里的东西是本包测试要碰的私有实现，生产路径不需要导出。

// SetAutoScrapeState 记录状态与中文摘要（日志、老客户端和不支持结构化段的数据用）。
func SetAutoScrapeState(status, summary string) { setAutoScrapeState(status, summary) }

// SuspiciousEmptyRoots 找出「上次有曲目、本次却一首都没有」的音乐根。
// NAS 存储池掉线时挂载点可能仍是可读的空目录，不会进入 BadRoots；这种根下
// 的旧记录必须保留，不能当成用户已经删除全部文件。普通子目录不在此列，
// 由调用方只传本次完整覆盖的顶层音乐根，避免局部增量扫描误判整根为空。
func SuspiciousEmptyRoots(roots []string, prevTracks core.Obj, scanned []core.Obj, badRoots []string) []string {
	candidates := WatchRemovalRoots(roots, badRoots)
	if len(candidates) == 0 || len(prevTracks) == 0 {
		return nil
	}
	previous := make(map[string]int, len(candidates))
	current := make(map[string]int, len(candidates))
	for _, tv := range prevTracks {
		t, _ := tv.(core.Obj)
		if t == nil {
			continue
		}
		path := core.Str(t["path"])
		for _, root := range candidates {
			if UnderSkippedPath(path, []string{root}) {
				previous[root]++
			}
		}
	}
	for _, t := range scanned {
		path := core.Str(t["path"])
		for _, root := range candidates {
			if UnderSkippedPath(path, []string{root}) {
				current[root]++
			}
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, root := range candidates {
		key := filepath.Clean(root)
		if !seen[key] && previous[root] > 0 && current[root] == 0 {
			out = append(out, root)
			seen[key] = true
		}
	}
	return out
}
