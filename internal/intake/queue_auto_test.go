package intake

import (
	"fmt"
	"testing"
	"time"
)

// 自动入库没有 job id，但必须出现在待确认队列里；手动单条入库仍不需要人工确认。
func TestQueueIncludesAutoSource(t *testing.T) {
	led, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := led.Add(Entry{Source: SourceAuto, Src: "a", Dst: "a-dst", Status: StatusPlaced}); err != nil {
		t.Fatal(err)
	}
	if _, err := led.Add(Entry{Source: SourceInbox, Src: "b", Dst: "b-dst", Status: StatusPlaced}); err != nil {
		t.Fatal(err)
	}
	q := led.Queue(10)
	if len(q) != 1 || q[0].Source != SourceAuto {
		t.Fatalf("Queue = %+v, want only auto entry", q)
	}
}

// 确认只从待确认队列里摘掉，记录必须还能在「已确认」里找到并撤销。
func TestConfirmedKeepsReviewedEntries(t *testing.T) {
	led, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	auto, err := led.Add(Entry{Source: SourceAuto, Src: "a", Dst: "a-dst", Status: StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	manual, err := led.Add(Entry{Source: SourceInbox, Src: "b", Dst: "b-dst", Status: StatusPlaced, JobID: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	if hit, err := led.MarkReview(auto.ID, ReviewOK); !hit || err != nil {
		t.Fatalf("确认自动记录失败: hit=%v err=%v", hit, err)
	}
	if hit, err := led.MarkReview(manual.ID, ReviewOK); !hit || err != nil {
		t.Fatalf("确认手动记录失败: hit=%v err=%v", hit, err)
	}
	if q := led.Queue(10); len(q) != 0 {
		t.Fatalf("已确认记录不应还在待确认队列: %+v", q)
	}
	c := led.Confirmed(10)
	if len(c) != 2 {
		t.Fatalf("Confirmed = %+v, want 2 entries", c)
	}
	if hit, err := led.MarkReview(auto.ID, ""); !hit || err != nil {
		t.Fatalf("取消确认失败: hit=%v err=%v", hit, err)
	}
	if q := led.Queue(10); len(q) != 1 || q[0].ID != auto.ID {
		t.Fatalf("取消确认后应回到待确认队列: %+v", q)
	}
}

// 已确认满 30 天转为 archived：退出已确认/撤销范围，待确认和未确认的不受影响。
func TestArchiveConfirmed(t *testing.T) {
	led, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	old := now - 40*24*3600
	recent := now - 2*24*3600
	oldEntry, err := led.Add(Entry{Source: SourceAuto, Src: "old", Dst: "old-dst", Status: StatusPlaced, At: old, ReviewAt: old})
	if err != nil {
		t.Fatal(err)
	}
	recentEntry, err := led.Add(Entry{Source: SourceAuto, Src: "new", Dst: "new-dst", Status: StatusPlaced, At: recent, ReviewAt: recent})
	if err != nil {
		t.Fatal(err)
	}
	pending, err := led.Add(Entry{Source: SourceAuto, Src: "pending", Dst: "pending-dst", Status: StatusPlaced, At: old})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{oldEntry.ID, recentEntry.ID} {
		if hit, err := led.MarkReview(id, ReviewOK); !hit || err != nil {
			t.Fatalf("确认 %s 失败: hit=%v err=%v", id, hit, err)
		}
	}
	n, err := led.ArchiveConfirmed(now - 30*24*3600)
	if err != nil || n != 1 {
		t.Fatalf("ArchiveConfirmed = %d, %v; want 1, nil", n, err)
	}
	if c := led.Confirmed(10); len(c) != 1 || c[0].ID != recentEntry.ID {
		t.Fatalf("已确认应只剩最近一条: %+v", c)
	}
	if q := led.Queue(10); len(q) != 1 || q[0].ID != pending.ID {
		t.Fatalf("待确认记录不应被归档影响: %+v", q)
	}
	if a := led.List(0, "", StatusArchived); len(a) != 1 || a[0].ID != oldEntry.ID {
		t.Fatalf("archived 列表 = %+v, want old entry", a)
	}
	if hit, _ := led.MarkReview(oldEntry.ID, ""); hit {
		// 已归档记录不能再从工作台取消确认；这里主要确认它已经退出可操作范围。
		t.Fatalf("archived 记录不应还能取消确认")
	}
}

// 账本超限时 archived 优先级最低：先用新记录填满，旧归档先被裁掉。
func TestSaveDropsArchivedFirst(t *testing.T) {
	led, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	entries := make([]Entry, 0, maxEntries+1)
	for i := 0; i < maxEntries; i++ {
		entries = append(entries, Entry{ID: fmt.Sprintf("keep-%d", i), Status: StatusPlaced})
	}
	entries = append(entries, Entry{ID: "old-archived", Status: StatusArchived})
	led.mu.Lock()
	led.entries = entries
	err = led.saveLocked()
	led.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if a := led.List(0, "", StatusArchived); len(a) != 0 {
		t.Fatalf("archived 记录应被裁掉，实际还剩 %d 条", len(a))
	}
}

// limit=0 是工作台的「不截断」语义：整张操作不能只看到前 200 条。
func TestQueueZeroMeansAll(t *testing.T) {
	led, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 250; i++ {
		if _, err := led.Add(Entry{Source: SourceAuto, Src: "s", Dst: "d", Status: StatusPlaced}); err != nil {
			t.Fatal(err)
		}
	}
	if q := led.Queue(0); len(q) != 250 {
		t.Fatalf("Queue(0) = %d, want 250", len(q))
	}
}

// 工作台自愈 placed→scanned 时批量落盘，不能每首写一次账本。
func TestUpdateCheckedMany(t *testing.T) {
	led, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, 3)
	for i := 0; i < 3; i++ {
		e, err := led.Add(Entry{Source: SourceAuto, Src: "s", Dst: "d", Status: StatusPlaced})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, e.ID)
	}
	// 模拟快照之后、批量写之前用户撤销了第三条：条件更新不能把它改回 scanned。
	if hit, err := led.UpdateChecked(ids[2], StatusReverted, "用户撤销"); !hit || err != nil {
		t.Fatalf("撤销第三条失败: hit=%v err=%v", hit, err)
	}
	n, err := led.UpdateCheckedManyParts(ids, StatusPlaced, StatusScanned, "已入库", nil)
	if err != nil || n != 2 {
		t.Fatalf("UpdateCheckedManyParts = %d, %v; want 2, nil", n, err)
	}
	list := led.List(0, "", "")
	status := map[string]string{}
	for _, e := range list {
		status[e.ID] = e.Status
	}
	if status[ids[0]] != StatusScanned || status[ids[1]] != StatusScanned || status[ids[2]] != StatusReverted {
		t.Fatalf("批量状态不对: %+v", status)
	}
}
