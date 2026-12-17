package store

import (
	"testing"
)

// 设置页的命名风格（organize.style）必须通过白名单落盘，否则保存后刷新会回落到「自定义」。
func TestSanitizeConfigPatchKeepsOrganizeStyle(t *testing.T) {
	patch := SanitizeConfigPatch(Obj{"organize": Obj{"style": "  artist_album  "}})
	org, ok := patch["organize"].(Obj)
	if !ok {
		t.Fatalf("organize 未进入补丁：%v", patch)
	}
	if got := org["style"]; got != "artist_album" {
		t.Fatalf("style 应去空格后保留，实际 %v", got)
	}
	if long := SanitizeConfigPatch(Obj{"organize": Obj{"style": string(make([]byte, 200))}}); long["organize"] != nil {
		if _, ok := long["organize"].(Obj)["style"]; ok {
			t.Fatalf("超长 style 不应写入")
		}
	}
}

// 可信反代与网关管理员：既接受数组，也兼容旧版设置页提交的多行字符串。
func TestPatchNetworkAcceptsArrayAndLines(t *testing.T) {
	patch := SanitizeConfigPatch(Obj{
		"trusted_proxies": []interface{}{"127.0.0.1", "10.0.0.0/8"},
		"gateway_admins":  "alice\nbob\n",
	})
	tp, _ := patch["trusted_proxies"].([]interface{})
	if len(tp) != 2 || tp[0] != "127.0.0.1" || tp[1] != "10.0.0.0/8" {
		t.Fatalf("trusted_proxies 数组未保留：%v", patch["trusted_proxies"])
	}
	ga, _ := patch["gateway_admins"].([]interface{})
	if len(ga) != 2 || ga[0] != "alice" || ga[1] != "bob" {
		t.Fatalf("gateway_admins 多行字符串应按行拆开：%v", patch["gateway_admins"])
	}
	patch2 := SanitizeConfigPatch(Obj{"trusted_proxies": "127.0.0.1\nnot-an-ip\n10.0.0.1"})
	tp2, _ := patch2["trusted_proxies"].([]interface{})
	if len(tp2) != 2 {
		t.Fatalf("多行 trusted_proxies 应保留合法项：%v", patch2["trusted_proxies"])
	}
}
