package store

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// 设置页的「扫描并发」必须真的能存下来：前端会提交 scan_workers，
// 后端白名单漏掉这个字段时，POST /api/config 返回成功但值被丢弃，
// 重开页面又显示默认 4。
func TestSanitizeConfigPatchKeepsScanWorkers(t *testing.T) {
	for _, want := range []int{0, 1, 4, 8} {
		patch := SanitizeConfigPatch(Obj{"scan_workers": want, "tag_write": true})
		got, ok := patch["scan_workers"]
		if !ok {
			t.Fatalf("scan_workers=%d 被白名单丢弃：%v", want, patch)
		}
		if n := core.NumOr(got, -1); int(n) != want {
			t.Fatalf("scan_workers 应为 %d，实际 %v", want, got)
		}
	}
	for _, bad := range []int{-1, 9, 99} {
		patch := SanitizeConfigPatch(Obj{"scan_workers": bad})
		if _, ok := patch["scan_workers"]; ok {
			t.Fatalf("越界值 %d 不应写入配置：%v", bad, patch)
		}
	}
}

func TestSaveConfigPatchPersistsScanWorkers(t *testing.T) {
	setupConfigDir(t)

	// 模拟设置页一次完整保存：后端 SanitizeConfigPatch → UpdateConfig 合并落盘。
	patch := SanitizeConfigPatch(Obj{
		"scan_workers": 8,
		"skip_hidden":  true,
		"tag_write":    true,
	})
	if err := UpdateConfig(func(cfg Obj) error {
		MergeObj(cfg, patch)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := core.NumOr(LoadConfig()["scan_workers"], 0); got != 8 {
		t.Fatalf("保存后应立即读到 scan_workers=8，实际 %v", got)
	}

	// 再保存一次无关设置，不能把并发数冲回默认。
	patch = SanitizeConfigPatch(Obj{"tag_write": false})
	if err := UpdateConfig(func(cfg Obj) error {
		MergeObj(cfg, patch)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := core.NumOr(LoadConfig()["scan_workers"], 0); got != 8 {
		t.Fatalf("保存其它设置后 scan_workers 被覆盖：%v", got)
	}
}
