package notify

import (
	"errors"
	"net/smtp"
	"net/url"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestSendNotifyTestReturnsCodes(t *testing.T) {
	out := SendNotifyTest(core.Obj{}, "")
	if out["email_code"] != "notify_disabled" || out["wecom_code"] != "notify_disabled" {
		t.Fatalf("未启用时应返回稳定状态码：%#v", out)
	}
}

func TestPlainAuthInsecure(t *testing.T) {
	a := &plainAuthInsecure{user: "u", pass: "p", host: "smtp.example.com"}
	mech, resp, err := a.Start(&smtp.ServerInfo{Name: "smtp.example.com"})
	if err != nil || mech != "PLAIN" {
		t.Fatalf("Start: mech=%q err=%v", mech, err)
	}
	if string(resp) != "u\x00u\x00p" {
		t.Fatalf("PLAIN 响应 = %q", resp)
	}
	if _, _, err := a.Start(&smtp.ServerInfo{Name: "evil.example.com"}); err == nil {
		t.Fatal("服务器名不匹配应拒绝")
	}
	if _, err := a.Next(nil, true); err == nil {
		t.Fatal("额外的认证挑战应拒绝")
	}
}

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
		{"专辑全部未匹配也要发", core.Obj{"on_auto": true}, "done", "auto", core.Obj{"album_failed": 3}, true},
		{"曲库保存全失败也要发", core.Obj{"on_auto": true}, "done", "auto", core.Obj{"save_failed": 5}, true},
	}
	for _, c := range cases {
		if got := NotifyGate(c.n, c.status, c.kind, c.sum); got != c.want {
			t.Errorf("%s: NotifyGate=%v，应为 %v", c.name, got, c.want)
		}
	}
}

func TestJobBodyShowsAlbumAndSaveFailures(t *testing.T) {
	body := JobBody("全自动刮削", "done", core.Obj{
		"scope": "全部曲目", "album_failed": 3, "save_failed": 5, "tagged": 2,
	})
	for _, want := range []string{"0 张成功，3 张未匹配", "曲库保存失败：5 首", "标签：2 首"} {
		if !strings.Contains(body, want) {
			t.Fatalf("通知正文缺 %q：\n%s", want, body)
		}
	}
	// 只失败、主计数全 0 的任务也必须能组成「有内容」的正文，不能是空表。
	onlyFail := JobBody("全自动刮削", "done", core.Obj{"album_failed": 4})
	if !strings.Contains(onlyFail, "4 张未匹配") {
		t.Fatalf("全失败任务正文丢了失败计数：\n%s", onlyFail)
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

// 一次下载任务 0 成功、N 失败时必须发通知，正文要带失败数与首个原因。
func TestNotifyGateAllFailedDownload(t *testing.T) {
	n := core.Obj{"on_download": true}
	sum := core.Obj{
		"downloaded": 0,
		"failed": []core.Obj{
			{"id": "t1", "reason": "平台取词失败（网络/风控），可重试：timeout"},
			{"id": "t2", "reason": "没有匹配够好的候选"},
		},
	}
	if !NotifyGate(n, "done", "download", sum) {
		t.Fatal("全部失败的任务应当发通知")
	}
	body := JobBody("下载歌词", "done", sum)
	if !strings.Contains(body, "下载/处理失败：2 首") {
		t.Fatalf("正文缺失败数: %s", body)
	}
	if !strings.Contains(body, "首个失败原因：平台取词失败") {
		t.Fatalf("正文缺首个失败原因: %s", body)
	}
}

// 自动整理用 download_failed 计数，同样要计入通知门槛与正文。
func TestNotifyGateAutoDownloadFailed(t *testing.T) {
	n := core.Obj{"on_auto": true}
	sum := core.Obj{"download_failed": 3}
	if !NotifyGate(n, "done", "auto", sum) {
		t.Fatal("自动整理全部下载失败也应当发通知")
	}
	if body := JobBody("自动整理", "done", sum); !strings.Contains(body, "下载/处理失败：3 首") {
		t.Fatalf("正文缺下载失败数: %s", body)
	}
}
