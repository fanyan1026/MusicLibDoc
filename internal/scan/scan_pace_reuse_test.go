package scan

// 节流只该压真正要解析的曲目：签名未变、走复用快路径的曲目不能吃令牌。
// 否则整库增量扫描会被令牌桶按曲目总数卡成和强制全量同一节拍。

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestIncrementalReuseSkipsPaceTokens(t *testing.T) {
	wireScanHooks(t)
	root := t.TempDir()
	album := filepath.Join(root, "歌手", "专辑")
	const n = 24
	for i := 0; i < n; i++ {
		writeFile(t, filepath.Join(album, fmt.Sprintf("%02d - 曲目.flac", i+1)), "")
	}
	full := ScanLibraryIn(Obj{}, Obj{}, true, []string{root}, nil, nil)
	if len(full.Tracks) != n {
		t.Fatalf("首次全量应扫到 %d 首，实际 %d", n, len(full.Tracks))
	}
	prevTracks := core.Obj{}
	for _, tr := range full.Tracks {
		prevTracks[core.Str(tr["id"])] = tr
	}
	prev := core.Obj{"tracks": prevTracks}

	// 温和档 20 首/秒、桶容量 2：如果复用曲目也吃令牌，24 首至少要被拖 1 秒以上。
	t0 := time.Now()
	inc := ScanLibraryIn(Obj{"scan_pace": PaceGentle}, prev, false, []string{root}, nil, nil)
	elapsed := time.Since(t0)

	if len(inc.Tracks) != n {
		t.Fatalf("增量扫描应返回 %d 首，实际 %d", n, len(inc.Tracks))
	}
	reused := 0
	for _, tr := range inc.Tracks {
		if b, _ := tr["reused"].(bool); b {
			reused++
		}
	}
	if reused != n {
		t.Fatalf("文件没变时应全部复用，实际复用 %d/%d", reused, n)
	}
	if elapsed > 700*time.Millisecond {
		t.Fatalf("复用曲目不该进令牌桶：%d 首耗时 %v（温和档按首限速会被拖到 1 秒以上）", n, elapsed)
	}
}
