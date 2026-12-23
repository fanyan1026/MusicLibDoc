package organize

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 目标路径被同名目录占用时，规划阶段必须和执行阶段一样判冲突且永不覆盖，
// 即使覆盖策略是 always；否则预览显示可入库、执行却报 organize_target_is_dir。
func TestPlannerTreatsTargetDirectoryAsUnreplaceableConflict(t *testing.T) {
	target := filepath.Join(t.TempDir(), "occupied.wav")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	c := &collectRun{seen: map[string]bool{}, dirEntries: map[string][]string{}}
	existed, q := c.probe(target)
	if !existed || q != -1 {
		t.Fatalf("同名目录应探测为冲突并带目录标记：existed=%v q=%d", existed, q)
	}
	b := &planBuilder{it: Item{Dst: target, Quality: 100}, r: Rule{Overwrite: "always"}}
	b.judge(c.probe)
	if b.it.Conflict != "exists" || b.it.Verdict != "skip" || !strings.Contains(b.it.Reason, "目录") {
		t.Fatalf("同名目录应判 exists+skip 且说明原因：%+v", b.it)
	}
	if got := decideOverwrite("always", 100, -1); got != "skip" {
		t.Fatalf("目录冲突即使 always 也不能 replace：%q", got)
	}
	out := ExecuteItem(b.it, ExecOptions{Overwrite: true})
	if out.Status != ExecSkipped {
		t.Fatalf("执行阶段也应跳过目录冲突：%s %#v", out.Status, out.Notes)
	}
}
