package jobs

import (
	"fmt"
	"sync"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func TestScanSnapshotShallowCopiesIndexes(t *testing.T) {
	lib := &model.Library{
		Updated: 7, Rev: 3,
		Tracks:    map[string]model.Track{"t1": codec.TrackFromObj(map[string]any{"id": "t1", "name": "旧名", "extra": map[string]any{"k": "v"}})},
		Albums:    map[string]model.Album{"a1": {Name: "专辑"}},
		AlbumMeta: map[string]model.Album{"a1": {Name: "专辑元数据"}},
		Orphans:   []string{"/music/a.lrc"},
		Stats:     map[string]any{"tracks": 1},
	}
	snap := scanSnapshotFromLibrary(lib)
	if snap.Tracks["t1"].Name != "旧名" || snap.Albums["a1"].Name != "专辑" || len(snap.Orphans) != 1 {
		t.Fatalf("快照字段不对：%+v", snap)
	}
	if snap.Stats != nil {
		t.Fatal("扫描快照不应复制用不到的 Stats")
	}
	// 写路径替换顶层条目、修改原 slice，不应影响已经拿到的快照。
	lib.Tracks["t1"] = codec.TrackFromObj(map[string]any{"id": "t1", "name": "新名"})
	lib.Tracks["t2"] = model.Track{ID: "t2"}
	delete(lib.Albums, "a1")
	lib.Orphans[0] = "/music/changed.lrc"
	if snap.Tracks["t1"].Name != "旧名" || len(snap.Tracks) != 1 {
		t.Fatalf("原曲库替换条目污染了快照：%+v", snap.Tracks)
	}
	if _, ok := snap.Albums["a1"]; !ok {
		t.Fatal("原曲库删除专辑污染了快照")
	}
	if snap.Orphans[0] != "/music/a.lrc" {
		t.Fatalf("原孤立歌词 slice 修改污染了快照：%v", snap.Orphans)
	}
}

// 浅快照与曲库写路径的并发前提：写路径在写锁内只替换顶层条目，读者拿到
// 快照后无需持有读锁即可安全读取嵌套 Extra/Issues/Verify（-race 验证）。
func TestScanSnapshotConcurrentTopLevelReplacement(t *testing.T) {
	lib := benchmarkScanLibrary(128)
	var mu sync.RWMutex
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 300; i++ {
			mu.Lock()
			lib.Tracks["t-000001"] = codec.TrackFromObj(map[string]any{
				"id": "t-000001", "path": fmt.Sprintf("/vol1/music/new-%d.flac", i),
				"manual": map[string]any{"perfect": i%2 == 0},
				"issues": []any{map[string]any{"code": "no_timeline", "detail": fmt.Sprintf("第 %d 次", i)}},
			})
			lib.Albums["a-00000"] = model.Album{Name: fmt.Sprintf("专辑 %d", i)}
			lib.AlbumMeta["a-00000"] = model.Album{Name: fmt.Sprintf("元数据 %d", i)}
			lib.Orphans = append(lib.Orphans[:0], fmt.Sprintf("/vol1/music/new-%d.lrc", i))
			mu.Unlock()
		}
	}()
	for {
		select {
		case <-done:
			return
		default:
		}
		mu.RLock()
		snap := scanSnapshotFromLibrary(lib)
		mu.RUnlock()
		for _, tr := range snap.Tracks {
			_ = codec.Obj(tr)
			_ = tr.Issues
			if tr.Verify != nil {
				_ = tr.Verify.Status
			}
		}
		for id, al := range snap.Albums {
			_ = id
			_ = al.Name
		}
		if len(snap.Orphans) > 0 {
			_ = snap.Orphans[0]
		}
	}
}

func benchmarkScanLibrary(n int) *model.Library {
	lib := &model.Library{
		Tracks:    make(map[string]model.Track, n),
		Albums:    make(map[string]model.Album, n/10+1),
		AlbumMeta: make(map[string]model.Album, n/10+1),
		Orphans:   make([]string, 0, n/20),
		Stats:     map[string]any{"tracks": n},
	}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("t-%06d", i)
		lib.Tracks[id] = codec.TrackFromObj(map[string]any{
			"id": id, "path": fmt.Sprintf("/vol1/music/%s.flac", id), "name": "歌名",
			"artist": "歌手", "album": "专辑", "status": "ok",
			"manual": map[string]any{"perfect": false},
			"verify": map[string]any{"status": "ok"},
		})
		if i%10 == 0 {
			aid := fmt.Sprintf("a-%05d", i/10)
			lib.Albums[aid] = model.Album{Name: "专辑"}
			lib.AlbumMeta[aid] = model.Album{Name: "专辑"}
			lib.Orphans = append(lib.Orphans, fmt.Sprintf("/vol1/music/%s.lrc", id))
		}
	}
	return lib
}

func BenchmarkLibrarySnapshotFullClone(b *testing.B) {
	lib := benchmarkScanLibrary(2000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = lib.Clone()
	}
}

func BenchmarkLibrarySnapshotScan(b *testing.B) {
	lib := benchmarkScanLibrary(2000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = scanSnapshotFromLibrary(lib)
	}
}
