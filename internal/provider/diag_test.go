package provider

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestDiagSnapshotAndClearKeepsItemsBeforeDelete(t *testing.T) {
	cfg := Obj{"_diag": &searchDiag{
		errs: []string{"QQ: timeout"},
		items: []Obj{{
			"error_code":   "provider_unavailable",
			"error_params": map[string]any{"source": "QQ", "detail": "timeout"},
			"error":        "QQ: timeout",
		}},
	}}

	errors, items := DiagSnapshotAndClear(cfg)
	if len(errors) != 1 || errors[0] != "QQ: timeout" {
		t.Fatalf("诊断文本快照不符：%v", errors)
	}
	if len(items) != 1 || core.Str(items[0]["error_code"]) != "provider_unavailable" {
		t.Fatalf("结构化诊断必须在删除 _diag 前取到：%v", items)
	}
	if _, ok := cfg["_diag"]; ok {
		t.Fatal("快照后应清掉本轮 _diag")
	}
}
