//go:build !linux && !windows

package scan

// lowerScanPriority 在既不是 Linux 也不是 Windows 的平台不做任何事：
// 这两个平台已分别用 nice / SetPriorityClass 实现降权。
func lowerScanPriority(nice int) func() { return func() {} }
