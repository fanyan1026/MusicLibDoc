package store

// 平台清单来自静态目录 providerkeys：这些用例确认配置默认值、配置补丁校验
// 与老配置迁移都跟着同一份平台目录走，没有运行期全局注入。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProviderKeysDriveConfigDefaultsAndPatch(t *testing.T) {
	cfg := defaultConfig()
	p, _ := cfg["providers"].(Obj)
	if len(p) != 5 || p["kuwo"] != true || p["lrclib"] != true {
		t.Fatalf("providers 默认值没跟着平台目录走：%v", p)
	}
	ck, _ := cfg["cookies"].(Obj)
	if strings.Join(CookieKeys(), ",") != "netease,qq" {
		t.Fatalf("CookieKeys() = %v，想要 [netease qq]", CookieKeys())
	}
	if _, ok := ck["qq"]; !ok {
		t.Fatalf("cookies 默认值缺 qq：%v", ck)
	}
	if _, ok := ck["kuwo"]; ok {
		t.Fatalf("kuwo 没有 CookieKey，不该出现在 cookies 默认值：%v", ck)
	}
	if _, ok := ck["lrclib"]; ok {
		t.Fatalf("LRCLIB 没有 CookieKey，不该出现在 cookies 默认值：%v", ck)
	}

	// 配置补丁：只接受平台目录里有的键，平台的开关与 Cookie 都要能存下来。
	out := Obj{}
	patchProvidersCookies(Obj{
		"providers": Obj{"kuwo": false, "lrclib": true, "不存在": true},
		"cookies":   Obj{"qq": "  cookie-value  ", "lrclib": "不该写入"},
	}, out)
	po, _ := out["providers"].(Obj)
	if _, ok := po["不存在"]; ok {
		t.Fatalf("未注册的平台键必须被丢弃：%v", po)
	}
	if v, ok := po["kuwo"]; !ok || v != false {
		t.Fatalf("kuwo 开关应能存下来且为 false：%v", po)
	}
	co, _ := out["cookies"].(Obj)
	if co["qq"] != "cookie-value" {
		t.Fatalf("qq 的 Cookie 应去掉首尾空格后写入：%v", co)
	}
	if _, ok := co["lrclib"]; ok {
		t.Fatalf("LRCLIB 没有 Cookie 键，不该接受 Cookie 写入：%v", co)
	}

	// clear 只对平台目录里的 Cookie 键生效。
	out2 := Obj{}
	patchProvidersCookies(Obj{"cookies": Obj{"clear": []interface{}{"qq", "lrclib"}}}, out2)
	c2, _ := out2["cookies"].(Obj)
	if c2["qq"] != "" {
		t.Fatalf("clear 应把 qq 写成空串：%v", c2)
	}
	if _, ok := c2["lrclib"]; ok {
		t.Fatalf("clear 不该碰 LRCLIB：%v", c2)
	}
}

func TestLegacyConfigMissingOptInProviderKeysDefaultsFalse(t *testing.T) {
	for name, cfg := range map[string]string{
		"missing":        `{"username":"alice","providers":{"netease":true,"qq":true}}`,
		"null providers": `{"username":"alice","providers":null}`,
		"no providers":   `{"username":"alice"}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("TRIM_PKGVAR", dir)
			InitPathsForTest()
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
