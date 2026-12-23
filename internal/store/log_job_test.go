package store

import (
	"os"
	"strings"
	"testing"
)

// 任务级运行日志必须在持久化文本里带上任务 ID，并发或重启后可按 ID 回溯；
// 空 jobID 保持旧行格式，不能改变 /api/logs 既有的普通日志契约。
func TestLogfJobIncludesJobID(t *testing.T) {
	setupConfigDir(t)
	defer closeLogSink()

	LogfJob(" job-123 ", "warn", "任务失败")
	b, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "[WARN] [job:job-123] 任务失败") {
		t.Fatalf("任务日志应带 job id、归一化级别并立即落盘，实际：%q", s)
	}

	LogfJob("", "ERROR", "全局错误")
	b, err = os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	s = string(b)
	if !strings.Contains(s, "[ERROR] 全局错误") {
		t.Fatalf("空 jobID 应保持普通日志格式，实际：%q", s)
	}
	if strings.Contains(s, "[job:]") {
		t.Fatalf("空 jobID 不应输出空任务标记：%q", s)
	}
}
