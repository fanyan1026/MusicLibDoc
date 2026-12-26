package intake

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func uncertainRecoveredEntry(dst string) Entry {
	return Entry{
		Src: "src", Dst: dst, Size: 10, Status: StatusUnknown,
		Note: "上次整理中断",
		NoteParts: []NotePart{{
			Text: "上次整理中断", Code: "intake_note_organize_recovered_uncertain",
		}},
	}
}

func verifiedRecoveredEntry(dst string) Entry {
	return Entry{
		Src: "src", Dst: dst, Size: 10, Status: StatusUnknown,
		Note: "上次整理中断",
		NoteParts: []NotePart{{
			Text: "上次整理中断", Code: "intake_note_organize_recovered",
		}},
	}
}

func TestIsPathActionableSeparatesUncertainRecovered(t *testing.T) {
	placed := Entry{Status: StatusPlaced}
	uncertain := uncertainRecoveredEntry("/lib/a.flac")
	verified := verifiedRecoveredEntry("/lib/b.flac")
	otherUnknown := Entry{Status: StatusUnknown}
	if !IsActionable(placed) || !IsPathActionable(placed) {
		t.Fatal("placed 记录应可操作、可撤销")
	}
	if !IsActionable(uncertain) {
		t.Fatal("uncertain 记录仍需保留在队列里供确认或忽略")
	}
	if IsPathActionable(uncertain) {
		t.Fatal("uncertain 记录禁止撤销/改路径")
	}
	if !IsActionable(verified) || !IsPathActionable(verified) {
		t.Fatal("已确认落位的 recovered 记录应可撤销/改路径")
	}
	if IsActionable(otherUnknown) || IsPathActionable(otherUnknown) {
		t.Fatal("普通 unknown 记录不可操作")
	}
}

func TestUncertainRecoveredStaysInQueueButRejectsPathOps(t *testing.T) {
	led, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "lib", "a.flac")
	sidecar := filepath.Join(t.TempDir(), "lib", "a.lrc")
	e, err := led.Add(Entry{
		Src: "src", Dst: dst, Sidecars: []string{sidecar}, Size: 10, JobID: "manual",
		Status: StatusUnknown, Note: "上次整理中断",
		NoteParts: []NotePart{{Text: "上次整理中断", Code: "intake_note_organize_recovered_uncertain"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if q := led.Queue(10); len(q) != 1 || q[0].ID != e.ID {
		t.Fatalf("uncertain 记录应仍在待确认队列中：%+v", q)
	}
	if hit, err := led.RelocateChecked(dst, filepath.Join(t.TempDir(), "new.flac")); err != nil || hit {
		t.Fatalf("uncertain 不应随改名改 Dst：hit=%v err=%v", hit, err)
	}
	if hit, err := led.RelocateSidecarChecked(sidecar, filepath.Join(t.TempDir(), "new.lrc")); err != nil || hit {
		t.Fatalf("uncertain 不应随改名改随行文件：hit=%v err=%v", hit, err)
	}
	if hit, err := led.RepathedParts(e.ID, "/new/dst.flac", nil, "改路径", nil); err != nil || hit {
		t.Fatalf("uncertain 不应允许手动改路径：hit=%v err=%v", hit, err)
	}
	got, _ := led.FindByID(e.ID)
	if got.Dst != dst || len(got.Sidecars) != 1 || got.Sidecars[0] != sidecar {
		t.Fatalf("路径与随行文件应保持原样：%+v", got)
	}
	// 用户仍可确认（只记已阅，状态保持 unknown）与忽略。
	if hit, err := led.MarkReview(e.ID, ReviewOK); err != nil || !hit {
		t.Fatalf("uncertain 应允许确认标记：hit=%v err=%v", hit, err)
	}
	got, _ = led.FindByID(e.ID)
	if got.Status != StatusUnknown || got.Review != ReviewOK {
		t.Fatalf("确认 uncertain 后状态仍应是 unknown 且带 review ok：%+v", got)
	}
	// 新记录覆盖同一目标时仍应作废这条 uncertain 记录。
	replacement, err := led.AddManyWithSupersede([]Entry{{
		Src: "new-src", Dst: dst, Size: 20, Status: StatusPlaced, JobID: "manual",
	}}, []bool{true})
	if err != nil || len(replacement) != 1 {
		t.Fatalf("覆盖写入失败：%v %+v", err, replacement)
	}
	got, _ = led.FindByID(e.ID)
	if got.Status != StatusSuperseded {
		t.Fatalf("旧 uncertain 记录应被同目标新记录作废，实际 %q", got.Status)
	}
}

func TestUnverifiedRecoveredStillRelocates(t *testing.T) {
	led, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "lib", "b.flac")
	e, err := led.Add(verifiedRecoveredEntry(dst))
	if err != nil {
		t.Fatal(err)
	}
	newDst := filepath.Join(t.TempDir(), "lib", "c.flac")
	if hit, err := led.RelocateChecked(dst, newDst); err != nil || !hit {
		t.Fatalf("verified recovered 应允许随改名更新：hit=%v err=%v", hit, err)
	}
	got, _ := led.FindByID(e.ID)
	if got.Dst != newDst {
		t.Fatalf("Dst 应已更新为 %s，实际 %s", newDst, got.Dst)
	}
}

func TestMarkPendingPlacedBatchWritesAllSettlesOnce(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	started, err := led.BeginPendingBatch([]Entry{
		{Src: "/in/a.flac", Dst: "/lib/a.flac", Status: StatusPlaced},
		{Src: "/in/b.flac", Dst: "/lib/b.flac", Status: StatusPlaced},
		{Src: "/in/c.flac", Dst: "/lib/c.flac", Status: StatusPlaced},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = led.MarkPendingPlacedBatch([]PendingSettle{
		{ID: started[0].ID, Sidecars: []string{"/lib/a.lrc"}},
		{ID: started[0].ID, Sidecars: []string{"/lib/dup.lrc"}}, // 重复 ID 应跳过
		{ID: started[1].ID, Sidecars: []string{"/lib/b.lrc", "/lib/b.jpg"}},
		{ID: started[2].ID},
		{ID: "missing", Sidecars: []string{"/x.lrc"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "intake.json.pending"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	settles := 0
	for _, line := range lines {
		if strings.Contains(line, `"op":"settle"`) {
			settles++
		}
	}
	if len(lines) != 5 || settles != 2 {
		t.Fatalf("应是 3 条 begin + 2 条 settle（无随行文件/重复/不存在不写），实际 lines=%d settles=%d\n%s", len(lines), settles, raw)
	}
	if strings.Contains(string(raw), "/lib/dup.lrc") {
		t.Fatalf("重复 ID 不应覆盖首次 settle：%s", raw)
	}
	// 空批次或无 pending 时不应写日志。
	if err := led.MarkPendingPlacedBatch(nil); err != nil {
		t.Fatal(err)
	}
}
