package organize

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMoveFileSameTree(t *testing.T) {
	dir := t.TempDir()
	oldDir := filepath.Join(dir, "库", "旧专辑")
	newDir := filepath.Join(dir, "库", "新专辑")
	if err := os.MkdirAll(oldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	from := filepath.Join(oldDir, "歌.wav")
	if err := makeWAV(from, 1); err != nil {
		t.Fatal(err)
	}

	to := filepath.Join(newDir, "01 - 歌.wav")
	if err := MoveFile(from, to); err != nil {
		t.Fatalf("搬移失败：%v", err)
	}
	if _, err := os.Stat(from); !os.IsNotExist(err) {
		t.Fatal("旧位置还留着文件")
	}
	if fi, err := os.Stat(to); err != nil || fi.Size() == 0 {
		t.Fatalf("新位置没有文件：%v", err)
	}

	PruneEmptyDirs(oldDir, filepath.Join(dir, "库"))
	if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
		t.Fatal("搬空后旧目录应该被清理")
	}
}

func TestMoveFileRefusesExistingTarget(t *testing.T) {
	dir := t.TempDir()
	from := filepath.Join(dir, "a", "歌.wav")
	to := filepath.Join(dir, "b", "歌.wav")
	if err := os.MkdirAll(filepath.Dir(from), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := makeWAV(from, 1); err != nil {
		t.Fatal(err)
	}
	if err := makeWAV(to, 2); err != nil {
		t.Fatal(err)
	}
	if err := MoveFile(from, to); err == nil {
		t.Fatal("目标已存在时必须拒绝，不能隐式覆盖")
	}
	if _, err := os.Stat(from); err != nil {
		t.Fatal("拒绝覆盖时源文件不能被动")
	}
}

func TestDriftReason(t *testing.T) {
	if got := driftReason("/库/专辑/01 - 歌.flac", "/库/专辑/01 - 歌.flac"); got != "路径不同" {
		t.Fatalf("完全相同时的兜底文案不对：%s", got)
	}
	if got := driftReason("/库/旧/01 - 歌.flac", "/库/新/01 - 歌.flac"); got != "目录不同" {
		t.Fatalf("目录层差异识别错：%s", got)
	}
	if got := driftReason("/库/专辑/旧名.flac", "/库/专辑/01 - 新名.flac"); got != "文件名不同" {
		t.Fatalf("文件名层差异识别错：%s", got)
	}
}
