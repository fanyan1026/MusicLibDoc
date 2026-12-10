package scan

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// scanRoot 是一个逻辑扫描根和它解析后的真实路径。
type scanRoot struct {
	logical string
	real    string
	valid   bool
}

// CanonicalRoots 把扫描根统一到配置里的规范逻辑根，并去掉嵌套/别名重复的根。
//
// 全库扫描按 music_dirs 的配置顺序选主根；watch 增量即使传入的是软链别名下的
// 子目录，也会映射回同一个配置逻辑根。这样两边的 TrackID 只由同一套规则决定，
// 不会因为目录字典序或事件先后而反复漂移。
//
// 根路径本身是软链、或父目录是软链时，都先解析到真实路径再比较包含关系。
// 解析失败的根保留原路径，交给后续 os.Stat 预检按坏根处理，不在这里吞掉。
func CanonicalRoots(cfg Obj, roots []string) []string {
	configured := configuredScanRoots(cfg)
	entries := make([]scanRoot, 0, len(roots))
	seen := map[string]bool{}
	for _, root := range roots {
		clean := filepath.Clean(root)
		real, err := store.ResolveWalkRoot(clean)
		valid := err == nil && real != ""
		if !valid {
			real = clean
		}
		logical := clean
		if mapped, ok := mapToConfiguredRoot(real, configured); ok {
			logical = mapped
		}
		// 同一真实目录只保留第一次出现：配置顺序决定主根，watch 传入同一真实
		// 目录的多个别名时也不会生成两条不同 ID 的记录。
		if seen[real] {
			continue
		}
		seen[real] = true
		entries = append(entries, scanRoot{logical: logical, real: real, valid: valid})
	}

	// 父根先处理，已被父根覆盖的子根直接丢掉。排序用真实路径深度，
	// 逻辑路径可能有软链别名，不能用来判断嵌套。
	sort.SliceStable(entries, func(i, j int) bool {
		di, dj := pathDepth(entries[i].real), pathDepth(entries[j].real)
		if di != dj {
			return di < dj
		}
		return entries[i].logical < entries[j].logical
	})
	out := make([]string, 0, len(entries))
	kept := make([]scanRoot, 0, len(entries))
	for _, e := range entries {
		covered := false
		for _, p := range kept {
			if pathContains(p.real, e.real) {
				covered = true
				break
			}
		}
		// 解析失败的根要保留下来，让 scan 的 os.Stat 预检把它记进 BadRoots。
		// 否则「父根存在、子根已删除」会被静默压掉，用户看不到哪个根坏了。
		if covered && e.valid {
			continue
		}
		kept = append(kept, e)
		out = append(out, e.logical)
	}
	return out
}

func configuredScanRoots(cfg Obj) []scanRoot {
	dirs := store.MusicDirs(cfg)
	out := make([]scanRoot, 0, len(dirs))
	for _, dir := range dirs {
		clean := filepath.Clean(dir)
		real, err := store.ResolveWalkRoot(clean)
		if err != nil || real == "" {
			// 配置根暂时不可用：不参与主根映射，避免把事件根映射到一个
			// 解析结果不可信的逻辑路径上。
			continue
		}
		out = append(out, scanRoot{logical: clean, real: real, valid: true})
	}
	return out
}

// mapToConfiguredRoot 为真实路径选择一个配置根：
//   - 只接受真实路径等于配置根、或在配置根之下的候选；
//   - 多个候选时选最外层（真实路径最短），父根优先覆盖子根；
//   - 同层多个别名时选配置顺序里的第一个。
func mapToConfiguredRoot(real string, configured []scanRoot) (string, bool) {
	best := -1
	for i, c := range configured {
		if !pathContains(c.real, real) {
			continue
		}
		if best < 0 {
			best = i
			continue
		}
		bd, cd := pathDepth(configured[best].real), pathDepth(c.real)
		if cd < bd || (cd == bd && len(c.real) < len(configured[best].real)) {
			best = i
		}
	}
	if best < 0 {
		return "", false
	}
	c := configured[best]
	rel, err := filepath.Rel(c.real, real)
	if err != nil || rel == "." {
		return c.logical, true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return filepath.Join(c.logical, rel), true
}

func pathContains(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." ||
		(rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}

func pathDepth(p string) int {
	return strings.Count(filepath.Clean(p), string(filepath.Separator))
}
