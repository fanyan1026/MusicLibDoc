package store

// 平台清单是注入进来的，不是写死的：这条用例模拟「以后加一个酷我」，确认配置
// 默认值与配置补丁都会自动跟着走 —— 否则加平台时又会漏掉一处硬编码。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProviderKeysDriveConfigDefaultsAndPatch(t *testing.T) {
	// 事后恢复成当前三个平台，避免影响同包其它用例。
	defer SetProviderKeys([]string{"lrclib", "netease", "qq"}, []string{"netease", "qq"})
	SetProviderKeys([]string{"lrclib", "netease", "qq", "kuwo"}, []string{"netease", "qq", "kuwo"})

	cfg := defaultConfig()
	p, _ := cfg["providers"].(Obj)
	if len(p) != 4 || p["kuwo"] != true {
		t.Fatalf("providers 默认值没跟着注册表走：%v", p)
	}
	ck, _ := cfg["cookies"].(Obj)
	if _, ok := ck["kuwo"]; !ok {
		t.Fatalf("cookies 默认值缺 kuwo：%v", ck)
	}
	if _, ok := ck["lrclib"]; ok {
		t.Fatalf("LRCLIB 没有 CookieKey，不该出现在 cookies 默认值：%v", ck)
	}

	// 配置补丁：只接受注册表里有的键，新平台的开关与 Cookie 都要能存下来。
	out := Obj{}
	patchProvidersCookies(Obj{
		"providers": Obj{"kuwo": false, "lrclib": true, "不存在": true},
		"cookies":   Obj{"kuwo": "  cookie-value  ", "lrclib": "不该写入"},
	}, out)
	po, _ := out["providers"].(Obj)
	if _, ok := po["不存在"]; ok {
		t.Fatalf("未注册的平台键必须被丢弃：%v", po)
	}
	if v, ok := po["kuwo"]; !ok || v != false {
		t.Fatalf("kuwo 开关应能存下来且为 false：%v", po)
	}
	co, _ := out["cookies"].(Obj)
	if co["kuwo"] != "cookie-value" {
		t.Fatalf("kuwo 的 Cookie 应去掉首尾空格后写入：%v", co)
	}
	if _, ok := co["lrclib"]; ok {
		t.Fatalf("LRCLIB 没有 Cookie 键，不该接受 Cookie 写入：%v", co)
	}

	// clear 只对注册表里的 Cookie 键生效。
	out2 := Obj{}
	patchProvidersCookies(Obj{"cookies": Obj{"clear": []interface{}{"kuwo", "lrclib"}}}, out2)
	c2, _ := out2["cookies"].(Obj)
	if c2["kuwo"] != "" {
		t.Fatalf("clear 应把 kuwo 写成空串：%v", c2)
	}
	if _, ok := c2["lrclib"]; ok {
		t.Fatalf("clear 不该碰 LRCLIB：%v", c2)
	}
}

func TestLegacyConfigMissingOptInProviderKeysDefaultsFalse(t *testing.T) {
	defer SetProviderKeys([]string{"lrclib", "netease", "qq"}, []string{"netease", "qq"})
	for name, cfg := range map[string]string{
		"missing":        `{"username":"alice","providers":{"netease":true,"qq":true}}`,
		"null providers": `{"username":"alice","providers":null}`,
		"no providers":   `{"username":"alice"}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("TRIM_PKGVAR", dir)
			InitPathsForTest()
			SetProviderKeys([]string{"lrclib", "netease", "qq", "kuwo", "kugou"}, []string{"netease", "qq"}, "kuwo", "kugou")
			if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(cfg), 0o600); err != nil {
				t.Fatal(err)
			}
			out := LoadConfig()
			p, ok := out["providers"].(Obj)
			if !ok {
				t.Fatalf("providers 段丢失：%v", out["providers"])
			}
			if p["kuwo"] != false || p["kugou"] != false {
				t.Fatalf("老配置缺键时酷我/酷狗必须关闭：%v", p)
			}
			if p["netease"] != true {
				t.Fatalf("显式开启的老平台不应受影响：%v", p)
			}
		})
	}
}

func TestSetProviderKeysEmptyCookieListKeepsExisting(t *testing.T) {
	defer SetProviderKeys([]string{"lrclib", "netease", "qq"}, []string{"netease", "qq"}, "kuwo", "kugou")
	SetProviderKeys([]string{"lrclib", "netease", "qq"}, []string{"netease", "qq"})
	SetProviderKeys([]string{"lrclib", "netease", "qq", "kuwo"}, nil)
	got := strings.Join(CookieKeys(), ",")
	if got != "netease,qq" {
		t.Fatalf("空 withCookie 不应清空 Cookie 平台列表，得到 %q", got)
	}
}
