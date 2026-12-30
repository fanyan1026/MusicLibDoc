package jobs

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 扫描后的补状态要按快照条件更新：已撤销的记录不能被批量写捡回 scanned。
func TestAdvancePlacedIntakeConditionalBatch(t *testing.T) {
	led, err := intake.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a, err := led.Add(intake.Entry{Source: intake.SourceAuto, Src: "a", Dst: "/lib/a.flac", Status: intake.StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	b, err := led.Add(intake.Entry{Source: intake.SourceAuto, Src: "b", Dst: "/lib/b.flac", Status: intake.StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	c, err := led.Add(intake.Entry{Source: intake.SourceAuto, Src: "c", Dst: "/lib/c.flac", Status: intake.StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	// 模拟扫描快照之后、批量写之前，用户撤销了第三条。
	if hit, err := led.UpdateChecked(c.ID, intake.StatusReverted, "用户撤销"); !hit || err != nil {
		t.Fatalf("撤销失败: hit=%v err=%v", hit, err)
	}
	tmap := map[string]any{
		"/lib/a.flac": map[string]any{"id": "a", "path": "/lib/a.flac"},
		"/lib/b.flac": map[string]any{"id": "b", "path": "/lib/b.flac"},
		"/lib/c.flac": map[string]any{"id": "c", "path": "/lib/c.flac"},
	}
	advancePlacedIntake(led, tracksFromObjIndex(tmap), store.Logf)

	status := map[string]string{}
	for _, e := range led.List(0, "", "") {
		status[e.ID] = e.Status
	}
	if status[a.ID] != intake.StatusScanned || status[b.ID] != intake.StatusScanned || status[c.ID] != intake.StatusReverted {
		t.Fatalf("补状态结果不对: %+v", status)
	}
}
