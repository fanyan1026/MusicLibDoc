package httpapi

// 路径重排的回滚语义：磁盘已搬、曲库写失败时，必须把文件搬回原位，
// 不能回一个 "moved" 让用户以为成功（重启后曲库还指着旧路径）。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestRelocateTrackFileRollsBackOnDBWriteFailure(t *testing.T) {
	oldVar, hadVar := os.LookupEnv("TRIM_PKGVAR")
	base := t.TempDir()
	// 数据目录故意不建：曲库（sqlite）打不开，DbWrite 必然失败。
	dataDir := filepath.Join(base, "data-not-created")
	t.Setenv("TRIM_PKGVAR", dataDir)
	store.InitPaths()
	t.Cleanup(func() {
		if hadVar {
			_ = os.Setenv("TRIM_PKGVAR", oldVar)
		} else {
			_ = os.Unsetenv("TRIM_PKGVAR")
		}
		store.InitPaths()
	})

	libDir := filepath.Join(base, "music")
	from := filepath.Join(libDir, "旧位置", "a.flac")
	if err := os.MkdirAll(filepath.Dir(from), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(from, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(libDir, "新专辑", "a.flac")

	if _, err := relocateTrackFile("any-id", from, dst); err == nil {
		t.Fatal("曲库写失败时必须把错误返回给调用方")
	}
	if _, err := os.Stat(from); err != nil {
		t.Fatalf("回滚后文件应回到原位：%v", err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("回滚后目标位置不应残留文件：%v", err)
	}
}
