package intake

import (
	"os"
	"path/filepath"
	"testing"
)

// 应用内改标签/封面后，账本的入库目标指纹要随文件更新；撤销时才能识别
// 「目标没被外部再改过」而安全回退，而不是拿落位时的旧大小/时间误报。
func TestTouchDstFileRefreshesDestinationStamp(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatalf("打开账本失败：%v", err)
	}
	dst := filepath.Join(dir, "music", "a.flac")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("before-tag-edit"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := led.Add(Entry{Source: SourceInbox, Src: filepath.Join(dir, "inbox", "a.flac"), Dst: dst, Size: 1, MTime: 2}); err != nil {
		t.Fatalf("写入记录失败：%v", err)
	}

	st1, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	hit, rerr := led.TouchDstFile(dst)
	if !hit || rerr != nil {
		t.Fatalf("应命中活跃记录并落盘：hit=%v err=%v", hit, rerr)
	}
	e, ok := led.FindByDst(dst)
	if !ok {
		t.Fatal("找不到刚写入的记录")
	}
	if e.DstSize != st1.Size() || e.DstMTime != st1.ModTime().UnixNano() {
		t.Fatalf("目标指纹未更新：size=%d mtime=%d，期望 %d/%d", e.DstSize, e.DstMTime, st1.Size(), st1.ModTime().UnixNano())
	}
	if sz, mt := e.DestinationStamp(); sz != st1.Size() || mt != st1.ModTime().UnixNano() {
		t.Fatalf("DestinationStamp 应优先返回更新后的值：%d/%d", sz, mt)
	}

	// 文件没变时重复调用应幂等且不写盘。
	st2, _ := os.Stat(dst)
	if hit, rerr := led.TouchDstFile(dst); !hit || rerr != nil {
		t.Fatalf("幂等调用失败：hit=%v err=%v", hit, rerr)
	}
	if st3, _ := os.Stat(dst); st3.ModTime() != st2.ModTime() {
		t.Fatal("幂等调用不应改动文件")
	}

	// 改内容后再刷新，指纹必须变化。
	if err := os.WriteFile(dst, []byte("after-tag-edit-longer"), 0o644); err != nil {
		t.Fatal(err)
	}
	if hit, rerr := led.TouchDstFile(dst); !hit || rerr != nil {
		t.Fatalf("再次刷新失败：hit=%v err=%v", hit, rerr)
	}
	e2, _ := led.FindByDst(dst)
	if e2.DstSize == e.DstSize {
		t.Fatalf("内容变长后目标大小应更新：%d", e2.DstSize)
	}
	if e2.DstSize != int64(len("after-tag-edit-longer")) {
		t.Fatalf("目标大小不对：%d", e2.DstSize)
	}

	// 不存在的路径：返回错误且不影响记录。
	if hit, rerr := led.TouchDstFile(filepath.Join(dir, "missing.flac")); hit || rerr == nil {
		t.Fatalf("不存在路径应返回错误：hit=%v err=%v", hit, rerr)
	}
	// 未命中的普通文件：false, nil。
	other := filepath.Join(dir, "other.flac")
	if err := os.WriteFile(other, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if hit, rerr := led.TouchDstFile(other); hit || rerr != nil {
		t.Fatalf("未登记的路径不应命中：hit=%v err=%v", hit, rerr)
	}
}

// 同一目标存在多条活跃记录时，一次刷新必须全部更新，不能更新第一条就返回；
// 字段都已一致时保持命中但不重写账本文件。
func TestTouchDstFileUpdatesAllMatchingRecordsOnceAndSkipsIdempotentWrite(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "music", "song.flac")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("tagged-content"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	wantHash, err := sampleFingerprintForTest(dst)
	if err != nil {
		t.Fatal(err)
	}
	stale, err := led.Add(Entry{Source: SourceInbox, Src: filepath.Join(dir, "inbox", "a.flac"), Dst: dst,
		Status: StatusPlaced, DstSize: 1, DstMTime: 2, DstHash: "old-hash"})
	if err != nil {
		t.Fatal(err)
	}
	current, err := led.Add(Entry{Source: SourceInbox, Src: filepath.Join(dir, "inbox", "b.flac"), Dst: dst,
		Status: StatusScanned, DstSize: st.Size(), DstMTime: st.ModTime().UnixNano(), DstHash: wantHash})
	if err != nil {
		t.Fatal(err)
	}
	if hit, err := led.TouchDstFile(dst); !hit || err != nil {
		t.Fatalf("刷新失败：hit=%v err=%v", hit, err)
	}
	for _, id := range []string{stale.ID, current.ID} {
		e, ok := led.FindByID(id)
		if !ok || e.DstSize != st.Size() || e.DstMTime != st.ModTime().UnixNano() || e.DstHash != wantHash {
			t.Fatalf("同目标活跃记录 %s 应全部刷新到最新指纹：%+v", id, e)
		}
	}
	ledgerPath := filepath.Join(dir, "intake.json")
	before, err := os.Stat(ledgerPath)
	if err != nil {
		t.Fatal(err)
	}
	if hit, err := led.TouchDstFile(dst); !hit || err != nil {
		t.Fatalf("幂等刷新失败：hit=%v err=%v", hit, err)
	}
	after, err := os.Stat(ledgerPath)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Fatal("所有字段已一致时不应重写账本文件")
	}
}

func TestDestinationStampFallsBackToIntakeStamp(t *testing.T) {
	e := Entry{Size: 100, MTime: 200, DstSize: 0, DstMTime: 300}
	if sz, mt := e.DestinationStamp(); sz != 100 || mt != 200 {
		t.Fatalf("旧账本无目标指纹时应退回 Size/MTime：%d/%d", sz, mt)
	}
	e.DstSize = 400
	if sz, mt := e.DestinationStamp(); sz != 400 || mt != 300 {
		t.Fatalf("有目标指纹时应返回 DstSize/DstMTime：%d/%d", sz, mt)
	}
}
