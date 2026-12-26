package fix

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestWriteTextWithBackupLockedReadErrorAbortsWithoutOverwrite(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(p, []byte("[00:01.00]旧歌词\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := readLyricRaw
	t.Cleanup(func() { readLyricRaw = old })
	readLyricRaw = func(string) ([]byte, error) { return nil, errors.New("permission denied") }
	var logs []string
	err := WriteTextWithBackupLocked(p, "[00:01.00]新歌词\n", func(level, msg string) { logs = append(logs, msg) })
	if err == nil {
		t.Fatal("读取旧歌词失败时必须中止覆盖，不能当作新文件继续写")
	}
	if de, ok := core.DetailErrorOf(err); !ok || de.Code != "lrc_write_io" {
		t.Fatalf("应返回 lrc_write_io，实际 %v", err)
	}
	if !strings.Contains(err.Error(), "未做任何修改") {
		t.Fatalf("错误文案应说明未做任何修改：%v", err)
	}
	got, rerr := os.ReadFile(p)
	if rerr != nil || string(got) != "[00:01.00]旧歌词\n" {
		t.Fatalf("原歌词不应被覆盖：%q err=%v", got, rerr)
	}
	if _, statErr := os.Stat(p + ".bak"); !os.IsNotExist(statErr) {
		t.Fatalf("不应生成备份文件：%v", statErr)
	}
	if len(logs) == 0 {
		t.Fatal("应记录读取失败告警日志")
	}
	// 文件确实不存在时仍按新文件正常写入，不回归新建场景。
	readLyricRaw = old
	newPath := filepath.Join(dir, "new.lrc")
	if err := WriteTextWithBackupLocked(newPath, "[00:02.00]新文件\n"); err != nil {
		t.Fatalf("新文件应正常写入：%v", err)
	}
	if _, statErr := os.Stat(newPath + ".bak"); !os.IsNotExist(statErr) {
		t.Fatalf("新文件不应生成备份：%v", statErr)
	}
}
