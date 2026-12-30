package store

import "testing"

// 非空但全部非法的分类/地区表不能把旧配置清空；真正保存空表仍可清空。
func TestConfigPatchAllInvalidKeepsOldTables(t *testing.T) {
	cfg := defaultConfig()
	org := cfg["organize"].(Obj)
	reg := org["regions"].(Obj)
	reg["map"] = Obj{"CN": "华语"}
	reg["dirs"] = Obj{"华语": "中文"}

	patch := SanitizeConfigPatch(Obj{"organize": Obj{
		"categories": []interface{}{
			Obj{"dir": "../越界"},
			Obj{"dir": "a/b"},
		},
		"regions": Obj{
			"map":  Obj{"C/1": "华语"},
			"dirs": Obj{"华语": "a/b"},
		},
	}})
	got := MergeObj(cfg, patch)
	gotOrg := got["organize"].(Obj)
	if cats, ok := gotOrg["categories"].([]interface{}); !ok || len(cats) == 0 {
		t.Fatalf("全部非法的 categories 不应清空旧分类：%#v", gotOrg["categories"])
	}
	gotReg := gotOrg["regions"].(Obj)
	if m := gotReg["map"].(Obj); m["CN"] != "华语" {
		t.Fatalf("全部非法的 map 不应清空旧映射：%#v", m)
	}
	if d := gotReg["dirs"].(Obj); d["华语"] != "中文" {
		t.Fatalf("全部非法的 dirs 不应清空旧目录映射：%#v", d)
	}

	clear := SanitizeConfigPatch(Obj{"organize": Obj{"regions": Obj{"map": Obj{}, "map_explicit": true}}})
	cleared := MergeObj(cfg, clear)
	clearedMap := cleared["organize"].(Obj)["regions"].(Obj)["map"].(Obj)
	if len(clearedMap) != 0 {
		t.Fatalf("用户主动保存空 map 应允许清空：%#v", clearedMap)
	}
}

// 被截断/残缺的哈希字符串必须 fail-closed，不能落到明文比较分支。
func TestVerifyPasswordTruncatedHashFailsClosed(t *testing.T) {
	for _, stored := range []string{
		"pbkdf2-hmac-sha256$600000$abcd",
		"pbkdf2-hmac-sha256$",
		"iter-sha256$120000$abcd",
		"pbkdf2-sha256$broken",
	} {
		if verifyPassword(stored, stored) {
			t.Fatalf("残缺哈希值不应按明文匹配通过：%q", stored)
		}
	}
	if !verifyPassword("legacy-plain", "legacy-plain") {
		t.Fatal("真正的老明文密码仍应允许登录")
	}
	if !verifyPassword(hashPassword("s3cret"), "s3cret") {
		t.Fatalf("正常 PBKDF2 哈希应校验通过")
	}
}
