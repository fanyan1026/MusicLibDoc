//go:build !windows

package path

import "github.com/fanyan1026/MusicLibDoc/internal/pathguard"

// safeFinalPath 统一走 pathguard 的符号链接解析。
func safeFinalPath(p string) (string, error) {
	return pathguard.ResolveSymlinks(p)
}
