package jobs

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
)

func TestScanDropBlockedThreshold(t *testing.T) {
	cases := []struct {
		name        string
		prev, found int
		force, want bool
	}{
		{name: "小曲库不拦", prev: 19, found: 1},
		{name: "恰好一半不拦", prev: 20, found: 10},
		{name: "超过一半拦截", prev: 20, found: 9, want: true},
		{name: "整库骤降拦截", prev: 6000, found: 1, want: true},
		{name: "force 放行", prev: 6000, found: 1, force: true},
		{name: "结果增长不拦", prev: 100, found: 101},
	}
	for _, c := range cases {
		if got := scanDropBlocked(c.prev, c.found, c.force); got != c.want {
			t.Errorf("%s: scanDropBlocked(%d,%d,%v)=%v，期望 %v", c.name, c.prev, c.found, c.force, got, c.want)
		}
	}
}

// 全量重扫（full=true）不能绕过总量骤降保护；只有显式 force 才放行。
func TestScanRunBlocksLargeDropAndForceApplies(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	const total = 25
	paths := make([]string, 0, total)
	for i := 0; i < total; i++ {
		p := filepath.Join(root, "album", fmt.Sprintf("%02d.flac", i))
		writeTestFile(t, p, "not-audio")
		paths = append(paths, p)
	}

	first := Default.StartScan(false, "", "")
	if status := waitJobEnd(t, first); status != "done" {
		t.Fatalf("首次扫描应成功，实际 %q（summary=%v）", status, first.Summary)
	}
	if n := len(library.Tracks.ListTracks()); n != total {
		t.Fatalf("首次扫描后应有 %d 首，实际 %d", total, n)
	}
	freeScanSlot(t)

	// 删掉 13 首，只剩 12 首（不足原有的一半）。
	for _, p := range paths[:13] {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}

	blocked := Default.StartScan(true, "", "")
	if status := waitJobEnd(t, blocked); status != "done" {
		t.Fatalf("骤降保护应按正常结束处理，实际 %q（summary=%v）", status, blocked.Summary)
	}
	if b, _ := blocked.Summary["drop_blocked"].(bool); !b {
		t.Fatalf("full=true 也必须被总量骤降保护拦住：%v", blocked.Summary)
	}
	if got := int(core.NumOr(blocked.Summary["previous"], -1)); got != total {
		t.Fatalf("summary.previous=%d，期望 %d", got, total)
	}
	if got := int(core.NumOr(blocked.Summary["found"], -1)); got != 12 {
		t.Fatalf("summary.found=%d，期望 12", got)
	}
	if got := int(core.NumOr(blocked.Summary["removed"], 0)); got != 0 {
		t.Fatalf("被拦截时不应记录 removed：%v", blocked.Summary)
	}
	if n := len(library.Tracks.ListTracks()); n != total {
		t.Fatalf("被拦截后曲库应仍为 %d 首，实际 %d", total, n)
	}
	hasLog := false
	for _, l := range blocked.Logs {
		if l.LogCode == "scan_drop_blocked" {
			hasLog = true
		}
	}
	if !hasLog {
		t.Fatalf("应写入 scan_drop_blocked 日志：%v", blocked.Logs)
	}
	freeScanSlot(t)

	forced := Default.StartScanWithForce(true, true, "", "")
	if status := waitJobEnd(t, forced); status != "done" {
		t.Fatalf("force 扫描应成功，实际 %q（summary=%v）", status, forced.Summary)
	}
	if b, _ := forced.Summary["drop_blocked"].(bool); b {
		t.Fatalf("force 放行后不应再标记 drop_blocked：%v", forced.Summary)
	}
	if n := len(library.Tracks.ListTracks()); n != 12 {
		t.Fatalf("force 应用后曲库应剩 12 首，实际 %d", n)
	}
	freeScanSlot(t)
}
