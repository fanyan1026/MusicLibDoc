package store

// 设置页「扫描节流」只接受三个合法档位：写错的值不能被静默存下来，
// 否则下次扫描可能因为空串/拼错退回全速，用户以为设置没生效。
import (
	"testing"
)

func TestSanitizeConfigPatchKeepsScanPace(t *testing.T) {
	for _, want := range []string{"full", "balanced", "gentle", "Gentle", " balanced "} {
		patch := SanitizeConfigPatch(Obj{"scan_pace": want, "tag_write": true})
		got, ok := patch["scan_pace"]
		if !ok {
			t.Fatalf("scan_pace=%q 被白名单丢弃：%v", want, patch)
		}
		if s := got.(string); s != "full" && s != "balanced" && s != "gentle" {
			t.Fatalf("scan_pace 落盘值应已规范化，实际 %q", s)
		}
	}
	for _, bad := range []string{"", "fast", "slow", "0"} {
		patch := SanitizeConfigPatch(Obj{"scan_pace": bad})
		if _, ok := patch["scan_pace"]; ok {
			t.Fatalf("非法档位 %q 不应写入配置：%v", bad, patch)
		}
	}
}

func TestDefaultConfigHasScanPace(t *testing.T) {
	if got, _ := defaultConfig()["scan_pace"].(string); got != "balanced" {
		t.Fatalf("默认档位应为 balanced，实际 %q", got)
	}
}
