package store

import (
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
