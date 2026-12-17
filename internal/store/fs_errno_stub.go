//go:build !unix && !windows

package store

// isReadOnlyFS 在既没有 EROFS 也没有 Windows 写保护错误码的平台上不做判断。
// 保留独立文件而不是合成一个 !unix：plan9 的 syscall.Errno 是字符串类型，
// 与 windows 的数值型 Errno 不能共用同一段常量定义。
func isReadOnlyFS(err error) bool {
	return false
}
