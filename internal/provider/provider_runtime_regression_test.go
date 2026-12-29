package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// 两个 WithDiag 派生的运行时各自持有独立收集器；清理一个不能影响另一个或原运行时。
func TestRuntimeWithDiagIsolatedPerDerivedRuntime(t *testing.T) {
	base := runtimeFromObj(map[string]any{})
	if base.diag != nil {
		t.Fatal("基础运行时不应默认带诊断收集器")
	}
	a := base.WithDiag()
	b := base.WithDiag()
	appendDiag(a, "网易云", "a-fail")
	appendDiag(b, "QQ音乐", "b-fail")

	if got := len(a.DiagItems()); got != 1 {
		t.Fatalf("a 应有 1 条诊断，实际 %d", got)
	}
	if got := len(b.DiagItems()); got != 1 {
		t.Fatalf("b 应有 1 条诊断，实际 %d", got)
	}
	errsA, itemsA := a.DiagSnapshotAndClear()
	if len(errsA) != 1 || len(itemsA) != 1 {
		t.Fatalf("a 清理前快照不符：errs=%v items=%v", errsA, itemsA)
	}
	if a.diag != nil {
		t.Fatal("清理后 a 应移除诊断收集器")
	}
	if got := len(b.DiagItems()); got != 1 {
		t.Fatalf("清理 a 不应影响 b，实际 b 还有 %d 条", got)
	}
	if base.diag != nil {
		t.Fatal("派生诊断不应写回基础运行时")
	}
}

// lrclib.enabled 旧开关必须继续覆盖 providers.lrclib，显式 false 也不能被覆盖。
func TestProviderOnLrclibLegacyOverridesProviders(t *testing.T) {
	cfg := runtimeFromObj(map[string]any{
		"providers": map[string]any{"lrclib": true},
		"lrclib":    map[string]any{"enabled": false},
	})
	if ProviderOn(cfg, "lrclib") {
		t.Fatal("lrclib.enabled=false 应关闭平台，即使 providers.lrclib=true")
	}
	cfg = runtimeFromObj(map[string]any{"providers": map[string]any{"lrclib": false}})
	if ProviderOn(cfg, "lrclib") {
		t.Fatal("没有旧开关时 providers.lrclib=false 应生效")
	}
}

// Runtime.WithContext 绑定的任务 ctx 必须能中断在途请求，而不仅是发请求前检查。
func TestRuntimeCancelsInFlightRequest(t *testing.T) {
	entered := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	rt := runtimeFromObj(map[string]any{}).WithContext(ctx)
	done := make(chan error, 1)
	go func() {
		_, err := NewClient(rt).Get(srv.URL, nil, "")
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("请求未到达测试服务")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("取消后在途请求应返回 context.Canceled，实际 %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("取消后请求未及时退出")
	}
}

func TestRuntimeMinMatchScoreDefault(t *testing.T) {
	if got := runtimeFromObj(map[string]any{}).MinMatchScore(); got != 65 {
		t.Fatalf("未配置 min_match_score 应回落 65，实际 %d", got)
	}
	if got := runtimeFromObj(map[string]any{"min_match_score": 80}).MinMatchScore(); got != 80 {
		t.Fatalf("显式 min_match_score 应生效，实际 %d", got)
	}
}
