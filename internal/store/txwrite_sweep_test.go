package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 崩溃留下的 .mltx- 留底要在启动时清掉，但不能误删正在写的（新鲜的）那一份。
func TestSweepStaleTxFiles(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "album")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	excluded := filepath.Join(dir, "skipme")
	if err := os.MkdirAll(excluded, 0o750); err != nil {
		t.Fatal(err)
	}

	write := func(p string) string {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	oldTime := time.Now().Add(-3 * time.Hour)
	age := func(p string) {
		if err := os.Chtimes(p, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
	}

	staleRoot := write(filepath.Join(dir, ".song.lrc.mltx-aaaaaaaaaaaa"))
	staleSub := write(filepath.Join(sub, ".song.mp3.mltx-bbbbbbbbbbbb"))
	staleSkip := write(filepath.Join(excluded, ".song.mp3.mltx-cccccccccccc"))
	freshStage := write(filepath.Join(dir, ".song.mp3.mltx-dddddddddddd"))
	oldNormal := write(filepath.Join(dir, "song.lrc"))
	hiddenDir := filepath.Join(dir, ".hidden")
	if err := os.MkdirAll(hiddenDir, 0o750); err != nil {
		t.Fatal(err)
	}
	weird := write(filepath.Join(dir, ".mltx-not-a-stage"))
	for _, p := range []string{staleRoot, staleSub, staleSkip, oldNormal, weird} {
		age(p)
	}
	// 新鲜的留底保持当前时间。
	age(freshStage)
	if err := os.Chtimes(freshStage, time.Now(), time.Now()); err != nil {
		t.Fatal(err)
	}

	removed, err := SweepStaleTxFiles([]string{dir}, TxSweepMaxAge, map[string]bool{excluded: true})
	if err != nil {
		t.Fatalf("清理应成功: %v", err)
	}
	if removed != 2 {
		t.Fatalf("应删除 2 个超龄留底，实际 %d", removed)
	}
	for _, p := range []string{staleRoot, staleSub} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("超龄留底应被删除: %s", p)
		}
	}
	for _, p := range []string{freshStage, staleSkip, oldNormal, weird} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("不该删除 %s: %v", p, err)
		}
	}

	// 目录不存在时静默跳过，不能因为配置里一个失效路径就让启动流程报错。
	if n, err := SweepStaleTxFiles([]string{filepath.Join(dir, "缺失目录")}, TxSweepMaxAge, nil); n != 0 || err != nil {
		t.Fatalf("缺失目录应静默跳过，实际 n=%d err=%v", n, err)
	}
	// 重复的目录只扫一次。
	if n, _ := SweepStaleTxFiles([]string{dir, dir}, 0, nil); n != 0 {
		t.Fatalf("maxAge<=0 时应直接返回，实际 %d", n)
	}
}
