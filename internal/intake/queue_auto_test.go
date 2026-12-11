package intake

import "testing"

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
