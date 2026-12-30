package app

// 入库账本后台维护：归档超期已确认记录，并把「已落位且已进曲库」的记录推进到 scanned。

import (
	"strconv"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// Maintenance 是后台维护入口；放到定时任务里跑，读列表接口就不再负责写账本。
func (s *IntakeService) Maintenance() {
	led, err := intake.Default()
	if err != nil {
		store.Logf("WARN", "Failed to maintain the intake ledger: "+err.Error())
		return
	}
	if n, aerr := led.ArchiveConfirmed(time.Now().AddDate(0, 0, -intake.ConfirmedRetentionDays).Unix()); aerr != nil {
		store.Logf("WARN", "Failed to archive confirmed intake records: "+aerr.Error())
	} else if n > 0 {
		store.Logf("INFO", "Archived "+strconv.Itoa(n)+" confirmed intake records past the retention period")
	}

	entries := led.List(0, "", "")
	placed := make([]intake.Entry, 0, len(entries))
	for _, e := range entries {
		if e.Status == intake.StatusPlaced {
			placed = append(placed, e)
		}
	}
	if len(placed) == 0 {
		return
	}
	tracksByPath := map[string]bool{}
	store.DbRead(func(lib *model.Library) {
		for _, t := range lib.Tracks {
			if p := t.Path; p != "" {
				tracksByPath[p] = true
			}
		}
	})
	ids := make([]string, 0, len(placed))
	for _, e := range placed {
		if tracksByPath[e.Dst] {
			ids = append(ids, e.ID)
		}
	}
	if len(ids) > 0 {
		if _, serr := led.UpdateCheckedManyParts(ids, intake.StatusPlaced, intake.StatusScanned, "已入库",
			[]intake.NotePart{{Text: "已入库", Code: "intake_note_checked"}}); serr != nil {
			store.Logf("WARN", "Failed to batch-advance intake ledger status: "+serr.Error())
		}
	}
}
