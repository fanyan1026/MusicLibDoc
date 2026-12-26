package store

import (
	"fmt"
	"os"
	"time"
)

// corruptBackupName 生成纳秒级唯一留档名，并在极端情况下（时钟精度不足或
// 同名文件已存在）追加序号，避免同一秒内连续两次损坏时改名互相覆盖/失败。
func corruptBackupName(path string) string {
	base := fmt.Sprintf("%s.corrupt-%d", path, time.Now().UnixNano())
	name := base
	for i := 1; i < 100; i++ {
		if _, err := os.Stat(name); os.IsNotExist(err) {
			return name
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
	return fmt.Sprintf("%s-%d", base, time.Now().UnixNano())
}
