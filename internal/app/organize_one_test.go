package app

import (
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
)

func TestVoidOrganizeOneOldDstRejectsAllPreviousActiveRecords(t *testing.T) {
	led, err := intake.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "same.mp3")
	first, err := led.Add(intake.Entry{Src: "src1", Dst: dst, Status: intake.StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	second, err := led.Add(intake.Entry{Src: dst, Dst: dst, Status: intake.StatusScanned})
	if err != nil {
		t.Fatal(err)
	}
	newest, err := led.Add(intake.Entry{Src: "src3", Dst: dst, Status: intake.StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	note, code, params := voidOrganizeOneOldDst(led, dst, newest.ID)
	if note != "" || code != "" || params != (intake.IntegrityParams{}) {
		t.Fatalf("作废旧记录不应报错：%s %s %v", note, code, params)
	}
	for _, id := range []string{first.ID, second.ID} {
		e, ok := led.FindByID(id)
		if !ok || e.Status != intake.StatusSuperseded {
			t.Fatalf("旧记录 %s 应作废，实际 %q", id, e.Status)
		}
	}
	if e, _ := led.FindByID(newest.ID); e.Status != intake.StatusPlaced {
		t.Fatalf("新记录不应被作废，实际 %q", e.Status)
	}
}
