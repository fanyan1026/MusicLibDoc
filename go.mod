module github.com/fanyan1026/MusicLibDoc

go 1.26.0

// 标准库安全补丁（GO-2026-7038/7049/7051/7052）修复于 1.27.5。
toolchain go1.27.5

require golang.org/x/text v0.45.0

require golang.org/x/image v0.49.0

require (
	github.com/fsnotify/fsnotify v1.10.1
	github.com/hanxi/tag v0.0.0-20261125163738-bf09aa84183a
	golang.org/x/sys v0.51.0
	modernc.org/sqlite v1.64.0
)

require (
	github.com/dustin/go-humanize v1.1.0 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/ncruces/go-strftime v1.1.0 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	golang.org/x/time v0.16.0 // indirect
	modernc.org/libc v1.80.1 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.12.1 // indirect
)
