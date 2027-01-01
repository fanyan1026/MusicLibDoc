package filetx

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func backupEntries(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		if strings.Contains(e.Name(), ".mltx-") {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestNewBackupCopiesAndRestores(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(target, []byte("before"), 0o640); err != nil {
		t.Fatal(err)
	}
	prepared := ""
	b, err := NewBackup(target, BackupOptions{Prepare: func(stage string) error {
		prepared = stage
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	stage := b.StagePath()
	if stage == "" || prepared != stage {
		t.Fatalf("留底路径或 Prepare 调用异常：stage=%q prepared=%q", stage, prepared)
	}
	if !regexp.MustCompile(`^\..+\.mltx-[0-9a-f]{12}$`).MatchString(filepath.Base(stage)) {
		t.Fatalf("留底文件名不符合识别规则：%s", filepath.Base(stage))
	}
	if got, _ := os.ReadFile(stage); string(got) != "before" {
		t.Fatalf("留底内容不对：%q", got)
	}
	if err := os.WriteFile(target, []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.Restore(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(target); string(got) != "before" {
		t.Fatalf("还原后内容不对：%q", got)
	}
	b.Discard()
	if _, err := os.Stat(stage); !os.IsNotExist(err) {
		t.Fatalf("Discard 应删除留底：%v", err)
	}
}

func TestNewBackupMissingTargetAndFailureCleanup(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.lrc")
	b, err := NewBackup(missing, BackupOptions{})
	if err != nil {
		t.Fatalf("不存在的目标不应报错：%v", err)
	}
	if b.StagePath() != "" {
		t.Fatalf("不存在的目标应返回空留底：%q", b.StagePath())
	}
	if err := b.Restore(); err == nil {
		t.Fatal("无留底时 Restore 应报错")
	}

	target := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(target, []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("backup sync failed")
	swapOps(t, func(o *ops) { o.sync = func(*os.File) error { return sentinel } })
	if _, err := NewBackup(target, BackupOptions{}); !errors.Is(err, sentinel) {
		t.Fatalf("留底刷盘失败应返回错误：%v", err)
	}
	if left := backupEntries(t, dir); len(left) != 0 {
		t.Fatalf("留底失败应清理临时文件：%v", left)
	}
}

func TestNewBackupRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	secretDir := t.TempDir()
	secret := filepath.Join(secretDir, "secret.lrc")
	if err := os.WriteFile(secret, []byte("SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "song.lrc")
	if err := os.Symlink(secret, target); err != nil {
		t.Skipf("当前环境不能创建文件符号链接：%v", err)
	}
	t.Cleanup(func() { _ = os.Remove(target) })
	if _, err := NewBackup(target, BackupOptions{}); !errors.Is(err, ErrTargetNotRegular) {
		t.Fatalf("NewBackup 应拒绝符号链接，实际 %v", err)
	}
	if left := backupEntries(t, dir); len(left) != 0 {
		t.Fatalf("拒绝留底后不应生成临时文件：%v", left)
	}
	if got, err := os.ReadFile(secret); err != nil || string(got) != "SECRET" {
		t.Fatalf("库外文件不应被读取或改写：%q err=%v", got, err)
	}
	if fi, err := os.Lstat(target); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("拒绝后原符号链接应保持不变：fi=%v err=%v", fi, err)
	}
}

func TestNewBackupRejectsDanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "song.lrc")
	missing := filepath.Join(t.TempDir(), "missing.lrc")
	if err := os.Symlink(missing, target); err != nil {
		t.Skipf("当前环境不能创建文件符号链接：%v", err)
	}
	t.Cleanup(func() { _ = os.Remove(target) })
	if _, err := NewBackup(target, BackupOptions{}); !errors.Is(err, ErrTargetNotRegular) {
		t.Fatalf("NewBackup 应拒绝悬空符号链接，实际 %v", err)
	}
	if left := backupEntries(t, dir); len(left) != 0 {
		t.Fatalf("拒绝留底后不应生成临时文件：%v", left)
	}
	if fi, err := os.Lstat(target); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("拒绝后原悬空符号链接应保持不变：fi=%v err=%v", fi, err)
	}
}

func TestNewBackupRejectsDirectory(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "adir")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := NewBackup(target, BackupOptions{}); !errors.Is(err, ErrTargetNotRegular) {
		t.Fatalf("NewBackup 应拒绝目录目标，实际 %v", err)
	}
	if left := backupEntries(t, dir); len(left) != 0 {
		t.Fatalf("拒绝留底后不应生成临时文件：%v", left)
	}
}

func TestBackupRestoreFallsBackToCopyOver(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(target, []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := NewBackup(target, BackupOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	swapOps(t, func(o *ops) { o.renameRetry = func(string, string) error { return errors.New("rename failed") } })
	if err := b.Restore(); err != nil {
		t.Fatalf("rename 失败应退回复制还原：%v", err)
	}
	if got, _ := os.ReadFile(target); string(got) != "before" {
		t.Fatalf("复制还原内容不对：%q", got)
	}
	b.Discard()
	if left := backupEntries(t, dir); len(left) != 0 {
		t.Fatalf("清理后不应残留留底：%v", left)
	}
}

func TestBackupRestoreFallbackRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(target, []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := NewBackup(target, BackupOptions{})
	if err != nil {
		t.Fatal(err)
	}
	secretDir := t.TempDir()
	secret := filepath.Join(secretDir, "secret.lrc")
	if err := os.WriteFile(secret, []byte("SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, target); err != nil {
		t.Skipf("当前环境不能创建文件符号链接：%v", err)
	}
	t.Cleanup(func() { _ = os.Remove(target) })
	swapOps(t, func(o *ops) { o.renameRetry = func(string, string) error { return errors.New("rename failed") } })
	if err := b.Restore(); !errors.Is(err, ErrTargetNotRegular) {
		t.Fatalf("复制还原回退应拒绝软链目标，实际 %v", err)
	}
	if got, err := os.ReadFile(secret); err != nil || string(got) != "SECRET" {
		t.Fatalf("库外文件不应被改写：%q err=%v", got, err)
	}
	if fi, err := os.Lstat(target); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("拒绝后原符号链接应保持不变：fi=%v err=%v", fi, err)
	}
}
