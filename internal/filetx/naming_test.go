package filetx

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestStageBaseNameFitsNameBudget(t *testing.T) {
	long := strings.Repeat("长歌", 60) + ".lrc"
	got := stageBaseName(long)
	if len(got) > maxStageBaseBytes {
		t.Fatalf("截断后 base 仍超预算：%d", len(got))
	}
	if filepath.Ext(got) != ".lrc" {
		t.Fatalf("截断应保留扩展名：%q", got)
	}
	if short := "song.lrc"; stageBaseName(short) != short {
		t.Fatalf("短文件名不应改变：%q", stageBaseName(short))
	}
}
