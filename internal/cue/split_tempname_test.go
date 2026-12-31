package cue

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTempFileNamesStayWithinSegmentLimit(t *testing.T) {
	dir := t.TempDir()
	long := strings.Repeat("长", 90) // 270 字节，超过单段文件名上限
	dst := filepath.Join(dir, long+".flac")
	for _, fn := range []struct {
		name string
		call func(string) (string, error)
	}{
		{"part", uniquePartTempFile},
		{"backup", uniqueBackupPath},
	} {
		got, err := fn.call(dst)
		if err != nil {
			t.Fatalf("%s 临时名生成失败: %v", fn.name, err)
		}
		base := filepath.Base(got)
		if len(base) > 255 {
			t.Fatalf("%s 临时文件名主体超 255 字节: %d %q", fn.name, len(base), base)
		}
		if !utf8.ValidString(base) || !strings.HasSuffix(base, ".flac") || !strings.HasPrefix(base, ".") {
			t.Fatalf("%s 临时名格式异常: %q", fn.name, base)
		}
	}
}
