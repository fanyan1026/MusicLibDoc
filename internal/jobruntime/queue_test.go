package jobruntime

import "testing"

func TestQueueOrderRangeAndRemove(t *testing.T) {
	q := NewQueue[int]()
	q.Append(1)
	q.Append(2)
	q.Append(3)
	if q.Len() != 3 {
		t.Fatalf("len=%d", q.Len())
	}
	got := make([]int, 0, 3)
	q.Range(func(v int) bool {
		got = append(got, v)
		return v < 2
	})
	if len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("range stop mismatch: %v", got)
	}
	if !q.RemoveFirst(func(v int) bool { return v == 2 }) {
		t.Fatal("expected remove")
	}
	if q.Len() != 2 || q.Items()[0] != 1 || q.Items()[1] != 3 {
		t.Fatalf("unexpected order after remove: %v", q.Items())
	}
	if q.RemoveFirst(func(v int) bool { return v == 9 }) {
		t.Fatal("missing item must not report removal")
	}
}

func TestQueueItemsAndReplaceAreIsolated(t *testing.T) {
	q := NewQueue[string]()
	q.Append("a")
	items := q.Items()
	items[0] = "mutated"
	if q.Items()[0] != "a" {
		t.Fatal("Items must return a copy")
	}
	q.Replace([]string{"x", "y"})
	if q.Len() != 2 || q.Items()[0] != "x" || q.Items()[1] != "y" {
		t.Fatalf("replace mismatch: %v", q.Items())
	}
	var nilQ *Queue[int]
	if nilQ.Len() != 0 || nilQ.Items() != nil || nilQ.RemoveFirst(func(int) bool { return true }) {
		t.Fatal("nil queue must behave as empty")
	}
}
