package intake

import (
	"testing"
)

// 崩溃恢复产生的 unknown 条目必须进入待确认队列并置顶，且不能影响普通条目的顺序；
// 已验证落位的人工确认后应转为 placed，无法确认的保持 unknown（另见下方用例）。
func TestRecoveredUnknownQueuePinnedAndConfirmed(t *testing.T) {
	led, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("打开账本失败：%v", err)
	}
	rec, err := led.Add(Entry{
		Source: SourceInbox, Src: "/inbox/a.flac", Dst: "/lib/a.flac", JobID: "j1",
		Status: StatusUnknown, Note: "上次整理中断，文件已落位但未写入账本，请人工核对",
		NoteParts: []NotePart{{Text: "上次整理中断，文件已落位但未写入账本，请人工核对", Code: "intake_note_organize_recovered"}},
	})
	if err != nil {
		t.Fatalf("写入恢复条目失败：%v", err)
	}
	normal, err := led.Add(Entry{
		Source: SourceInbox, Src: "/inbox/b.flac", Dst: "/lib/b.flac", JobID: "j1",
		Status: StatusPlaced,
	})
	if err != nil {
		t.Fatalf("写入普通条目失败：%v", err)
	}
	otherUnknown, err := led.Add(Entry{
		Source: SourceInbox, Src: "/inbox/c.flac", Dst: "/lib/c.flac", JobID: "j1",
		Status: StatusUnknown, Note: "普通异常，不是崩溃恢复",
	})
	if err != nil {
		t.Fatalf("写入普通 unknown 条目失败：%v", err)
	}
	if IsActionable(otherUnknown) || IsRecovered(otherUnknown) {
		t.Fatal("非崩溃恢复的 unknown 不应视为可处理或恢复条目")
	}
	if !IsRecovered(rec) || !IsActionable(rec) {
		t.Fatal("恢复条目应可识别且可处理")
	}

	queue := led.Queue(10)
	if len(queue) != 2 || queue[0].ID != rec.ID || queue[1].ID != normal.ID {
		t.Fatalf("恢复条目应置顶且普通条目保持顺序：%+v", queue)
	}
	// limit 先套用置顶后的顺序，不能把置顶条目截掉。
	if got := led.Queue(1); len(got) != 1 || got[0].ID != rec.ID {
		t.Fatalf("limit=1 也应优先返回恢复条目：%+v", got)
	}

	ok, err := led.MarkReview(rec.ID, ReviewOK)
	if err != nil || !ok {
		t.Fatalf("确认恢复条目失败：ok=%v err=%v", ok, err)
	}
	got, found := led.FindByDst(rec.Dst)
	if !found || got.Status != StatusPlaced || got.Review != ReviewOK {
		t.Fatalf("确认后应提升为 placed 并保留确认标记：found=%v %+v", found, got)
	}
	if queue := led.Queue(10); len(queue) != 1 || queue[0].ID != normal.ID {
		t.Fatalf("确认后的恢复条目应离开待确认队列：%+v", queue)
	}
}

// 恢复阶段明确判为“无法确认是否已落位”的条目，人工点确认只能标记已阅，
// 不能提升为 placed（否则后续扫描/撤销会把别人的文件当成本次入库结果）。
func TestRecoveredUncertainConfirmKeepsUnknown(t *testing.T) {
	led, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("打开账本失败：%v", err)
	}
	rec, err := led.Add(Entry{
		Source: SourceInbox, Src: "/inbox/a.flac", Dst: "/lib/a.flac", JobID: "j1",
		Status: StatusUnknown, Note: "上次整理中断，无法确认文件是否已落位，请人工核对",
		NoteParts: []NotePart{{Text: "上次整理中断，无法确认文件是否已落位，请人工核对", Code: "intake_note_organize_recovered_uncertain"}},
	})
	if err != nil {
		t.Fatalf("写入无法确认的恢复条目失败：%v", err)
	}
	if !IsRecovered(rec) || !IsActionable(rec) {
		t.Fatal("无法确认的恢复条目仍应进入人工核对范围")
	}
	ok, err := led.MarkReview(rec.ID, ReviewOK)
	if err != nil || !ok {
		t.Fatalf("确认标记失败：ok=%v err=%v", ok, err)
	}
	got, found := led.FindByDst(rec.Dst)
	if !found || got.Status != StatusUnknown || got.Review != ReviewOK {
		t.Fatalf("recovered_uncertain 确认后应保持 unknown：found=%v %+v", found, got)
	}
	if queue := led.Queue(10); len(queue) != 0 {
		t.Fatalf("人工确认后应离开待确认队列，但状态保持 unknown：%+v", queue)
	}
}
