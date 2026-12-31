//go:build !linux

package organize

import "github.com/fanyan1026/MusicLibDoc/internal/pathguard"

// caseInsensitiveFS 统一走 pathguard.CaseInsensitive，与入库账本路径口径一致。
func caseInsensitiveFS(path string) bool {
	return pathguard.CaseInsensitive(path)
}
