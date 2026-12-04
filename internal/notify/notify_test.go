package notify

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestNotifyGate(t *testing.T) {
	cases := []struct {
		name   string
		n      core.Obj
		status string
		kind   string
		sum    core.Obj
		want   bool
	}{
		{"dry-run 不发", core.Obj{"on_download": true}, "done", "download", core.Obj{"dry_run": true, "downloaded": 1}, false},
		{"下载无结果不发", core.Obj{"on_download": true}, "done", "download", core.Obj{}, false},
		{"下载有结果发", core.Obj{"on_download": true}, "done", "download", core.Obj{"downloaded": 1}, true},
		{"下载开关关不发", core.Obj{}, "done", "download", core.Obj{"downloaded": 1}, false},
		{"出错勾选要发", core.Obj{"on_error": true}, "error", "download", core.Obj{"error": "boom"}, true},
		{"出错没勾不发", core.Obj{}, "error", "download", core.Obj{}, false},
		{"自动开关关不发", core.Obj{}, "done", "auto", core.Obj{"fixed": 1}, false},
		{"专辑匹配成功算结果", core.Obj{"on_auto": true}, "done", "auto", core.Obj{"album_resolved": 1}, true},
	}
	for _, c := range cases {
		if got := NotifyGate(c.n, c.status, c.kind, c.sum); got != c.want {
			t.Errorf("%s: NotifyGate=%v，应为 %v", c.name, got, c.want)
		}
	}
}

func TestHeaderSafeAndMailAddress(t *testing.T) {
	if got := HeaderSafe("a\r\nBcc: x@y.com"); got != "a  Bcc: x@y.com" {
		t.Fatalf("HeaderSafe=%q", got)
	}
	if got := MailAddress("乐库医生 <mail@example.com>"); got != "mail@example.com" {
		t.Fatalf("MailAddress=%q", got)
	}
	if got := MailAddress("  plain@example.com  "); got != "plain@example.com" {
		t.Fatalf("MailAddress 裸地址=%q", got)
	}
}

func TestSplitNotifyList(t *testing.T) {
	got := SplitNotifyList("a@x.com, b@x.com; c@x.com\n d@x.com  ")
	if len(got) != 4 || got[0] != "a@x.com" || got[3] != "d@x.com" {
		t.Fatalf("SplitNotifyList=%v", got)
	}
	if got := SplitNotifyList("  "); len(got) != 0 {
		t.Fatalf("空白输入应返回空：%v", got)
	}
}

func TestValidatedWecomURL(t *testing.T) {
	good := "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc"
	if _, err := ValidatedWecomURL(good); err != nil {
		t.Fatalf("官方地址应通过：%v", err)
	}
	bad := []string{
		"http://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc",
		"https://evil.example.com/cgi-bin/webhook/send?key=abc",
		"https://qyapi.weixin.qq.com:8443/cgi-bin/webhook/send?key=abc",
		"https://user:pass@qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc",
		"https://qyapi.weixin.qq.com/cgi-bin/webhook/send",
		"https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc#frag",
	}
	for _, raw := range bad {
		if _, err := ValidatedWecomURL(raw); err == nil {
			t.Errorf("危险地址应拒绝：%s", raw)
		}
	}
}

func TestParseWecomResponse(t *testing.T) {
	if err := ParseWecomResponse([]byte(`{"errcode":0,"errmsg":"ok"}`)); err != nil {
		t.Fatalf("errcode=0 应成功：%v", err)
	}
	if err := ParseWecomResponse([]byte(`{"errcode":93000,"errmsg":"invalid webhook url"}`)); err == nil ||
		!strings.Contains(err.Error(), "93000") {
		t.Fatalf("非 0 errcode 应报错：%v", err)
	}
	if err := ParseWecomResponse([]byte(`not json`)); err == nil {
		t.Fatal("无效 JSON 应报错")
	}
	if err := ParseWecomResponse([]byte(`{"errmsg":"ok"}`)); err == nil {
		t.Fatal("缺少 errcode 应报错")
	}
}

func TestSanitizeWecomError(t *testing.T) {
	u, _ := url.Parse("https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=secret-key")
	err := errors.New("post failed: key=secret-key and user:pass")
	got := SanitizeWecomError(err, u)
	if strings.Contains(got.Error(), "secret-key") {
		t.Fatalf("错误信息泄露 key：%s", got)
	}
	if !strings.Contains(got.Error(), "***") {
		t.Fatalf("应替换为 ***：%s", got)
	}
	if got := SanitizeWecomError(nil, u); got != nil {
		t.Fatal("nil 错误应返回 nil")
	}
}

func TestRandomHex(t *testing.T) {
	s := RandomHex(8)
	if len(s) != 16 {
		t.Fatalf("RandomHex(8) 长度=%d", len(s))
	}
	for _, r := range s {
		if !strings.ContainsRune("0123456789abcdef", r) {
			t.Fatalf("非十六进制字符：%q", r)
		}
	}
	if RandomHex(8) == s {
		t.Fatal("两次随机值不应相同")
	}
}
