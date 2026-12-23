package jobs

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/organize"
)

// 批量整理和自动入库共用同一条覆盖放行规则：只有规划阶段明确判为
// exists + replace 的同名冲突才允许覆盖，dup/unknown/skip* 永远不行。
func TestOrganizeOverwriteOnlyReplace(t *testing.T) {
	cases := []struct {
		name string
		it   organize.Item
		want bool
	}{
		{"replace", organize.Item{Conflict: "exists", Verdict: "replace"}, true},
		{"skip_lower", organize.Item{Conflict: "exists", Verdict: "skip_lower"}, false},
		{"skip_unknown", organize.Item{Conflict: "exists", Verdict: "skip_unknown"}, false},
		{"skip", organize.Item{Conflict: "exists", Verdict: "skip"}, false},
		{"exists_no_verdict", organize.Item{Conflict: "exists"}, false},
		{"dup", organize.Item{Conflict: "dup", Verdict: "replace"}, false},
		{"unknown", organize.Item{Conflict: "unknown", Verdict: "replace"}, false},
		{"clean", organize.Item{}, false},
	}
	for _, c := range cases {
		if got := organizeOverwrite(c.it); got != c.want {
			t.Errorf("%s: organizeOverwrite=%v，应为 %v", c.name, got, c.want)
		}
	}
}

// 自动入库的静置闸门：replace 冲突在文件静置够久后应放行；quality/never 判
// 跳过的冲突仍必须拦住，不能借自动入库绕过用户的覆盖策略。
func TestAutoIngestReadyAllowsOnlyReplaceConflict(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "old.wav")
	if err := writeTestWAV(src, 1); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-10 * time.Minute)
	if err := os.Chtimes(src, old, old); err != nil {
		t.Fatal(err)
	}
	base := organize.Item{Src: src, Dst: filepath.Join(dir, "lib", "x.wav")}

	replace := base
	replace.Conflict = "exists"
	replace.Verdict = "replace"
	if !autoIngestReady(replace, time.Minute) {
		t.Fatal("replace 冲突静置够久后应能自动入库覆盖")
	}
	for _, verdict := range []string{"skip", "skip_lower", "skip_unknown", ""} {
		blocked := base
		blocked.Conflict = "exists"
		blocked.Verdict = verdict
		if autoIngestReady(blocked, time.Minute) {
			t.Fatalf("verdict=%q 的冲突不应放行自动入库", verdict)
		}
	}
	dup := base
	dup.Conflict = "dup"
	if autoIngestReady(dup, time.Minute) {
		t.Fatal("dup 冲突不应放行自动入库")
	}
}
