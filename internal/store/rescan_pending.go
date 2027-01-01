package store

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// rescan-pending.json 只保存“已搬过文件、下次启动要补扫”的目录提示：
// 它不是业务真源，损坏或丢失只会少一次增量补扫，不能阻塞启动。
func rescanPendingFile() string {
	return filepath.Join(DataDir(), "rescan-pending.json")
}

// LoadRescanPendingDirs 读取上次优雅关闭留下的待补扫目录。
// 文件不存在按空队列处理；内容损坏只告警，不返回错误阻塞启动。
func LoadRescanPendingDirs() []string {
	raw, err := os.ReadFile(rescanPendingFile()) // #nosec G304 -- 路径固定为当前数据目录下的提示文件
	if err != nil {
		if !os.IsNotExist(err) {
			Logf("WARN", "Failed to read pending rescan hints: "+err.Error())
		}
		return nil
	}
	var dirs []string
	if err := json.Unmarshal(raw, &dirs); err != nil {
		Logf("WARN", "Ignoring corrupt pending rescan hints: "+err.Error())
		return nil
	}
	return dirs
}

// SaveRescanPendingDirs 原子写入待补扫目录；空队列删除提示文件。
func SaveRescanPendingDirs(dirs []string) error {
	path := rescanPendingFile()
	if len(dirs) == 0 {
		err := os.Remove(path)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	raw, err := json.Marshal(dirs)
	if err != nil {
		return err
	}
	return AtomicWriteMode(path, string(raw), 0o600)
}
