package scan

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/pathguard"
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
func CanonicalRoots(cfg Config, roots []string) []string {
	configured := configuredScanRoots(cfg)
	entries := make([]scanRoot, 0, len(roots))
	seen := map[string]bool{}
	for _, root := range roots {
		clean := filepath.Clean(root)
		real, err := store.ResolveWalkRoot(clean)
		valid := err == nil && real != "" && rootIsDir(real)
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
			// 父根只有在实际能遍历到子根时才算覆盖。父根配置了 exclude_dirs
			// 或子根是隐藏目录时，父扫描会 SkipDir；此时子根若被单独配置为
			// music_dirs，必须保留，否则用户显式配置的目录会被静默吞掉。
			if pathContains(p.real, e.real) && scanCoversChild(cfg, p.real, e.real) {
				covered = true
				break
			}
		}
		// 解析失败/非目录的根要保留下来，让 scan 的 os.Stat 预检把它记进
		// BadRoots。否则「父根存在、子根已删除」会被静默压掉，用户看不到
		// 哪个根坏了。
		if covered && e.valid {
			continue
		}
		kept = append(kept, e)
		out = append(out, e.logical)
	}
	return out
}

func configuredScanRoots(cfg Config) []scanRoot {
	dirs := cfg.MusicDirs
	out := make([]scanRoot, 0, len(dirs))
	for _, dir := range dirs {
		clean := filepath.Clean(dir)
		real, err := store.ResolveWalkRoot(clean)
		if err != nil || real == "" || !rootIsDir(real) {
			// 配置根暂时不可用：不参与主根映射，避免把事件根映射到一个
			// 解析结果不可信的逻辑路径上。
			continue
		}
		out = append(out, scanRoot{logical: clean, real: real, valid: true})
	}
	return out
}

// AliasRoots 返回扫描根的配置别名，用于 watch 增量删除旧记录。
//
// 扫描本身必须使用 CanonicalRoots 选出的主根；但删除判定还要覆盖旧库中
// 同一真实目录的其它逻辑别名，否则升级前/改配置前按软链路径写入的记录
// 不会被增量扫描清掉，会和新主根记录同时存在。
//
// 只扩展配置里的 music_dirs，不把任意未配置路径加入删除范围。对扫描根的
// 祖先配置根，映射到与原扫描根相同的相对子路径（例如 /link/album），而不是
// 整个 /link；对扫描根下的配置子根，只有父扫描实际会遍历到它时才加入。
func AliasRoots(cfg Config, roots []string) []string {
	configured := configuredScanRoots(cfg)
	out := make([]string, 0, len(roots)*2)
	seen := map[string]bool{}
	add := func(p string) {
		clean := filepath.Clean(p)
		if clean == "" || seen[clean] {
			return
		}
		seen[clean] = true
		out = append(out, clean)
	}
	for _, root := range roots {
		clean := filepath.Clean(root)
		add(clean)
		real, err := store.ResolveWalkRoot(clean)
		if err != nil || real == "" {
			// 坏根/已删除根也要能映射到配置别名，否则它的别名旧记录会被
			// 当成已删除。解析失败时退回逻辑路径做包含关系判断。
			real = clean
		}
		for _, c := range configured {
			switch {
			case pathContains(c.real, real):
				rel, relErr := filepath.Rel(c.real, real)
				if relErr != nil || rel == ".." ||
					strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
					continue
				}
				if rel == "." {
					add(c.logical)
				} else {
					add(filepath.Join(c.logical, rel))
				}
			case pathContains(real, c.real) && scanCoversChild(cfg, real, c.real):
				// 扫描根是父目录时，配置子根也是同一批物理内容的一部分；
				// 但被 exclude_dirs/隐藏目录排除的子根不能加入删除范围。
				add(c.logical)
			}
		}
	}
	return out
}

// scanCoversChild 判断以 parent 为根遍历时是否会实际进入 child。
// 与 scan_library.go 的 iterFiles 保持同一口径：隐藏目录无条件 SkipDir，
// exclude_dirs 按目录名 SkipDir。
func scanCoversChild(cfg Config, parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	if rel == "." {
		return true
	}
	excludes := cfg.excludeSet()
	caseInsensitive := pathguard.CaseInsensitive(child)
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "" {
			continue
		}
		if nameHiddenOrExcluded(part, excludes, caseInsensitive) {
			return false
		}
	}
	return true
}

// sameFileAliases 返回 root 在配置里的其它逻辑别名：与 root 解析到同一个真实
// 目录、相对子路径也一致的配置根。例如 root=/pool/music/album、/link→/pool/music
// 时，别名是 /link/album。别名和 root 指向同一批文件，用来迁移旧库里的记录。
//
// 被 exclude_dirs/隐藏目录排除后单独配置的子根不是别名（指向的是别的文件），
// 不在这里返回。
func sameFileAliases(cfg Config, root string) []string {
	clean := filepath.Clean(root)
	real, err := store.ResolveWalkRoot(clean)
	if err != nil || real == "" {
		return nil
	}
	var out []string
	for _, c := range configuredScanRoots(cfg) {
		alias, ok := mapToConfiguredRoot(real, []scanRoot{c})
		if !ok || alias == clean {
			continue
		}
		out = append(out, alias)
	}
	return out
}

func rootIsDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// mapToConfiguredRoot 为真实路径选择一个配置根：
//   - 只接受真实路径等于配置根、或在配置根之下的候选；
//   - 多个候选时选最外层（真实路径最短），父根优先覆盖子根；
//   - 同层多个别名时选配置顺序里的第一个。
func mapToConfiguredRoot(real string, configured []scanRoot) (string, bool) {
	best, found := scanRoot{}, false
	for _, c := range configured {
		if !pathContains(c.real, real) {
			continue
		}
		if found {
			bd, cd := pathDepth(best.real), pathDepth(c.real)
			if !(cd < bd || (cd == bd && len(c.real) < len(best.real))) {
				continue
			}
		}
		best, found = c, true
	}
	if !found {
		return "", false
	}
	rel, err := filepath.Rel(best.real, real)
	if err != nil || rel == "." {
		return best.logical, true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return filepath.Join(best.logical, rel), true
}

// relEscapesRoot 判断 filepath.Rel 结果是否真的跳出了根目录。
// 不能只用 strings.HasPrefix(rel, "..")：文件名以 ".." 开头（如 "..foo.flac"）
// 是根目录内的合法普通文件。
func relEscapesRoot(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel)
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
