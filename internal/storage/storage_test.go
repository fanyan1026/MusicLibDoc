package storage

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
)

func TestMoveNoReplaceSameVolume(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.txt")
	dst := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(src, []byte("hello"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := MoveNoReplace(src, dst); err != nil {
		t.Fatalf("同盘移动失败：%v", err)
	}
	if _, err := os.Stat(src); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("移动后源文件应不存在")
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "hello" {
		t.Fatalf("目标内容错误：%q, %v", got, err)
	}
}

func TestMoveNoReplaceRefusesExistingTarget(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.txt")
	dst := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(src, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := MoveNoReplace(src, dst)
	if !errors.Is(err, fs.ErrExist) {
		t.Fatalf("目标已存在应返回 fs.ErrExist，实际 %v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "old" {
		t.Fatalf("目标被覆盖：%q", got)
	}
	if got, _ := os.ReadFile(src); string(got) != "new" {
		t.Fatalf("源文件不应被删除：%q", got)
	}
}

// 模拟 rename 返回 EXDEV：第一次失败，后续发布临时文件时走真实实现。
func withCrossDeviceOnce(t *testing.T) {
	t.Helper()
	old := renameNoReplace
	calls := 0
	renameNoReplace = func(src, dst string) error {
		calls++
		if calls == 1 {
			return errCrossDevice
		}
		return atomicfs.RenameNoReplace(src, dst)
	}
	t.Cleanup(func() { renameNoReplace = old })
}

func TestMoveNoReplaceCrossDeviceFallsBackToCopy(t *testing.T) {
	withCrossDeviceOnce(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "src", "a.flac")
	dst := filepath.Join(dir, "dst", "b.flac")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	want := []byte("audio-bytes-for-cross-device-move")
	if err := os.WriteFile(src, want, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := MoveNoReplace(src, dst); err != nil {
		t.Fatalf("跨盘回退失败：%v", err)
	}
	if _, err := os.Stat(src); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("跨盘移动后源文件应删除")
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != string(want) {
		t.Fatalf("跨盘复制内容错误：%q, %v", got, err)
	}
}

func TestMoveNoReplaceCrossDeviceRefusesExistingTarget(t *testing.T) {
	withCrossDeviceOnce(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "a.txt")
	dst := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(src, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MoveNoReplace(src, dst); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("跨盘目标已存在应返回 fs.ErrExist，实际 %v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "old" {
		t.Fatalf("目标被覆盖：%q", got)
	}
	if got, _ := os.ReadFile(src); string(got) != "new" {
		t.Fatalf("源文件不应被删除：%q", got)
	}
}

func TestMoveNoReplaceDoesNotFallbackOnPermission(t *testing.T) {
	old := renameNoReplace
	renameNoReplace = func(src, dst string) error { return fs.ErrPermission }
	t.Cleanup(func() { renameNoReplace = old })
	dir := t.TempDir()
	src := filepath.Join(dir, "a.txt")
	dst := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MoveNoReplace(src, dst); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("权限错误应原样返回，实际 %v", err)
	}
	if _, err := os.Stat(dst); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("权限错误时不应创建目标文件")
	}
}

// 跨设备移动在临时文件发布后、删源前，源路径被替换成另一个文件：
// 已发布的目标保留原内容，但绝不能把刚换进来的新源文件删掉。
func TestMoveNoReplaceCrossDeviceKeepsReplacedSource(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.txt")
	dst := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(src, []byte("original"), 0o640); err != nil {
		t.Fatal(err)
	}
	old := renameNoReplace
	calls := 0
	renameNoReplace = func(s, d string) error {
		calls++
		if calls == 1 {
			return errCrossDevice
		}
		// 模拟在发布瞬间，外部把源路径换成了另一个 inode 的文件。
		replacement := filepath.Join(dir, "replacement.txt")
		if err := os.WriteFile(replacement, []byte("new-source"), 0o640); err != nil {
			t.Errorf("写替换源失败：%v", err)
			return err
		}
		if err := os.Remove(src); err != nil {
			t.Errorf("移除旧源失败：%v", err)
			return err
		}
		if err := os.Rename(replacement, src); err != nil {
			t.Errorf("替换源路径失败：%v", err)
			return err
		}
		return atomicfs.RenameNoReplace(s, d)
	}
	t.Cleanup(func() { renameNoReplace = old })

	err := MoveNoReplace(src, dst)
	if !errors.Is(err, ErrSourceKept) {
		t.Fatalf("源路径被替换时应返回 ErrSourceKept，实际 %v", err)
	}
	if got, rerr := os.ReadFile(dst); rerr != nil || string(got) != "original" {
		t.Fatalf("目标应保留已发布的原文件内容：%q err=%v", got, rerr)
	}
	if got, rerr := os.ReadFile(src); rerr != nil || string(got) != "new-source" {
		t.Fatalf("删源前必须复核 inode，不能删掉新换进来的源文件：%q err=%v", got, rerr)
	}
}

func TestProbeClassifiesMissingAndNotDir(t *testing.T) {
	dir := t.TempDir()
	if h := Probe(dir, true); !h.OK() {
		t.Fatalf("可写临时目录应健康：%+v", h)
	}
	missing := filepath.Join(dir, "nope")
	if h := Probe(missing, false); h.Kind != RootMissing {
		t.Fatalf("不存在的目录应归类 missing，实际 %s", h.Kind)
	}
	file := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if h := Probe(file, false); h.Kind != RootNotDir {
		t.Fatalf("普通文件应归类 not_dir，实际 %s", h.Kind)
	}
	if h := Probe("  ", false); h.Kind != RootEmpty {
		t.Fatalf("空路径应归类 empty，实际 %s", h.Kind)
	}
}

func TestClassifyOfflineAndDescribe(t *testing.T) {
	err := errors.New("Host is down")
	if got := Classify(err); got != RootOffline {
		t.Fatalf("网络断开应归类 offline，实际 %s", got)
	}
	msg := DescribeFSAccessError(err, "/mnt/nas/music", false)
	if !strings.Contains(msg, "离线") || !strings.Contains(msg, "网络存储") {
		t.Fatalf("离线提示不可执行：%s", msg)
	}
}

func TestLibraryFSCheckAggregatesFailures(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing")
	err := NewLibraryFS([]string{dir, missing}).Check(true)
	if err == nil || !strings.Contains(err.Error(), missing) {
		t.Fatalf("应合并报告坏根：%v", err)
	}
	if health := NewLibraryFS([]string{dir}).Probe(true); len(health) != 1 || !health[0].OK() {
		t.Fatalf("健康根结果错误：%+v", health)
	}
}

func TestDescribeAndWrapPermission(t *testing.T) {
	err := &fs.PathError{Op: "open", Path: "/music/a.lrc", Err: fs.ErrPermission}
	if got := Classify(err); got != RootPermission {
		t.Fatalf("权限错误应归类 permission，实际 %s", got)
	}
	if msg := DescribeFSAccessError(err, "/music", true); !strings.Contains(msg, "访问权限") {
		t.Fatalf("权限提示应指向飞牛访问权限：%s", msg)
	}
	once := WrapDirWriteError(errors.New("permission denied"), "/music/a.lrc")
	twice := WrapDirWriteError(once, "/music/a.lrc")
	if once.Error() != twice.Error() {
		t.Fatalf("包装必须幂等：%q vs %q", once.Error(), twice.Error())
	}
	if got := WrapDirWriteError(errors.New("disk full"), "/music/a.lrc"); got.Error() != "disk full" {
		t.Fatal("非权限错误不应被包装")
	}
}

func TestDeleteDeniedClassification(t *testing.T) {
	base := &fs.PathError{Op: "remove", Path: "/music/.mld-write-test-1", Err: fs.ErrPermission}
	err := &dirDeleteDeniedError{err: base}
	if got := Classify(err); got != RootDeleteDenied {
		t.Fatalf("删除被拒应归类 delete_denied，实际 %s", got)
	}
	if msg := DescribeFSAccessError(err, "/music", true); !strings.Contains(msg, "删除") {
		t.Fatalf("提示应说明删除权限：%s", msg)
	}
}

func TestIsPermissionText(t *testing.T) {
	if !isPermissionText(errors.New("Access is denied")) {
		t.Fatal("大小写不同的 access is denied 也应识别")
	}
	if isPermissionText(errors.New("disk full")) {
		t.Fatal("非权限错误不应被误判")
	}
}

func TestWrapDirWriteErrorPermissionTextAndDir(t *testing.T) {
	err := WrapDirWriteError(errors.New("permission denied"), "/music/a.flac")
	if err == nil || !strings.Contains(err.Error(), "访问权限") {
		t.Fatalf("裸 permission denied 也应补上目录与授权提示，实际：%v", err)
	}
	dirErr := WrapDirWriteErrorDir(errors.New("permission denied"), "/music/歌手/专辑")
	if dirErr == nil || !strings.Contains(dirErr.Error(), "/music/歌手/专辑") {
		t.Fatalf("目录包装应包含目标目录本身，实际：%v", dirErr)
	}
}

func TestWrapDirWriteErrorWrapsOffline(t *testing.T) {
	err := WrapDirWriteError(errors.New("host is down"), "/mnt/nas/a.flac")
	if !strings.Contains(err.Error(), "离线") {
		t.Fatalf("离线写错误应补网络存储提示：%v", err)
	}
}

// 跨设备移动已完成目标发布，但删除源文件失败时必须返回 ErrSourceKept，
// 让调用方区分「目标本来已存在（什么都没做）」与「已落位但源残留」。
func TestMoveNoReplaceReportsPublishedButSourceKept(t *testing.T) {
	withCrossDeviceOnce(t)
	old := removeSource
	removeSource = func(string) error { return fs.ErrPermission }
	t.Cleanup(func() { removeSource = old })
	dir := t.TempDir()
	src := filepath.Join(dir, "a.txt")
	dst := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(src, []byte("payload"), 0o640); err != nil {
		t.Fatal(err)
	}
	err := MoveNoReplace(src, dst)
	if !errors.Is(err, ErrSourceKept) {
		t.Fatalf("应返回 ErrSourceKept，实际 %v", err)
	}
	if errors.Is(err, fs.ErrExist) {
		t.Fatal("不能同时归类为 fs.ErrExist，否则调用方仍会误报「已存在」")
	}
	if _, serr := os.Stat(src); serr != nil {
		t.Fatalf("删源失败时源文件应保留：%v", serr)
	}
	if got, _ := os.ReadFile(dst); string(got) != "payload" {
		t.Fatalf("目标应已发布并内容一致：%q", got)
	}
}
