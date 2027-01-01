package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestOrganizeOneLedgerOverwriteSupersedesPreviousActiveRecords(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
	led, err := intake.Default()
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "same.mp3")
	if err := os.WriteFile(dst, []byte("placed-audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	first, err := led.Add(intake.Entry{Src: "src1", Dst: dst, Status: intake.StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	second, err := led.Add(intake.Entry{Src: dst, Dst: dst, Status: intake.StatusScanned})
	if err != nil {
		t.Fatal(err)
	}
	note, code, params := recordOrganizeOneLedger(OrganizeOneCommand{Overwrite: true}, "src3", dst, 10, 20, organize.Outcome{Status: organize.ExecPlaced})
	if note != "" || code != "" || params != (intake.IntegrityParams{}) {
		t.Fatalf("覆盖入库不应报错：%s %s %v", note, code, params)
	}
	for _, id := range []string{first.ID, second.ID} {
		e, ok := led.FindByID(id)
		if !ok || e.Status != intake.StatusSuperseded {
			t.Fatalf("旧记录 %s 应作废，实际 %q", id, e.Status)
		}
	}
	found := false
	for _, e := range led.List(10, "", "") {
		if e.Src == "src3" {
			found = true
			if e.Status != intake.StatusPlaced {
				t.Fatalf("新记录应保持 placed，实际 %q", e.Status)
			}
		}
	}
	if !found {
		t.Fatal("新记录 src3 应写入账本")
	}
}
