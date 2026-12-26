//go:build !linux

package organize

import "runtime"

// caseInsensitiveFS 在 Windows 与 macOS 上按常见的默认大小写不敏感语义处理；
// 其它平台按大小写敏感处理。
func caseInsensitiveFS(path string) bool {
	return runtime.GOOS == "windows" || runtime.GOOS == "darwin"
}
