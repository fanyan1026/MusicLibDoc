package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMutatingAPIRejectsGET(t *testing.T) {
	h := handler()
	for _, path := range []string{"/api/scan", "/api/lrc/save", "/api/track/flag", "/api/notify/test"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("GET %s = %d, want 405", path, rec.Code)
		}
	}
	// POST 仍然正常进入鉴权（未登录时返回 401，而不是 405）。
	req := httptest.NewRequest(http.MethodPost, "/api/scan", strings.NewReader("{}"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("POST /api/scan = %d, want 401 before login", rec.Code)
	}
}

func TestClientIPIgnoresSpoofedForwardedFor(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader("{}"))
	// 局域网直连客户端不属于可信代理，伪造的 XFF 必须被忽略。
	r.RemoteAddr = "192.168.1.20:54321"
	r.Header.Set("X-Forwarded-For", "1.2.3.4")
	if got := clientIP(r); got != "192.168.1.20" {
		t.Fatalf("局域网直连不应采信 XFF，得到 %q", got)
	}
	// 本机反代仍可代传真实客户端地址。
	r.RemoteAddr = "127.0.0.1:54321"
	if got := clientIP(r); got != "1.2.3.4" {
		t.Fatalf("本机反代的 XFF 应被采信，得到 %q", got)
	}
}

func TestNotifyAddressAndHeaderSanitizing(t *testing.T) {
	if got := mailAddress("乐库医生 <sender@example.com>"); got != "sender@example.com" {
		t.Fatalf("mailAddress display name = %q", got)
	}
	if got := headerSafe("a\r\nBcc: evil@example.com"); strings.ContainsAny(got, "\r\n") {
		t.Fatalf("header was not sanitized: %q", got)
	}
}

func TestNotifyTestSelectsOneChannel(t *testing.T) {
	cfg := Obj{"notify": Obj{}}
	out := sendNotifyTest(cfg, "email")
	if _, ok := out["wecom"]; ok {
		t.Fatalf("email-only test returned wecom result: %#v", out)
	}
	if !strings.Contains(str(out["email"]), "未配置") {
		t.Fatalf("empty email config should report missing fields, got %#v", out)
	}

	out = sendNotifyTest(cfg, "wecom")
	if _, ok := out["email"]; ok {
		t.Fatalf("wecom-only test returned email result: %#v", out)
	}
	if !strings.Contains(str(out["wecom"]), "未配置") {
		t.Fatalf("empty wecom config should report missing webhook, got %#v", out)
	}

	// 明确指定通道时不受启用开关影响，方便先测再启用。
	cfg = Obj{"notify": Obj{"email_enabled": false, "wecom_enabled": false}}
	out = sendNotifyTest(cfg, "wecom")
	if str(out["wecom"]) == "未启用" {
		t.Fatalf("explicit channel test should ignore the enabled switch: %#v", out)
	}
}

func TestConfigForClientHidesMailPassword(t *testing.T) {
	cfg := Obj{"notify": Obj{"email_user": "a@b.c", "email_pass": "secret"}}
	out := configForClient(cfg)
	n, _ := out["notify"].(Obj)
	if str(n["email_pass"]) != "" || n["email_pass_set"] != true {
		t.Fatalf("email_pass should be hidden with a set marker, got %#v", n)
	}
	if str(n["email_user"]) != "a@b.c" {
		t.Fatalf("non-secret field changed: %#v", n)
	}
	if str(cfg["notify"].(Obj)["email_pass"]) != "secret" {
		t.Fatalf("source config was mutated")
	}
}
