package intake

import (
	"testing"
)

func TestEntryNotePartsPersist(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	e, err := led.Add(Entry{
		Source: SourceInbox, Src: "in/a.flac", Dst: "lib/a.flac", Status: StatusPlaced,
		Note: "手动入库", NoteParts: []NotePart{{Text: "手动入库", Code: "intake_note_manual"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(e.NoteParts) != 1 || e.NoteParts[0].Code != "intake_note_manual" {
		t.Fatalf("entry = %#v", e)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reopened.FindByID(e.ID)
	if !ok || len(got.NoteParts) != 1 || got.NoteParts[0].Text != "手动入库" {
		t.Fatalf("persisted = %#v ok=%v", got, ok)
	}

	msg := "路径已改：a.flac"
	if hit, err := reopened.RepathedParts(e.ID, "lib/x/a.flac", nil, msg,
		[]NotePart{{Text: msg, Code: "intake_note_repathed", Params: map[string]any{"name": "a.flac"}}}); !hit || err != nil {
		t.Fatalf("repathed hit=%v err=%v", hit, err)
	}
	got, _ = reopened.FindByID(e.ID)
	if len(got.NoteParts) != 1 || got.NoteParts[0].Params["name"] != "a.flac" {
		t.Fatalf("repathed = %#v", got)
	}
}

func TestUpdateCheckedPartsWithoutNoteKeepsFallbackNote(t *testing.T) {
	led, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e1, err := led.Add(Entry{
		Source: SourceInbox, Src: "in/a.flac", Dst: "lib/a.flac", Status: StatusPlaced,
		Note: "旧兜底备注", NoteParts: []NotePart{{Text: "旧片段", Code: "old"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if hit, err := led.UpdateCheckedParts(e1.ID, StatusPlaced, "", []NotePart{{Text: "新片段", Code: "new"}}); !hit || err != nil {
		t.Fatalf("hit=%v err=%v", hit, err)
	}
	got, _ := led.FindByID(e1.ID)
	if got.Note != "旧兜底备注" || len(got.NoteParts) != 1 || got.NoteParts[0].Code != "new" {
		t.Fatalf("只更新 parts 不应清空 Note：%#v", got)
	}

	e2, err := led.Add(Entry{
		Source: SourceInbox, Src: "in/b.flac", Dst: "lib/b.flac", Status: StatusPlaced,
		Note: "批量旧备注", NoteParts: []NotePart{{Text: "旧片段", Code: "old"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := led.UpdateCheckedManyParts([]string{e2.ID}, "", StatusPlaced, "", []NotePart{{Text: "批量片段", Code: "batch"}}); n != 1 || err != nil {
		t.Fatalf("n=%d err=%v", n, err)
	}
	got, _ = led.FindByID(e2.ID)
	if got.Note != "批量旧备注" || len(got.NoteParts) != 1 || got.NoteParts[0].Code != "batch" {
		t.Fatalf("批量只更新 parts 不应清空 Note：%#v", got)
	}
}

func TestLegacyEntryWithoutPartsStillLoads(t *testing.T) {
	e := Entry{ID: "x", Note: "旧账本备注"}
	if len(e.NoteParts) != 0 || e.Note != "旧账本备注" {
		t.Fatalf("entry = %#v", e)
	}
}
