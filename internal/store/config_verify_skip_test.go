package store

import (
	"testing"
)

// 第二十五份审计 major 1：设置页的「核对时跳过纯音乐」必须真的能存下来。
// 前端一直有提交 verify_skip_instrumental，后端布尔白名单漏了它，导致
// 用户关闭后仍是默认 true，核对继续跳过纯音乐。
func TestVerifySkipInstrumentalRoundTrip(t *testing.T) {
	setupConfigDir(t)

	// 默认应为 true：老配置没有该键时，读取方也按 true 处理。
	if got, ok := LoadConfig()["verify_skip_instrumental"].(bool); !ok || !got {
		t.Fatalf("默认 verify_skip_instrumental 应为 true，实际 %v", LoadConfig()["verify_skip_instrumental"])
	}

	patch := SanitizeConfigPatch(Obj{"verify_skip_instrumental": false})
	if _, ok := patch["verify_skip_instrumental"]; !ok {
		t.Fatalf("verify_skip_instrumental 被白名单丢弃：%v", patch)
	}
	if err := UpdateConfig(func(cfg Obj) error {
		MergeObj(cfg, patch)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := LoadConfig()["verify_skip_instrumental"]; got != false {
		t.Fatalf("保存后应读到 false，实际 %v", got)
	}

	// 再保存一次其它设置，不能被默认值冲回 true。
	patch = SanitizeConfigPatch(Obj{"tag_write": true})
	if err := UpdateConfig(func(cfg Obj) error {
		MergeObj(cfg, patch)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := LoadConfig()["verify_skip_instrumental"]; got != false {
		t.Fatalf("保存其它设置后 verify_skip_instrumental 被覆盖：%v", got)
	}
	if got, ok := LoadConfig()["tag_write"].(bool); !ok || !got {
		t.Fatalf("tag_write 应写入 true，实际 %v", LoadConfig()["tag_write"])
	}
}
