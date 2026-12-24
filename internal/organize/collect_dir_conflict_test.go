package organize

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// 标签兜底（未知艺人/专辑/标题）造成的阻塞优先于目标已存在判定：
// 即使目标已存在、覆盖策略是 always，也不能把阻塞项改判为 exists+replace，
// 预览必须显示需确认，执行阶段必须跳过而不是覆盖。
func TestTagBlockedIsNotOverriddenByExistingTarget(t *testing.T) {
	root := t.TempDir()
	info := ai(filepath.Join(root, "待整理", "01 - 无题.flac"), "", "", "", "")
	probe := func(string) (bool, int) { return true, 100 }
	it := PlanFile(info, testRule(root), probe)
	if !it.Blocked || it.Conflict != "unknown" || it.Verdict != "" {
		t.Fatalf("缺标签阻塞项不应被判成可覆盖冲突：%+v", it)
	}
	out := ExecuteItem(it, ExecOptions{Overwrite: true})
	if out.Status != ExecSkipped || len(out.Notes) != 1 || out.Notes[0].Code != "organize_conflict_unknown" {
		t.Fatalf("阻塞项执行阶段必须跳过：%+v", out)
	}
}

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

// 复用库里已有专辑目录（目录名只差年份）后，新目标路径被同名目录占用时，
// 也必须判为不可覆盖冲突：否则预览显示可入库、执行才报 organize_target_is_dir。
func TestReuseAlbumDirTreatsOccupiedTargetDirectoryAsConflict(t *testing.T) {
	root := t.TempDir()
	artistDir := filepath.Join(root, "歌手")
	existingDir := filepath.Join(artistDir, "十一月的萧邦")
	name := "01 - 夜曲.flac"
	if err := os.MkdirAll(filepath.Join(existingDir, name), 0o755); err != nil {
		t.Fatal(err)
	}
	plannedDir := filepath.Join(artistDir, "2005 - 十一月的萧邦")
	c := &collectRun{
		reuseDir:   true,
		res:        &CollectResult{Rule: Rule{Overwrite: "always"}},
		dirEntries: map[string][]string{},
		seen:       map[string]bool{},
	}
	it := Item{
		DstDir:  plannedDir,
		DstName: name,
		Dst:     filepath.Join(plannedDir, name),
		Quality: 100,
	}
	c.reuseAlbumDir(&it)
	if it.ReusedDir != "十一月的萧邦" || it.Dst != filepath.Join(existingDir, name) {
		t.Fatalf("应复用已有专辑目录：%+v", it)
	}
	if it.Conflict != "exists" || it.Verdict != "skip" || !strings.Contains(it.Reason, "目录") {
		t.Fatalf("复用目录后目标被同名目录占用应判 exists+skip：%+v", it)
	}
}

// 目标 stat 返回权限/IO 等非「不存在」错误时，不能当成无冲突：规划阶段标为
// unknown（预览计入需确认），执行阶段跳过并说明无法确认目标状态。
func TestProbeStatErrorAndUnknownOutcome(t *testing.T) {
	if existed, q := probeStatError(os.ErrNotExist, filepath.Join(t.TempDir(), "x.wav")); existed || q != 0 {
		t.Fatalf("目标不存在应视为无冲突：existed=%v q=%d", existed, q)
	}
	if existed, q := probeStatError(&os.PathError{Op: "stat", Path: "x", Err: os.ErrPermission}, "x"); !existed || q != probeTargetUnknown {
		t.Fatalf("权限错误应视为无法确认目标：existed=%v q=%d", existed, q)
	}
	b := &planBuilder{
		it: Item{Dst: filepath.Join(t.TempDir(), "x.wav"), Quality: 100},
		r:  Rule{Overwrite: "always"},
	}
	b.judge(func(string) (bool, int) { return true, probeTargetUnknown })
	if b.it.Conflict != "unknown" || b.it.Verdict != "" || b.it.Reason != targetUnknownReason ||
		!b.it.Blocked || b.it.conflictCode != conflictCodeTargetStatUnknown {
		t.Fatalf("无法确认目标时应标 unknown+blocked 且不可覆盖：%+v", b.it)
	}
	if sum := Summarize([]Item{b.it}); sum.Uncertain != 1 || sum.Ready != 0 || sum.Conflicts != 0 {
		t.Fatalf("预览应计入需确认而不是可入库/冲突：%+v", sum)
	}
	// 执行阶段按原因码识别，不依赖可读文案；未来改文案不会退化成通用标签缺失提示。
	renamed := b.it
	renamed.Reason = "自定义说明：无法确认目标"
	out := ExecuteItem(renamed, ExecOptions{Overwrite: true})
	if out.Status != ExecSkipped || len(out.Notes) != 1 || out.Notes[0].Code != "organize_target_stat_failed" {
		t.Fatalf("执行应按原因码跳过并说明无法确认目标：%+v", out)
	}
	if !strings.Contains(out.Note, "自定义说明") {
		t.Fatalf("执行说明应沿用条目的原因文案：%q", out.Note)
	}
}

// 目标父路径被普通文件占住（ENOTDIR）时，规划阶段要与执行阶段一样判为
// 目录建不出来的阻塞冲突，而不是笼统的「无法确认目标状态」。
func TestProbeStatErrorParentNotDir(t *testing.T) {
	if existed, q := probeStatError(&os.PathError{Op: "stat", Path: "x", Err: syscall.ENOTDIR}, "x"); !existed || q != probeTargetParentNotDir {
		t.Fatalf("ENOTDIR 应标记为目标父路径不是目录：existed=%v q=%d", existed, q)
	}
	// Windows 上祖先被普通文件占住时 stat 只返回 ErrNotExist，也要识别为父路径不可用。
	dir := t.TempDir()
	blocker := filepath.Join(dir, "block")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(blocker, "sub", "x.wav")
	if _, serr := os.Stat(dst); serr == nil {
		t.Fatal("文件下子路径不应能 stat 成功")
	} else if existed, q := probeStatError(serr, dst); !existed || q != probeTargetParentNotDir {
		t.Fatalf("祖先被文件占住应判父路径不是目录：existed=%v q=%d", existed, q)
	}
	b := &planBuilder{
		it: Item{Dst: filepath.Join(t.TempDir(), "x.wav"), Quality: 100},
		r:  Rule{Overwrite: "always"},
	}
	b.judge(func(string) (bool, int) { return true, probeTargetParentNotDir })
	if b.it.Conflict != "unknown" || b.it.Verdict != "" || b.it.Reason != targetParentNotDirReason ||
		!b.it.Blocked || b.it.conflictCode != conflictCodeTargetParentNotDir {
		t.Fatalf("父路径不是目录时应标 unknown+blocked 且不可覆盖：%+v", b.it)
	}
	if sum := Summarize([]Item{b.it}); sum.Uncertain != 1 || sum.Ready != 0 || sum.Conflicts != 0 {
		t.Fatalf("预览应计入需确认：%+v", sum)
	}
	out := ExecuteItem(b.it, ExecOptions{Overwrite: true})
	if out.Status != ExecSkipped || len(out.Notes) != 1 || out.Notes[0].Code != "organize_mkdir_failed" {
		t.Fatalf("执行应跳过并报目录创建失败：%+v", out)
	}
	if got := out.Notes[0].Params["detail"]; got != targetParentNotDirReason {
		t.Fatalf("本地化参数应带 detail：%#v", out.Notes[0].Params)
	}
}
