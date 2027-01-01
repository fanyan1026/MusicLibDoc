package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// instanceLock 是数据目录级别的进程实例锁。锁文件常驻不删除：删除锁文件
// 会制造新旧 inode 的经典竞态，让两个进程各自锁住不同文件而同时运行。
type instanceLock struct {
	file *os.File
	path string
}

func acquireInstanceLock(dataDir string) (*instanceLock, error) {
	if dataDir == "" {
		return nil, fmt.Errorf("数据目录为空")
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, ".musiclibdoc.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600) // #nosec G304 -- 固定私有数据目录下的实例锁文件
	if err != nil {
		return nil, err
	}
	if err := lockInstanceFile(f); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("实例锁被占用：%w", err)
	}
	return &instanceLock{file: f, path: path}, nil
}

func (l *instanceLock) Release() {
	if l == nil || l.file == nil {
		return
	}
	_ = unlockInstanceFile(l.file)
	_ = l.file.Close()
	l.file = nil
}
