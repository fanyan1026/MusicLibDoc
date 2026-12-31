package filetx

import (
	"io"
	"os"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
)

// ops 集中所有可故障注入的文件系统步骤；生产使用默认实现，测试可替换单步失败。
type ops struct {
	write           func(*os.File, []byte) (int, error)
	chmod           func(*os.File, os.FileMode) error
	sync            func(*os.File) error
	close           func(*os.File) error
	remove          func(string) error
	link            func(string, string) error
	copy            func(io.Writer, io.Reader) (int64, error)
	renameRetry     func(string, string) error
	renameNoReplace func(string, string) error
}

var fileOps = ops{
	write:           func(f *os.File, p []byte) (int, error) { return f.Write(p) },
	chmod:           func(f *os.File, m os.FileMode) error { return f.Chmod(m) },
	sync:            func(f *os.File) error { return f.Sync() },
	close:           func(f *os.File) error { return f.Close() },
	remove:          os.Remove,
	link:            os.Link,
	copy:            io.Copy,
	renameRetry:     atomicfs.RenameRetry,
	renameNoReplace: atomicfs.RenameNoReplace,
}
