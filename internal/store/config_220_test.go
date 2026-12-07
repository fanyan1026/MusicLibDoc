package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestSanitizeConfigPatchDropsAutoScrapeRuntimeState(t *testing.T) {
	patch := SanitizeConfigPatch(core.Obj{
		"auto_scrape": core.Obj{
			"enabled":          true,
			"interval_minutes": float64(60),
			"last_run":         "2026-11-29T00:00:00Z",
			"last_status":      "ok",
			"last_summary":     core.Obj{"total": float64(1)},
		},
	})
	auto, ok := patch["auto_scrape"].(core.Obj)
	if !ok {
		t.Fatalf("auto_scrape 补丁丢失：%v", patch["auto_scrape"])
	}
	for _, k := range []string{"last_run", "last_status", "last_summary"} {
		if _, exists := auto[k]; exists {
			t.Fatalf("客户端不应能写自动刮削运行状态 %s", k)
		}
	}
	if auto["enabled"] != true || auto["interval_minutes"] != 60 {
		t.Fatalf("正常自动刮削设置被误删：%v", auto)
	}
}

func TestConfigPatchPreservesOmittedFields(t *testing.T) {
	base := defaultConfig()
	auto := base["auto_scrape"].(core.Obj)
	auto["interval_minutes"], auto["max_batch"] = 120, 500
	notify := base["notify"].(core.Obj)
	notify["email_port"] = 2525
	patch := SanitizeConfigPatch(core.Obj{
		"auto_scrape": core.Obj{"enabled": false},
		"notify":      core.Obj{"on_error": true},
	})
	got := MergeObj(base, patch)
	gotAuto := got["auto_scrape"].(core.Obj)
	if gotAuto["interval_minutes"] != 120 || gotAuto["max_batch"] != 500 {
		t.Fatalf("部分补丁重置了自动刮削缺省字段：%v", gotAuto)
	}
	if gotNotify := got["notify"].(core.Obj); gotNotify["email_port"] != 2525 {
		t.Fatalf("部分通知补丁重置了 SMTP 端口：%v", gotNotify["email_port"])
	}
}

func TestAtomicWriteRenameFailureRemovesTemp(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "child"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := AtomicWriteMode(target, "data", 0o644); err == nil {
		t.Fatal("文件重命名到非空目录应失败")
	}
	left, err := filepath.Glob(target + ".*.tmp")
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("重命名失败后遗留临时文件：%v", left)
	}
}
