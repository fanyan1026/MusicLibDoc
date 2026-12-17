package intake

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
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
		[]NotePart{{Text: msg, Code: "intake_note_repathed", Params: core.Obj{"name": "a.flac"}}}); !hit || err != nil {
		t.Fatalf("repathed hit=%v err=%v", hit, err)
	}
	got, _ = reopened.FindByID(e.ID)
	if len(got.NoteParts) != 1 || got.NoteParts[0].Params["name"] != "a.flac" {
		t.Fatalf("repathed = %#v", got)
	}
}

func TestLegacyEntryWithoutPartsStillLoads(t *testing.T) {
	e := Entry{ID: "x", Note: "旧账本备注"}
	if len(e.NoteParts) != 0 || e.Note != "旧账本备注" {
		t.Fatalf("entry = %#v", e)
	}
}
