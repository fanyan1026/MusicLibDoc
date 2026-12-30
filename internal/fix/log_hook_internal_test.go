package fix

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 未注入回调时回退到包级日志出口，保持现有装配方式不变。
func TestFileSigFallsBackToPackageLogf(t *testing.T) {
	old := logf
	t.Cleanup(func() { logf = old })
	var got []string
	logf = func(level, msg string) { got = append(got, level+":"+msg) }
	p := filepath.Join(t.TempDir(), "huge.lrc")
	if err := os.WriteFile(p, make([]byte, (8<<20)+1), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = FileSig(p)
	if len(got) != 1 || !strings.Contains(got[0], "read limit") {
		t.Fatalf("未注入回调时应回退包级日志出口，实际 %v", got)
	}
}
