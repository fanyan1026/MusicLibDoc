package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstanceLockExcludesSecondHolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	first, err := acquireInstanceLock(dir)
	if err != nil {
		t.Fatalf("首次获取实例锁失败：%v", err)
	}
	second, err := acquireInstanceLock(dir)
	if err == nil {
		second.Release()
		first.Release()
		t.Fatal("同一数据目录的第二个实例必须被实例锁拦住")
	}
	if _, statErr := os.Stat(filepath.Join(dir, ".musiclibdoc.lock")); statErr != nil {
		t.Fatalf("锁文件应创建在数据目录下：%v", statErr)
	}
	first.Release()
	first.Release() // 幂等释放不应 panic/报错

	third, err := acquireInstanceLock(dir)
	if err != nil {
		t.Fatalf("释放实例锁后应能重新获取：%v", err)
	}
	third.Release()
	if _, err := os.Stat(filepath.Join(dir, ".musiclibdoc.lock")); err != nil {
		t.Fatalf("释放时不应删除锁文件（删除会制造新旧 inode 竞态）：%v", err)
	}
}

func TestInstanceLockRejectsEmptyDataDir(t *testing.T) {
	if lk, err := acquireInstanceLock(""); err == nil {
		lk.Release()
		t.Fatal("空数据目录不应获取实例锁")
	}
}
