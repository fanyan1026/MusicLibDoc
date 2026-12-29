package provider

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestDiagSnapshotAndClearKeepsItemsBeforeDelete(t *testing.T) {
	rt := runtimeFromObj(map[string]any{}).WithDiag()
	rt.diag.errs = []string{"QQ: timeout"}
	rt.diag.items = []map[string]any{{
		"error_code":   "provider_unavailable",
		"error_params": map[string]any{"source": "QQ", "detail": "timeout"},
		"error":        "QQ: timeout",
	}}

	errors, items := rt.DiagSnapshotAndClear()
	if len(errors) != 1 || errors[0] != "QQ: timeout" {
		t.Fatalf("诊断文本快照不符：%v", errors)
	}
	if len(items) != 1 || core.Str(items[0]["error_code"]) != "provider_unavailable" {
		t.Fatalf("结构化诊断必须在清理前取到：%v", items)
	}
	if rt.diag != nil {
		t.Fatal("快照后应清掉本轮诊断收集器")
	}
}
