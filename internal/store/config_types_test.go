package store

import (
	"reflect"
	"testing"
)

func TestConfigFromObjMapsTypedSnapshotAndPreservesRaw(t *testing.T) {
	raw := defaultConfig()
	raw["username"] = "alice"
	raw["music_dirs"] = []interface{}{"/music/a", "/music/b"}
	raw["access_token_hash"] = "hash"
	raw["must_change_password"] = true
	raw["cover_cache_max_mb"] = float64(512)
	raw["organize"].(Obj)["delete_source"] = true
	raw["organize"].(Obj)["regions"].(Obj)["skip"] = []interface{}{"某人"}
	raw["notify"].(Obj)["email_port"] = float64(2525)
	raw["notify"].(Obj)["email_tls"] = false
	raw["auto_scrape"].(Obj)["last_summary_parts"] = []interface{}{"a", float64(2)}
	raw["custom_unknown"] = Obj{"keep": true}

	cfg := ConfigFromObj(raw)
	if cfg.Username != "alice" || len(cfg.MusicDirs) != 2 || cfg.MusicDirs[1] != "/music/b" {
		t.Fatalf("顶层字段解析错误：%+v", cfg)
	}
	if cfg.AccessTokenHash != "hash" || !cfg.MustChangePassword || cfg.CoverCacheMaxMB != 512 {
		t.Fatalf("标量字段解析错误：%+v", cfg)
	}
	if !cfg.Organize.DeleteSource || !cfg.Organize.Regions.Enabled {
		t.Fatalf("整理/地区字段解析错误：%+v", cfg.Organize)
	}
	if got := cfg.Organize.Regions.Skip; len(got) != 1 || got[0] != "某人" {
		t.Fatalf("地区跳过名单解析错误：%v", got)
	}
	if cfg.Notify.EmailPort != 2525 || cfg.Notify.EmailTLS {
		t.Fatalf("通知字段解析错误：%+v", cfg.Notify)
	}
	if got := cfg.AutoScrape.LastSummaryParts; len(got) != 2 {
		t.Fatalf("last_summary_parts 解析错误：%v", got)
	}
	got := cfg.RawView()
	if !reflect.DeepEqual(got, raw) {
		t.Fatalf("响应视图应与原始配置一致（包含未知键）")
	}
	got["custom_unknown"] = "changed"
	if cfg.RawView()["custom_unknown"] == "changed" {
		t.Fatalf("顶层视图修改不应污染快照")
	}
}

func TestLoadConfigSnapshotFollowsCacheLifecycle(t *testing.T) {
	setupConfigDir(t)
	if err := SaveConfig(Obj{"username": "first", "scan_workers": 2}); err != nil {
		t.Fatal(err)
	}
	first := LoadConfigSnapshot()
	if first.Username != "first" || first.ScanWorkers != 2 {
		t.Fatalf("首次读取类型化快照错误：%+v", first)
	}
	if err := SaveConfig(Obj{"username": "second"}); err != nil {
		t.Fatal(err)
	}
	second := LoadConfigSnapshot()
	if second.Username != "second" || second.ScanWorkers != 0 {
		t.Fatalf("保存后类型化快照未刷新：%+v", second)
	}
	if first == second {
		t.Fatal("保存后应生成新的类型化快照")
	}
}
