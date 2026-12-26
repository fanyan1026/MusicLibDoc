package store

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSanitizeConfigPatchDropsAutoScrapeRuntimeState(t *testing.T) {
	patch := SanitizeConfigPatch(map[string]any{
		"auto_scrape": map[string]any{
			"enabled":      true,
			"max_batch":    float64(200),
			"last_run":     "2026-11-29T00:00:00Z",
			"last_status":  "ok",
			"last_summary": map[string]any{"total": float64(1)},
		},
	})
	auto, ok := patch["auto_scrape"].(map[string]any)
	if !ok {
		t.Fatalf("auto_scrape 补丁丢失：%v", patch["auto_scrape"])
	}
	for _, k := range []string{"last_run", "last_status", "last_summary"} {
		if _, exists := auto[k]; exists {
			t.Fatalf("客户端不应能写自动刮削运行状态 %s", k)
		}
	}
	if auto["enabled"] != true || auto["max_batch"] != 200 {
		t.Fatalf("正常自动刮削设置被误删：%v", auto)
	}
}

func TestMergeObjTypeMismatchKeepsOriginal(t *testing.T) {
	base := Obj{
		"scan_workers": 4,
		"tag_write":    true,
		"music_dirs":   []interface{}{"/music"},
		"nested":       Obj{"keep": "old", "num": 12},
	}
	patch := Obj{
		"scan_workers": "8",
		"tag_write":    float64(1),
		"music_dirs":   "/music",
		"nested":       Obj{"keep": false, "num": "99", "added": "ok"},
	}
	got := MergeObj(base, patch)
	if got["scan_workers"] != 4 {
		t.Fatalf("数字键不应被字符串覆盖：%v", got["scan_workers"])
	}
	if got["tag_write"] != true {
		t.Fatalf("布尔键不应被数字覆盖：%v", got["tag_write"])
	}
	if dirs, ok := got["music_dirs"].([]interface{}); !ok || len(dirs) != 1 {
		t.Fatalf("数组键不应被字符串覆盖：%#v", got["music_dirs"])
	}
	nested := got["nested"].(Obj)
	if nested["keep"] != "old" || nested["num"] != 12 {
		t.Fatalf("嵌套对象里类型不符的字段也应保留原值：%#v", nested)
	}
	if nested["added"] != "ok" {
		t.Fatalf("类型相符的新增字段应正常合并：%#v", nested)
	}
	// 同类型补丁仍要生效，不能因为防类型错配把正常更新堵住。
	got = MergeObj(got, Obj{"scan_workers": 8, "nested": Obj{"num": 13}})
	if got["scan_workers"] != 8 || got["nested"].(Obj)["num"] != 13 {
		t.Fatalf("同类型补丁应生效：%#v", got)
	}
}

func TestConfigPatchPreservesOmittedFields(t *testing.T) {
	base := defaultConfig()
	auto := base["auto_scrape"].(map[string]any)
	auto["max_batch"] = 500
	notify := base["notify"].(map[string]any)
	notify["email_port"] = 2525
	patch := SanitizeConfigPatch(map[string]any{
		"auto_scrape": map[string]any{"enabled": false},
		"notify":      map[string]any{"on_error": true},
	})
	got := MergeObj(base, patch)
	gotAuto := got["auto_scrape"].(map[string]any)
	if gotAuto["max_batch"] != 500 {
		t.Fatalf("部分补丁重置了自动刮削缺省字段：%v", gotAuto)
	}
	if gotNotify := got["notify"].(map[string]any); gotNotify["email_port"] != 2525 {
		t.Fatalf("部分通知补丁重置了 SMTP 端口：%v", gotNotify["email_port"])
	}
}

func TestAtomicWriteModeConcurrentWritesStayWhole(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "config.json")
	payloads := make([]string, 4)
	for i := range payloads {
		payloads[i] = strings.Repeat(string(rune('A'+i)), 32*1024)
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := AtomicWriteMode(target, payloads[i%len(payloads)], 0o600); err != nil {
				t.Errorf("并发原子写失败：%v", err)
			}
		}(i)
	}
	wg.Wait()
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	whole := false
	for _, p := range payloads {
		if string(got) == p {
			whole = true
		}
	}
	if !whole {
		t.Fatalf("并发写后文件必须是某一份完整内容，实际长度 %d（疑似互相截断）", len(got))
	}
	left, _ := filepath.Glob(filepath.Join(dir, "."+filepath.Base(target)+".mldtmp-*"))
	if len(left) != 0 {
		t.Fatalf("并发写后不应遗留临时文件：%v", left)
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
	left, err := filepath.Glob(filepath.Join(dir, "."+filepath.Base(target)+".mldtmp-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("重命名失败后遗留临时文件：%v", left)
	}
}
