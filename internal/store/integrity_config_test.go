package store

import (
	"testing"
)

// 完整性校验开关与 ffmpeg 路径必须能保存：用户关掉解码校验或改路径后，
// 不能被默认值盖回去。
func TestSanitizeKeepsIntegrityConfig(t *testing.T) {
	out := SanitizeConfigPatch(Obj{"organize": Obj{
		"verify_integrity": false,
		"ffmpeg_path":      "  /usr/trim/bin/ffmpeg  ",
	}})
	org, ok := out["organize"].(Obj)
	if !ok {
		t.Fatal("organize 未进入规范化配置")
	}
	if v, ok := org["verify_integrity"].(bool); !ok || v {
		t.Fatalf("verify_integrity 应为 false，实际 %#v", org["verify_integrity"])
	}
	if got := org["ffmpeg_path"]; got != "/usr/trim/bin/ffmpeg" {
		t.Fatalf("ffmpeg_path 应去掉首尾空格，实际 %#v", got)
	}
}
