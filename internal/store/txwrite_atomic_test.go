package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 新建文件的写后校验失败清理必须只删本次发布的那一份：verify 期间路径被
// 并发替换后，绝不能把替换者写入的文件误删。
func TestTxWriteAtomicNewFileDoesNotDeleteConcurrentReplacement(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "new.lrc")
	competitor := []byte("competitor-content")
	err := TxWriteAtomic(p, "mine-content", func(path string) error {
		if err := os.Remove(path); err != nil {
			return err
		}
		if err := os.WriteFile(path, competitor, 0o644); err != nil {
			return err
		}
		return errors.New("verify failed")
	})
	if err == nil {
		t.Fatal("校验失败应返回错误")
	}
	if !strings.Contains(err.Error(), "删除失败") {
		t.Fatalf("并发替换场景应明确告知未删除：%v", err)
	}
	got, rerr := os.ReadFile(p)
	if rerr != nil {
		t.Fatalf("并发替换者文件应保留：%v", rerr)
	}
	if string(got) != string(competitor) {
		t.Fatalf("并发替换者文件被改动：%q", got)
	}
}

// 正常路径：新建文件发布成功并通过校验后，内容与身份均正确。
func TestTxWriteAtomicCreatesAndVerifiesNewFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "new.lrc")
	if err := TxWriteAtomic(p, "hello", func(path string) error {
		got, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if string(got) != "hello" {
			return errors.New("content mismatch")
		}
		return nil
	}); err != nil {
		t.Fatalf("新建文件写入失败：%v", err)
	}
	if got, _ := os.ReadFile(p); string(got) != "hello" {
		t.Fatalf("文件内容异常：%q", got)
	}
}

// 新建文件校验失败且路径仍属于本次写入时，应删除半成品并返回 tx_deleted。
func TestTxWriteAtomicNewFileVerifyFailureDeletesOwnFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "own.lrc")
	err := TxWriteAtomic(p, "bad", func(string) error { return errors.New("verify failed") })
	if err == nil || !strings.Contains(err.Error(), "已删除新建文件") {
		t.Fatalf("校验失败应删除本次新建文件：%v", err)
	}
	if _, serr := os.Stat(p); !os.IsNotExist(serr) {
		t.Fatalf("新建文件应已删除，stat err=%v", serr)
	}
}
