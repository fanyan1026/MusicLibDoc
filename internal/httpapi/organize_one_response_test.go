package httpapi

import (
	"encoding/json"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
)

// 告警并不只发生在 ExecPlaced：ExecUnknown 分支也可能有待核对记录保存失败的
// ledger_warning，以及写盘后产生的 integrity_warning，响应必须原样透出。
func TestBuildOrganizeOneResponseKeepsWarningsForUnknownOutcome(t *testing.T) {
	res := app.OrganizeOneResult{
		Outcome:              organize.Outcome{Status: organize.ExecUnknown},
		Dst:                  "/music/a.mp3",
		LedgerWarning:        "入库结果不明，且待核对记录无法保存",
		LedgerWarningCode:    "ledger_unavailable",
		LedgerWarningParams:  intake.IntegrityParams{Detail: "db locked"},
		IntegrityWarning:     "写入后读回校验失败",
		IntegrityWarningCode: "integrity_readback",
		IntegrityWarnParams:  intake.IntegrityParams{Detail: "decode"},
	}
	resp := buildOrganizeOneResponse(res, app.New().Intake.OutcomeResponse(res.Outcome))
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]any{
		"ledger_warning":           "入库结果不明，且待核对记录无法保存",
		"ledger_warning_code":      "ledger_unavailable",
		"integrity_warning":        "写入后读回校验失败",
		"integrity_warning_code":   "integrity_readback",
		"ledger_warning_params":    map[string]any{"detail": "db locked"},
		"integrity_warning_params": map[string]any{"detail": "decode"},
	} {
		if !jsonEq(t, got[k], want) {
			t.Fatalf("%s=%v，期望 %v（响应=%s）", k, got[k], want, raw)
		}
	}

	emptyRes := app.OrganizeOneResult{Outcome: organize.Outcome{Status: organize.ExecFailed}}
	empty := buildOrganizeOneResponse(emptyRes, app.New().Intake.OutcomeResponse(emptyRes.Outcome))
	raw, err = json.Marshal(empty)
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"ledger_warning", "ledger_warning_code", "ledger_warning_params",
		"integrity_warning", "integrity_warning_code", "integrity_warning_params"} {
		if _, ok := got[k]; ok {
			t.Fatalf("空告警字段不应序列化：%s 出现在 %s", k, raw)
		}
	}
}

func jsonEq(t *testing.T, a, b any) bool {
	t.Helper()
	ab, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	bb, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return string(ab) == string(bb)
}
