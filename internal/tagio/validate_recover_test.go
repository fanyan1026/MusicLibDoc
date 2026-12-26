package tagio

// 第三方标签库遇到畸形容器可能 panic，Validate 必须翻译成普通错误。

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidateMalformedFLACDoesNotPanic(t *testing.T) {
	p := filepath.Join(t.TempDir(), "broken.flac")
	// 只有 fLaC 标识与一个空元数据块，缺少 STREAMINFO；第三方解析器可能除零。
	if err := os.WriteFile(p, []byte("fLaC\x81\x00\x00\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Validate(p); err == nil {
		t.Fatal("畸形 FLAC 应返回校验错误")
	}
}
