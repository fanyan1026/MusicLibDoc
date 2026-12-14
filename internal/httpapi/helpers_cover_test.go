package httpapi

// 一批「看起来无关紧要、错了就出事的」小工具：版本比较、Release Note 截断、
// 审计明细落库、路径越界判断、CUE 解析错误包装。它们都曾被判定为「纯装饰性
// 函数」，但 compareSemver 判错会让用户永远看不到更新提示，safeInside 判错
// 就是任意路径读写，firstParagraph 按字节切会把中文劈成半个 UTF-8。

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.2.3", "1.2.3", 0},
		{"1.2.4", "1.2.3", 1},
		{"1.2.3", "1.3.0", -1},
		{"2.0", "1.9.9", 1},
		{"1.2.3-beta", "1.2.3", 0}, // 预发布后缀按同段补 0 处理
		{"1.2", "1.2.0", 0},
		{"1.2.10", "1.2.9", 1}, // 字符串比较会把 10 判成小于 9
		{"", "1.0", -1},
	}
	for _, c := range cases {
		if got := compareSemver(c.a, c.b); got != c.want {
			t.Fatalf("compareSemver(%q,%q)=%d，期望 %d", c.a, c.b, got, c.want)
		}
	}
}

func TestFirstParagraph(t *testing.T) {
	if got := FirstParagraph("   "); got != "" {
		t.Fatalf("空白应返回空串，实际 %q", got)
	}
	if got := FirstParagraph("第一段说明\n第二段"); got != "第一段说明" {
		t.Fatalf("应只取首段，实际 %q", got)
	}
	if got := FirstParagraph("第一段说明 #标签\n第二段"); got != "第一段说明" {
		// 段内的 #（Markdown 标签）也要截断；首字符就是 # 时 idx==0 不裁，
		// 由下面 200 rune 的上限兜底
		t.Fatalf("段内 # 之后的应丢弃，实际 %q", got)
	}
	long := strings.Repeat("中", 210)
	got := FirstParagraph(long)
	if n := len([]rune(got)); n != 201 {
		t.Fatalf("超长应按 rune 截到 200 + 省略号，实际 %d 个字符", n)
	}
	if !strings.HasSuffix(got, "…") || !strings.HasPrefix(got, "中") {
		t.Fatalf("截断结果异常：%q", got)
	}
	// 换行在开头：IndexAny 返回 0，不该被截成空串
	if got := FirstParagraph("\n正文"); got != "正文" {
		t.Fatalf("前导换行应被 trim 掉，实际 %q", got)
	}
}

func TestCheckUpdateServesCache(t *testing.T) {
	updateMu.Lock()
	oldCached, oldExpire, oldForce := updateCached, updateExpire, updateLastForce
	updateCached = UpdateInfo{Latest: "9.9.9", Current: "1.0.0", HasUpdate: true, URL: "https://example.com"}
	updateExpire = time.Now().Add(time.Hour)
	updateLastForce = time.Now() // 60 秒内 force 也不该真的出网
	updateMu.Unlock()
	t.Cleanup(func() {
		updateMu.Lock()
		updateCached, updateExpire, updateLastForce = oldCached, oldExpire, oldForce
		updateMu.Unlock()
	})

	if got := CheckUpdate(false); got.Latest != "9.9.9" || !got.HasUpdate {
		t.Fatalf("缓存未过期时应直接返回缓存，实际 %+v", got)
	}
	if got := CheckUpdate(true); got.Latest != "9.9.9" {
		t.Fatalf("60 秒内的强制刷新应返回缓存，实际 %+v", got)
	}
	// 没有缓存时强制刷新只回当前版本，不能阻塞等待网络
	updateMu.Lock()
	updateCached = UpdateInfo{}
	updateMu.Unlock()
	if got := CheckUpdate(true); got.Current != VERSION || got.Latest != "" {
		t.Fatalf("无缓存且被节流时应只回当前版本，实际 %+v", got)
	}
}

func TestSafeInsideDelegate(t *testing.T) {
	dir := t.TempDir()
	if !safeInside(filepath.Join(dir, "a", "b.mp3"), []string{dir}) {
		t.Fatal("目录内路径应放行")
	}
	if safeInside(filepath.Join(dir, "..", "evil.mp3"), []string{dir}) {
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
	if msg := CredentialLengthError("admin", "pass"); msg != "" {
		t.Fatalf("正常长度不该报错，实际 %q", msg)
	}
	msg := CredentialLengthError(strings.Repeat("u", MaxUsernameBytes+1), "p")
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
