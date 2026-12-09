package httpapi

import "testing"

// 第二十六份复审 minor：统一审计不能只覆盖 POST，后续新增 PUT/DELETE/PATCH
// 写接口也应自动留痕；GET/HEAD/OPTIONS 仍视为读操作。
func TestAuditWriteMethod(t *testing.T) {
	cases := map[string]bool{
		"GET":     false,
		"HEAD":    false,
		"OPTIONS": false,
		"POST":    true,
		"PUT":     true,
		"DELETE":  true,
		"PATCH":   true,
	}
	for method, want := range cases {
		if got := auditWriteMethod(method); got != want {
			t.Fatalf("auditWriteMethod(%q)=%v，期望 %v", method, got, want)
		}
	}
}
