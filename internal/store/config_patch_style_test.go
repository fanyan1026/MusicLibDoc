package store

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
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

// 代理是只写字段：GET 不再回传，保存时留空不能覆盖旧值，只有显式新值或 proxy_clear 才改动。
func TestPatchNetworkProxyWriteOnly(t *testing.T) {
	keep := SanitizeConfigPatch(Obj{"net": Obj{"prefer_ipv4": true, "proxy": "   "}})
	n1, _ := keep["net"].(Obj)
	if _, has := n1["proxy"]; has {
		t.Fatalf("空代理不应写入补丁（应保留旧值）：%#v", n1)
	}
	set := SanitizeConfigPatch(Obj{"net": Obj{"proxy": " http://user:pass@host:3128 "}})
	n2, _ := set["net"].(Obj)
	if core.Str(n2["proxy"]) != "http://user:pass@host:3128" {
		t.Fatalf("新代理应去空格后写入：%#v", n2)
	}
	clear := SanitizeConfigPatch(Obj{"net": Obj{"proxy_clear": true}})
	n3, _ := clear["net"].(Obj)
	if v, ok := n3["proxy"]; !ok || core.Str(v) != "" {
		t.Fatalf("proxy_clear 应显式写入空串清除代理：%#v", n3)
	}

	// 实际合并语义：只改 prefer_ipv4 后旧代理必须保留；proxy_clear 才真正清空。
	base := Obj{"net": Obj{"proxy": "http://user:pass@old:3128", "prefer_ipv4": true}}
	merged := MergeObj(base, keep)
	mNet, _ := merged["net"].(Obj)
	if core.Str(mNet["proxy"]) != "http://user:pass@old:3128" || mNet["prefer_ipv4"] != true {
		t.Fatalf("留空保存后旧代理应保留：%#v", mNet)
	}
	cleared := MergeObj(base, clear)
	cNet, _ := cleared["net"].(Obj)
	if core.Str(cNet["proxy"]) != "" {
		t.Fatalf("proxy_clear 合并后应清空代理：%#v", cNet)
	}
}
