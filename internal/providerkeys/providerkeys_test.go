package providerkeys

import (
	"reflect"
	"testing"
)

func TestStaticDirectoryOrderAndCopies(t *testing.T) {
	if got, want := Names(), []string{"netease", "qq", "kuwo", "kugou", "lrclib"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Names=%v，期望 %v", got, want)
	}
	if got, want := CookieKeys(), []string{"netease", "qq"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("CookieKeys=%v，期望 %v", got, want)
	}
	if got, want := OptInKeys(), []string{"kuwo", "kugou"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("OptInKeys=%v，期望 %v", got, want)
	}
	names := Names()
	names[0] = "changed"
	if Names()[0] != "netease" {
		t.Fatal("Names 应返回副本，不能改到内部平台表")
	}
	cookies := CookieKeys()
	cookies[0] = "changed"
	if CookieKeys()[0] != "netease" {
		t.Fatal("CookieKeys 应返回副本")
	}
	optins := OptInKeys()
	optins[0] = "changed"
	if OptInKeys()[0] != "kuwo" {
		t.Fatal("OptInKeys 应返回副本")
	}
}
