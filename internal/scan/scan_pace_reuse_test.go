package scan

// 节流只该压真正要解析的曲目：签名未变、走复用快路径的曲目不能吃令牌。
// 否则整库增量扫描会被令牌桶按曲目总数卡成和强制全量同一节拍。

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/tracksig"
)

func TestIncrementalReuseSkipsPaceTokens(t *testing.T) {
	wireScanHooks(t)
	root := t.TempDir()
	album := filepath.Join(root, "歌手", "专辑")
	const n = 24
	for i := 0; i < n; i++ {
		writeFile(t, filepath.Join(album, fmt.Sprintf("%02d - 曲目.flac", i+1)), "")
	}
	full := ScanLibraryIn(Config{}, nil, true, []string{root}, nil, nil)
	if len(full.Tracks) != n {
		t.Fatalf("首次全量应扫到 %d 首，实际 %d", n, len(full.Tracks))
	}
	prevTracks := map[string]any{}
	for _, tr := range codec.TracksToObj(full.Tracks) {
		prevTracks[core.Str(tr["id"])] = tr
	}
	prev := map[string]any{"tracks": prevTracks}

	// 温和档 20 首/秒、桶容量 2：如果复用曲目也吃令牌，24 首至少要被拖 1 秒以上。
	t0 := time.Now()
	inc := ScanLibraryIn(Config{Pace: PaceGentle}, prevLib(prev), false, []string{root}, nil, nil)
	elapsed := time.Since(t0)

	if len(inc.Tracks) != n {
		t.Fatalf("增量扫描应返回 %d 首，实际 %d", n, len(inc.Tracks))
	}
	reused := 0
	for _, tr := range codec.TracksToObj(inc.Tracks) {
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

// 升级前的曲库签名是秒级；第一次增量不能把整库当变更重读，必须走迁移快路径
// 并把所有记录的签名升级为纳秒。这里用真实的扫描入口锁住端到端行为。
func TestIncrementalLegacySecondsSigMigratesWithoutReload(t *testing.T) {
	wireScanHooks(t)
	root := t.TempDir()
	album := filepath.Join(root, "歌手", "专辑")
	const n = 16
	for i := 0; i < n; i++ {
		writeFile(t, filepath.Join(album, fmt.Sprintf("%02d - 曲目.flac", i+1)), "")
	}
	full := ScanLibraryIn(Config{}, nil, true, []string{root}, nil, nil)
	if len(full.Tracks) != n {
		t.Fatalf("首次全量应扫到 %d 首，实际 %d", n, len(full.Tracks))
	}
	prevTracks := map[string]any{}
	for _, tr := range codec.TracksToObj(full.Tracks) {
		rec := core.CloneObj(tr)
		sig, _ := rec["sig"].([]interface{})
		if len(sig) < 2 {
			t.Fatalf("缺少签名：%v", rec)
		}
		audio, _ := sig[0].([]interface{})
		lrc, _ := sig[1].([]interface{})
		if len(audio) < 2 || len(lrc) < 3 {
			t.Fatalf("签名结构不对：%v", sig)
		}
		audio[1] = int64(core.NumOr(audio[1], 0)) / int64(time.Second)
		lrc[1] = int64(core.NumOr(lrc[1], 0)) / int64(time.Second)
		prevTracks[core.Str(rec["id"])] = rec
	}

	// 温和档 20 首/秒：如果迁移失败走了逐首解析，16 首也会明显超过 700ms。
	t0 := time.Now()
	inc := ScanLibraryIn(Config{Pace: PaceGentle}, prevLib(map[string]any{"tracks": prevTracks}), false, []string{root}, nil, nil)
	elapsed := time.Since(t0)
	if len(inc.Tracks) != n {
		t.Fatalf("增量扫描应返回 %d 首，实际 %d", n, len(inc.Tracks))
	}
	if got := core.CfgInt(inc.Stats, "reused"); got != n {
		t.Fatalf("秒级旧签名应全部复用，实际 %d/%d", got, n)
	}
	if len(inc.ChangedIDs) != n {
		t.Fatalf("签名升级应全部标脏落库，实际 %d/%d", len(inc.ChangedIDs), n)
	}
	for _, tr := range codec.TracksToObj(inc.Tracks) {
		sig, _ := tr["sig"].([]interface{})
		audio, _ := sig[0].([]interface{})
		mt, ok := tracksig.SigMtimeInt(audio[1])
		if len(audio) < 2 || !ok || mt <= tracksig.LegacySecMtimeMax {
			t.Fatalf("增量后签名应升级为纳秒：%v", sig)
		}
	}
	if elapsed > 700*time.Millisecond {
		t.Fatalf("秒级旧签名迁移不该逐首重读：%d 首耗时 %v", n, elapsed)
	}
}
