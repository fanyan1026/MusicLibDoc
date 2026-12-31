//go:build !linux

package pathguard

import "runtime"

// CaseInsensitive 在 Windows 与 macOS 上按常见的默认大小写不敏感语义处理；
// 其它平台按大小写敏感处理。
func CaseInsensitive(path string) bool {
	return runtime.GOOS == "windows" || runtime.GOOS == "darwin"
}
