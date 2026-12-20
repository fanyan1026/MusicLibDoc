//go:build !linux

package scan

// lowerScanPriority 在非 Linux 平台不做任何事：Windows/macOS 上调进程优先级
// 需要各自的 API，而这两个平台不是 NAS 的部署目标，先不引额外依赖。
func lowerScanPriority(nice int) func() { return func() {} }
