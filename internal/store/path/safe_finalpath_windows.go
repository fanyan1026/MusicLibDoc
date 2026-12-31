//go:build windows

package path

import "github.com/fanyan1026/MusicLibDoc/internal/pathguard"

// safeFinalPath 统一走 pathguard 的句柄最终路径解析（同时展开软链与 junction）。
func safeFinalPath(p string) (string, error) {
	return pathguard.ResolveSymlinks(p)
}
