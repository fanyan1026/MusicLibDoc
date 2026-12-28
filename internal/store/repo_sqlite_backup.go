package store

import (
	"os"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
)

// moveCorruptSidecars 把 SQLite 主库的 -wal/-shm 随主库一起移到备份路径。
// WAL 里可能有已提交但未 checkpoint 的数据，直接删除会让备份缺失这部分记录；
// 留在原路径又会被新库误当成自己的日志重放。任一步失败都回滚已移动的文件。
func moveCorruptSidecars(from, to string) ([]string, error) {
	moved := make([]string, 0, 2)
	for _, suffix := range []string{"-wal", "-shm"} {
		src, dst := from+suffix, to+suffix
		if _, err := os.Stat(src); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			restoreCorruptSidecars(from, to, moved)
			return nil, err
		}
		if err := atomicfs.RenameRetry(src, dst); err != nil {
			restoreCorruptSidecars(from, to, moved)
			return nil, err
		}
		moved = append(moved, suffix)
	}
	return moved, nil
}

func restoreCorruptSidecars(from, to string, suffixes []string) {
	for _, suffix := range suffixes {
		_ = atomicfs.RenameRetry(to+suffix, from+suffix)
	}
}
