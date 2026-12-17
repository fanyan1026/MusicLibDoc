//go:build windows

package store

// PreserveOwner 在 Windows 上不改变文件属主（ACL/owner 语义不同）。
func PreserveOwner(tmp, target string) {}
