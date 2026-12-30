package state

import (
	"reflect"
	"testing"
)

func TestCloneValueDeepCopiesContainers(t *testing.T) {
	src := map[string]any{
		"nested": map[string]any{"n": 1},
		"list":   []any{map[string]any{"v": "a"}, "b"},
		"objs":   []map[string]any{{"k": "v"}},
		"strs":   []string{"x"},
		"strmap": map[string]string{"k": "v"},
	}
	cp := CloneValue(src).(map[string]any)
	cp["nested"].(map[string]any)["n"] = 2
	cp["list"].([]any)[0].(map[string]any)["v"] = "changed"
	cp["objs"].([]map[string]any)[0]["k"] = "changed"
	cp["strs"].([]string)[0] = "changed"
	cp["strmap"].(map[string]string)["k"] = "changed"
	if src["nested"].(map[string]any)["n"] != 1 ||
		src["list"].([]any)[0].(map[string]any)["v"] != "a" ||
		src["objs"].([]map[string]any)[0]["k"] != "v" ||
		src["strs"].([]string)[0] != "x" ||
		src["strmap"].(map[string]string)["k"] != "v" {
		t.Fatalf("CloneValue 未深拷贝: %#v", src)
	}
	if !reflect.DeepEqual(CloneValue("scalar"), "scalar") {
		t.Fatal("标量应原样返回")
	}
}

func TestIssueCloneAndNoteParams(t *testing.T) {
	is := Issue{Code: "tag_mismatch", Level: "medium", Detail: "d", Fix: "edit", Extra: map[string]any{"k": "v"}}
	cp := is.Clone()
	cp.Extra["k"] = "changed"
	if is.Extra["k"] != "v" {
		t.Fatalf("Issue.Clone 未深拷贝 Extra: %#v", is.Extra)
	}
	p := is.NoteParams()
	if p["code"] != "tag_mismatch" || p["level"] != "medium" || p["detail"] != "d" || p["fix"] != "edit" || p["k"] != "v" {
		t.Fatalf("Issue.NoteParams 异常: %#v", p)
	}
	p["k"] = "changed"
	if is.Extra["k"] != "v" {
		t.Fatal("NoteParams 不应与 Issue.Extra 共享可变值")
	}
}

func TestVerifyCompareCloneAndPresence(t *testing.T) {
	v := &Verify{Status: "wrong", Sim: 0.4, Source: "qq", Detail: "d", At: 1, Rules: "r", Sig: "s", Extra: map[string]any{"k": "v"}}
	v.SetPresenceBits(0b101)
	vcp := v.Clone()
	if vcp == v || vcp.PresenceBits() != 0b101 || vcp.Extra["k"] != "v" {
		t.Fatalf("Verify.Clone 异常: %+v", vcp)
	}
	vcp.Extra["k"] = "changed"
	if v.Extra["k"] != "v" {
		t.Fatal("Verify.Clone 未深拷贝 Extra")
	}
	c := &Compare{Verdict: "doubt", Source: "qq", Sig: "s", Extra: map[string]any{"k": "v"}}
	c.SetPresenceBits(0b11)
	ccp := c.Clone()
	if ccp == c || ccp.PresenceBits() != 0b11 || ccp.Extra["k"] != "v" {
		t.Fatalf("Compare.Clone 异常: %+v", ccp)
	}
}

func TestLosslessCloneMarkCompleteAndDetail(t *testing.T) {
	l := &Lossless{CutoffHz: 16000, Reasons: []string{"cutoff"}, Extra: map[string]any{"k": "v"}}
	l.Clone().Reasons[0] = "changed"
	if l.Reasons[0] != "cutoff" {
		t.Fatal("Lossless.Clone 未复制 Reasons")
	}
	l.MarkComplete()
	if l.PresenceBits() != losslessAll || !l.HasReason("cutoff") {
		t.Fatalf("MarkComplete/HasReason 异常: %+v", l)
	}
	if l.IssueDetail() == "" || (&Lossless{}).IssueDetail() == "" {
		t.Fatal("IssueDetail 不应为空")
	}
}

func TestManualEmptyCloneClearAndPersistedOutput(t *testing.T) {
	if !(&Manual{}).Empty() {
		t.Fatal("零值 Manual 应为空")
	}
	m := &Manual{Instrumental: true, NotBilingual: true, NotBilingualSig: "s", Perfect: true, PerfectSig: "p", Extra: map[string]any{"k": "v"}}
	m.SetPresenceBits(0b10101)
	if m.Empty() || !m.Flag("instrumental") || !m.Flag("notbilingual") || !m.Flag("perfect") {
		t.Fatalf("Manual 标记/Flag 异常: %+v", m)
	}
	cp := m.Clone()
	cp.Extra["k"] = "changed"
	if m.Extra["k"] != "v" || cp.PresenceBits() != 0b10101 || !cp.HasPersistedOutput() {
		t.Fatalf("Manual.Clone 异常: %+v", cp)
	}
	m.ClearInstrumental()
	m.ClearNotBilingual()
	m.ClearPerfect()
	if m.Instrumental || m.NotBilingual || m.Perfect {
		t.Fatalf("Clear* 后仍残留标记: %+v", m)
	}
}
