package scan

import (
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/pathguard"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// PathBlockedByScanRules 判断路径解析软链/junction 后的真实目标是否落在隐藏目录
// 或 exclude_dirs 排除目录里。它用于目录软链和 watch 根归一：只在链接自身名字
// 上做隐藏/排除过滤会被「正常名字的软链指向 .hidden / exclude 子目录」绕过。
//
// 显式配置根（cfg.MusicDirs 或 extraRoots 中的 allowed_symlink_dirs）自身豁免，
// 但其下的隐藏/排除子目录仍会被拦截；排除名按目录基名匹配，并按文件系统是否
// 大小写不敏感采用与遍历一致的比较规则。
func PathBlockedByScanRules(cfg Config, path string, extraRoots []string) bool {
	return pathBlockedByScanRules(path, cfg.MusicDirs, extraRoots, cfg.excludeSet())
}

func pathBlockedByScanRules(path string, baseRoots, extraRoots []string, excludes map[string]bool) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	resolved := resolveRulePath(path)
	roots := collectRuleRoots(baseRoots, extraRoots)
	best, found := outermostContainingRoot(resolved, roots)
	if !found {
		// 没有可对齐的允许根时保守地只按目标自身基名判断；调用方在跟进软链前
		// 已通过 RootPolicy 校验路径落在允许根/允许软链根内。
		return nameHiddenOrExcluded(filepath.Base(resolved), excludes, pathguard.CaseInsensitive(resolved))
	}
	if filepath.Clean(resolved) == best {
		return false // 显式配置/授权根自身豁免
	}
	rel, err := filepath.Rel(best, resolved)
	if err != nil || rel == "." {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	caseInsensitive := pathguard.CaseInsensitive(resolved)
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		if strings.HasPrefix(part, ".") {
			return true
		}
		if nameExcluded(part, excludes, caseInsensitive) {
			return true
		}
	}
	return false
}

func collectRuleRoots(baseRoots, extraRoots []string) []string {
	out := make([]string, 0, len(baseRoots)+len(extraRoots))
	add := func(raw string) {
		if strings.TrimSpace(raw) == "" {
			return
		}
		clean := resolveRulePath(raw)
		out = append(out, clean)
	}
	for _, r := range baseRoots {
		add(r)
	}
	for _, r := range extraRoots {
		add(r)
	}
	return out
}

// resolveRulePath 解析路径本身或最近已存在祖先上的软链，并拼回不存在的尾段。
// 只对整条路径做 ResolveWalkRoot 会让不存在的子路径保留别名（短路径、软链根），
// 无法与已解析的真实根对齐；解析失败时退回清理后的原路径，由调用方策略兜底。
func resolveRulePath(p string) string {
	if real, ok := store.ResolveForCheck(p); ok && real != "" {
		return filepath.Clean(real)
	}
	return filepath.Clean(p)
}

// outermostContainingRoot 取最外层（真实路径最短）的包含根：若父目录和其下
// 被单独配置的子目录都能匹配，按父目录检查时才能发现中间的隐藏/排除组件。
func outermostContainingRoot(resolved string, roots []string) (string, bool) {
	best := ""
	found := false
	for _, r := range roots {
		if !pathContains(r, resolved) {
			continue
		}
		if !found || pathDepth(r) < pathDepth(best) || (pathDepth(r) == pathDepth(best) && len(r) < len(best)) {
			best = r
			found = true
		}
	}
	return best, found
}

func nameHiddenOrExcluded(name string, excludes map[string]bool, caseInsensitive bool) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	return nameExcluded(name, excludes, caseInsensitive)
}

func nameExcluded(name string, excludes map[string]bool, caseInsensitive bool) bool {
	if len(excludes) == 0 {
		return false
	}
	if excludes[name] {
		return true
	}
	if !caseInsensitive {
		return false
	}
	for ex := range excludes {
		if strings.EqualFold(ex, name) {
			return true
		}
	}
	return false
}
