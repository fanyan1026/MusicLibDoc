package scan

import (
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/scanstats"
)

func recordScanRuntime(res ScanResult, elapsed time.Duration) {
	scanstats.Record(res.Incomplete, res.Stopped, elapsed,
		len(res.Tracks), len(res.BadRoots), len(res.SkippedDirs))
}
