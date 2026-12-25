package fix

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/storage"
)

func TestWrapSourceKeptErrorKeepsSentinel(t *testing.T) {
	err := wrapSourceKeptError(errors.New("remove boom"))
	if !errors.Is(err, storage.ErrSourceKept) {
		t.Fatalf("应保留 ErrSourceKept 包装，实际 %v", err)
	}
	if !strings.Contains(err.Error(), "删除原歌词文件失败") {
		t.Fatalf("应保留面向用户的说明，实际 %v", err)
	}
}

func TestMoveFileVerifiedRefusesExistingTarget(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "old.lrc")
	dst := filepath.Join(dir, "new.lrc")
	if err := os.WriteFile(src, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := moveFileVerified(src, dst); err == nil || !strings.Contains(err.Error(), "已存在") {
		t.Fatalf("目标已存在应拒绝，实际 %v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "old" {
		t.Fatalf("目标被覆盖：%q", got)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("拒绝后源文件不应消失：%v", err)
	}
}

// 上次跨设备移动已把同一份内容发布到目标、只是没删掉源：重试时目标与源
// 逐字节一致，应清掉源并视作完成，不再误报「目标已存在」。
func TestMoveFileVerifiedCleansSourceWhenTargetIdentical(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "old.lrc")
	dst := filepath.Join(dir, "new.lrc")
	same := []byte("[00:01]same")
	if err := os.WriteFile(src, same, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, same, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := moveFileVerified(src, dst); err != nil {
		t.Fatalf("目标内容与源一致时应完成清理，实际 %v", err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("源文件应已删除：%v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != string(same) {
		t.Fatalf("目标内容不应改变：%q", got)
	}
}
