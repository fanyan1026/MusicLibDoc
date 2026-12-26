package storage

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoveProbeTempFailureBranches(t *testing.T) {
	old := probeRemoveFile
	t.Cleanup(func() { probeRemoveFile = old })
	// 权限拒绝 -> 标记为「能建不能删」，并记录残留路径日志。
	probeRemoveFile = func(string) error { return fs.ErrPermission }
	var logged string
	err := removeProbeTemp("/tmp/probe-x", func(s string) { logged = s })
	if err == nil || !isDeleteDenied(err) || !strings.Contains(logged, "/tmp/probe-x") {
		t.Fatalf("permission failure should be delete-denied with log, err=%v log=%q", err, logged)
	}
	// 普通删除错误 -> 中文兜底错误。
	probeRemoveFile = func(string) error { return errors.New("busy") }
	err = removeProbeTemp("/tmp/probe-y", nil)
	if err == nil || isDeleteDenied(err) || !strings.Contains(err.Error(), "删除写探测临时文件失败") {
		t.Fatalf("generic remove failure message wrong: %v", err)
	}
	// 文件已不存在视为清理成功。
	probeRemoveFile = func(string) error { return fs.ErrNotExist }
	if err := removeProbeTemp("/tmp/probe-z", nil); err != nil {
		t.Fatalf("not-exist should be ignored, got %v", err)
	}
}

func TestCheckDirAccessProbeFailureBranches(t *testing.T) {
	oldCreate := probeCreateTemp
	oldRemove := probeRemoveFile
	t.Cleanup(func() {
		probeCreateTemp = oldCreate
		probeRemoveFile = oldRemove
	})
	dir := t.TempDir()
	// 临时文件创建失败直接返回错误。
	probeCreateTemp = func(string, string) (*os.File, error) { return nil, errors.New("disk full") }
	if err := CheckDirAccess(dir, true); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("create-temp failure should pass through, got %v", err)
	}
	// 写探测内容失败：关闭句柄后仍尝试清理临时文件并返回写失败。
	probeCreateTemp = func(d, pattern string) (*os.File, error) {
		f, err := os.CreateTemp(d, pattern)
		if err != nil {
			return nil, err
		}
		_ = f.Close()
		return f, nil
	}
	if err := CheckDirAccess(dir, true); err == nil || !strings.Contains(err.Error(), "写入写探测临时文件失败") {
		t.Fatalf("write-probe failure message wrong: %v", err)
	}
	// 第二次创建目标探测文件失败：清理第一个临时文件并返回目标创建错误。
	calls := 0
	probeCreateTemp = func(d, pattern string) (*os.File, error) {
		calls++
		if calls == 2 {
			return nil, errors.New("no space for target")
		}
		return os.CreateTemp(d, pattern)
	}
	if err := CheckDirAccess(dir, true); err == nil || !strings.Contains(err.Error(), "no space for target") {
		t.Fatalf("target-temp failure should pass through, got %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("probe temp file should be cleaned up, left: %v", entries)
	}
}

func TestCheckDirAccessRenameOverwriteFailureCleansBothTempFiles(t *testing.T) {
	oldRename := probeRenameFile
	t.Cleanup(func() { probeRenameFile = oldRename })
	dir := filepath.Join(t.TempDir(), "probe-dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	probeRenameFile = func(string, string) error { return errors.New("rename denied") }
	if err := CheckDirAccess(dir, true); err == nil || !strings.Contains(err.Error(), "改名覆盖失败") {
		t.Fatalf("rename failure message wrong: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("both probe temp files should be cleaned, left: %v", entries)
	}
}
