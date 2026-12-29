package httpapi

// 一批「看起来无关紧要、错了就出事的」小工具：
// 审计明细落库、路径越界判断（统一走 store.RootPolicy）、CUE 解析错误包装。

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestCheckUpdateReturnsProjectInfo(t *testing.T) {
	got := CheckUpdate(true)
	if got.Current != VERSION || got.ProjectURL != provider.ProjectURL || got.URL != provider.ProjectURL {
		t.Fatalf("更新信息应返回当前版本与项目地址：%+v", got)
	}
	if got.HasUpdate {
		t.Fatalf("不再查询 GitHub Release，不应报有新版本：%+v", got)
	}
	if !strings.Contains(got.Message, "飞牛应用中心") {
		t.Fatalf("更新提示应指向飞牛应用中心：%q", got.Message)
	}
}
func TestRootPolicyCheckLoose(t *testing.T) {
	dir := t.TempDir()
	policy := store.NewRootPolicy([]string{dir})
	if !policy.CheckLoose(filepath.Join(dir, "a", "b.mp3")).Allow {
		t.Fatal("目录内路径应放行")
	}
	if policy.CheckLoose(filepath.Join(dir, "..", "evil.mp3")).Allow {
		t.Fatal("越界路径必须拦住")
	}
}

func TestOneLineAndCueDetail(t *testing.T) {
	if got := oneLine("   "); got != "（空）" {
		t.Fatalf("空文案应显示（空），实际 %q", got)
	}
	long := strings.Repeat("字", 100)
	got := oneLine(long)
	if n := len([]rune(got)); n != 81 {
		t.Fatalf("超长应截到 80 + 省略号，实际 %d", n)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("截断应带省略号：%q", got)
	}
	if got := oneLine("  短  "); got != "短" {
		t.Fatalf("短文案应 trim，实际 %q", got)
	}

	obj := cueParseDetail(errors.New("CUE 第 3 行格式不对"))
	if obj == nil || core.Str(obj["detail"]) == "" {
		t.Fatalf("CUE 解析错误应包成带 detail 的对象，实际 %+v", obj)
	}
}

func TestAuditDetailWritesAudit(t *testing.T) {
	httpapiEnv(t)
	r := httptest.NewRequest(http.MethodPost, "/api/settings", nil)
	r = r.WithContext(context.WithValue(r.Context(), gatewayCtxKey{}, true))
	r.Header.Set("X-Trim-Userid", "1000")
	r.Header.Set("X-Trim-Username", "张三")

	auditDetail(r, "修改设置", "settings_saved", "music_dirs", "从 2 个目录改为 3 个")

	b, err := os.ReadFile(filepath.Join(store.DataDir(), "audit.jsonl"))
	if err != nil {
		t.Fatalf("审计文件应被写出：%v", err)
	}
	text := string(b)
	for _, want := range []string{"修改设置", "settings_saved", "music_dirs", "张三"} {
		if !strings.Contains(text, want) {
			t.Fatalf("审计记录缺少 %q：%s", want, text)
		}
	}
}

func TestCredentialLengthErrorAndGatewayUser(t *testing.T) {
	if e := CredentialLengthErrorC("admin", "pass"); e != nil {
		t.Fatalf("正常长度不该报错，实际 %v", e)
	}
	msg := CredentialLengthErrorC(strings.Repeat("u", MaxUsernameBytes+1), "p").Msg
	if !strings.Contains(msg, "256") {
		t.Fatalf("超长用户名提示应带上限，实际 %q", msg)
	}

	r := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	if got := GatewayUser(r); got != "" {
		t.Fatalf("非网关请求不该返回用户 ID，实际 %q", got)
	}
	r = r.WithContext(context.WithValue(r.Context(), gatewayCtxKey{}, true))
	r.Header.Set("X-Trim-Userid", "9527")
	if got := GatewayUser(r); got != "9527" {
		t.Fatalf("网关请求应返回用户 ID，实际 %q", got)
	}
}
