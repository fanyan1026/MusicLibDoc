package app

// 库根第一层目录：设置页「地区类别表」的候选项来源。
//
// 用户库里那层可能叫「中文」「1」「A」这种完全看不出地区的名字，光靠猜猜不出来；
// 这里只负责「把候选摆出来」，选哪个由用户决定。

import (
	"os"
	"sort"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// TopDirs 列出所有库根下的第一层文件夹名（去重、按名排序、上限 500）。
// roots 是实际读成功的根目录，方便前端提示「哪个根不可用」。
func (s *Service) TopDirs() (names, roots []string) {
	cfg := store.LoadConfig()
	roots = make([]string, 0, 4)
	if org, ok := cfg["organize"].(map[string]any); ok {
		if root := strings.TrimSpace(core.Str(org["root"])); root != "" {
			roots = append(roots, root)
		}
	}
	for _, d := range core.ParseStringList(cfg["music_dirs"]) {
		if d = strings.TrimSpace(d); d != "" {
			roots = append(roots, d)
		}
	}
	excl := map[string]bool{}
	for _, x := range core.ParseStringList(cfg["exclude_dirs"]) {
		excl[strings.TrimSpace(x)] = true
	}

	names = []string{}
	seen := map[string]bool{}
	used := make([]string, 0, len(roots))
	for _, root := range roots {
		ents, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		used = append(used, root)
		for _, e := range ents {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			if name == "" || strings.HasPrefix(name, ".") || excl[name] || seen[name] {
				continue
			}
			seen[name] = true
			names = append(names, name)
			if len(names) >= topDirsLimit {
				break
			}
		}
		if len(names) >= topDirsLimit {
			break
		}
	}
	sort.Strings(names)
	return names, used
}

// topDirsLimit 上限，防止把异常大的库根整个铺给设置页。
const topDirsLimit = 500
