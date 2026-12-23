package intake

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// 写盘失败时，修改类操作不能把内存状态提前改掉：否则重试撤销/改路径会被
// "已撤销 / 路径未变化" 挡住，或者重启后状态与界面不一致。
func TestLedgerMutatorsRollbackOnSaveFailure(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	e1, err := led.Add(Entry{Source: SourceAuto, Src: filepath.Join("inbox", "a.flac"),
		Dst: filepath.Join("lib", "a.flac"), Status: StatusPlaced, Note: "初始"})
	if err != nil {
		t.Fatal(err)
	}
	e2, err := led.Add(Entry{Source: SourceAuto, Src: filepath.Join("inbox", "b.flac"),
		Dst: e1.Dst, Status: StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}

	blocker := filepath.Join(dir, "intake.json")
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(blocker, "held"), 0o755); err != nil {
		t.Fatal(err)
	}

	if ok, err := led.UpdateCheckedParts(e1.ID, StatusReverted, "已撤销", nil); !ok || err == nil {
		t.Fatalf("写盘失败时 UpdateCheckedParts 应返回错误：ok=%v err=%v", ok, err)
	}
	if got, _ := led.FindByID(e1.ID); got.Status != StatusPlaced || got.Note != "初始" {
		t.Fatalf("写盘失败后状态必须回滚为 placed/初始备注：%+v", got)
	}
	if _, err := led.UpdateCheckedManyParts([]string{e1.ID}, StatusPlaced, StatusScanned, "已扫描", nil); err == nil {
		t.Fatal("写盘失败时 UpdateCheckedManyParts 应返回错误")
	}
	if got, _ := led.FindByID(e1.ID); got.Status != StatusPlaced {
		t.Fatalf("批量更新失败后状态必须回滚：%s", got.Status)
	}

	newDst := filepath.Join("lib", "a-new.flac")
	if _, err := led.RelocateChecked(e1.Dst, newDst); err == nil {
		t.Fatal("写盘失败时 RelocateChecked 应返回错误")
	}
	if got, _ := led.FindByID(e1.ID); got.Dst != e1.Dst {
		t.Fatalf("改名失败后 Dst 必须回滚：%s", got.Dst)
	}
	if _, err := led.RepathedParts(e1.ID, newDst, []string{"cover.jpg"}, "路径已更新：a-new.flac", nil); err == nil {
		t.Fatal("写盘失败时 RepathedParts 应返回错误")
	}
	if got, _ := led.FindByID(e1.ID); got.Dst != e1.Dst || len(got.Sidecars) != 0 {
		t.Fatalf("改路径失败后 Dst/Sidecars 必须回滚：%+v", got)
	}
	if _, err := led.VoidOverwritten(e1.Dst, e1.ID); err == nil {
		t.Fatal("写盘失败时 VoidOverwritten 应返回错误")
	}
	if got, _ := led.FindByID(e2.ID); got.Status != StatusPlaced {
		t.Fatalf("作废失败后旧记录必须回滚：%s", got.Status)
	}
	if _, err := led.MarkReview(e1.ID, ReviewOK); err == nil {
		t.Fatal("写盘失败时 MarkReview 应返回错误")
	}
	if got, _ := led.FindByID(e1.ID); got.Review != ReviewPending || got.ReviewAt != 0 {
		t.Fatalf("确认失败后 Review 必须回滚：%+v", got)
	}

	if err := os.RemoveAll(blocker); err != nil {
		t.Fatal(err)
	}
	// 恢复写盘后同一个动作必须能够重试成功，证明内存没有被提前改脏。
	if ok, err := led.RepathedParts(e1.ID, newDst, []string{"cover.jpg"}, "路径已更新：a-new.flac", nil); !ok || err != nil {
		t.Fatalf("恢复写盘后改路径应能重试：ok=%v err=%v", ok, err)
	}
	if ok, err := led.UpdateCheckedParts(e1.ID, StatusReverted, "已撤销", nil); !ok || err != nil {
		t.Fatalf("恢复写盘后撤销应能重试：ok=%v err=%v", ok, err)
	}
	if n, err := led.VoidOverwritten(e1.Dst, e1.ID); n != 1 || err != nil {
		t.Fatalf("恢复写盘后作废应能重试：n=%d err=%v", n, err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reopened.FindByID(e1.ID)
	if !ok || got.Status != StatusReverted || got.Dst != newDst {
		t.Fatalf("重开后撤销与改路径应已持久化：ok=%v %+v", ok, got)
	}
	old, ok := reopened.FindByID(e2.ID)
	if !ok || old.Status != StatusSuperseded {
		t.Fatalf("重开后作废记录应已持久化：ok=%v %+v", ok, old)
	}
}

// 已成功入库源的抑制墓碑要独立于 maxEntries 裁剪：最早记录被裁掉后，
// delete_source=false 的源仍不能被下一轮自动入库重新搬一遍。
func TestHandledSourcesSurviveLedgerTrimAndReopen(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	batch := make([]Entry, 0, maxEntries+1)
	for i := 0; i < maxEntries; i++ {
		batch = append(batch, Entry{
			Source: SourceAuto,
			Src:    fmt.Sprintf("inbox/f-%d.flac", i),
			Dst:    fmt.Sprintf("lib/f-%d.flac", i),
			Status: StatusPlaced,
			At:     int64(1000 + i),
		})
	}
	const oldSrc = "inbox/old.flac"
	old := Entry{ID: "old-placed", Source: SourceAuto, Src: oldSrc,
		Dst: "lib/old.flac", Status: StatusPlaced, At: 1}
	batch = append(batch, old)
	if _, err := led.AddMany(batch); err != nil {
		t.Fatal(err)
	}
	if _, ok := led.FindByID(old.ID); ok {
		t.Fatal("前置条件：最早记录应因 maxEntries 裁剪而离开内存账本")
	}
	if _, ok := led.HandledSources()[filepath.Clean(oldSrc)]; !ok {
		t.Fatal("裁剪掉的已入库源仍必须保留在抑制墓碑中")
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reopened.HandledSources()[filepath.Clean(oldSrc)]; !ok {
		t.Fatal("重新打开账本后抑制墓碑必须仍然存在")
	}
}
