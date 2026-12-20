package store

// 运行日志轮转：超过上限就挪到 .1，只保留一份备份。

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// 轮转的正确语义是「旧内容被挪走、新文件从空开始」，不是「新文件一定小于阈值」：
// 写入是在轮转之后进行的，一批日志可能把新文件顶到阈值以上（单行就超限时
// 更是必然）。所以这里按内容判定：第一行必须只在 .1 里，不在当前文件里。
func TestLogRotatesWhenExceedingMaxBytes(t *testing.T) {
	setupConfigDir(t)
	old := logMaxBytes
	logMaxBytes = 120
	defer func() {
		logMaxBytes = old
		closeLogSink()
	}()

	// WARN/ERROR 立即落盘，方便精确控制文件增长节奏。
	for i := 0; i < 4; i++ {
		Logf("ERROR", fmt.Sprintf("%02d%s", i, strings.Repeat("x", 60)))
	}
	backup, err := os.ReadFile(logFile + ".1")
	if err != nil || len(backup) == 0 {
		t.Fatalf("超过上限后应生成 .1 备份：%v len=%d", err, len(backup))
	}
	cur, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(backup), "00x") {
		t.Fatalf("备份应保留轮转前的内容，实际 %d 字节", len(backup))
	}
	if strings.Contains(string(cur), "00x") {
		t.Fatalf("轮转后当前文件不应再有最旧那行，实际 %d 字节", len(cur))
	}
	if len(cur) >= len(backup)+4*120 {
		t.Fatalf("轮转没生效：当前 %d 字节，备份 %d 字节", len(cur), len(backup))
	}
}
