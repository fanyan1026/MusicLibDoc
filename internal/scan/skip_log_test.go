package scan

import (
	"strings"
	"testing"
)

func TestLogSkippedWalkDirsUsesTypedCategories(t *testing.T) {
	var lines []string
	logf := func(level, msg string) {
		if level != "WARN" {
			t.Fatalf("level = %q, want WARN", level)
		}
		lines = append(lines, msg)
	}
	logSkippedWalkDirs([]skippedDir{
		{path: "/music/link", err: errSymlinkDirUnauthorized.Error(), benign: true, unauthorized: true},
		{path: "/music/temp", err: "skipped by design", benign: true},
		{path: "/music/secret", err: "permission denied"},
	}, logf)
	if len(lines) != 4 {
		t.Fatalf("日志条数 = %d, want 4: %v", len(lines), lines)
	}
	if !strings.Contains(lines[1], "unauthorized symlink directory skipped") || !strings.Contains(lines[1], "/music/link") {
		t.Fatalf("未授权软链分类错误: %q", lines[1])
	}
	if !strings.Contains(lines[2], "skipped by design") {
		t.Fatalf("设计跳过分类错误: %q", lines[2])
	}
	if !strings.Contains(lines[3], "inaccessible; skipped") {
		t.Fatalf("读取失败分类错误: %q", lines[3])
	}
}
