package scan

import (
	"bytes"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/coverlib"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func testScanCoverJPEG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// 旧库只有 cover_embedded 字节：缓存文件为 0 字节时必须重新落地，
// 不能把空文件当成有效封面返回。
func TestCoverFromEmbeddedRewritesEmptyCache(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	data := []byte("legacy-cover-bytes")
	path := embeddedCoverPath(data)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.SetTrack("t1", codec.TrackFromObj(map[string]any{"id": "t1"}))
	}); err != nil {
		t.Fatal(err)
	}

	tracks := []map[string]any{{"id": "t1", "cover_embedded": data}}
	got := CoverFromEmbedded(codec.TracksFromObj(tracks))
	if got != path {
		t.Fatalf("应返回原缓存路径，got %q want %q", got, path)
	}
	st, err := os.Stat(got)
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() != int64(len(data)) {
		t.Fatalf("0 字节缓存应被重新写入：size=%d want %d", st.Size(), len(data))
	}
}

// 旧库只有 cover_embedded 字节、且缓存文件已存在非空时，也必须把路径/哈希
// 回写曲库；否则 GC 看不到引用，会反复删除、下次视图再重建。
func TestCoverFromEmbeddedPersistsExistingCacheRef(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	data := []byte("legacy-existing-cache")
	path := embeddedCoverPath(data)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.SetTrack("t2", codec.TrackFromObj(map[string]any{"id": "t2"}))
	}); err != nil {
		t.Fatal(err)
	}

	if got := CoverFromEmbedded(codec.TracksFromObj([]map[string]any{{"id": "t2", "cover_embedded": data}})); got != path {
		t.Fatalf("应返回已存在缓存路径，got %q want %q", got, path)
	}
	store.DbRead(func(lib *model.Library) {
		tr, ok := lib.Tracks["t2"]
		if !ok || codec.Obj(tr)["cover_hash"] != coverlib.CoverHashOfPath(path) {
			t.Fatalf("已存在缓存也应回写曲库引用，实际 %v", codec.Obj(tr)["cover_hash"])
		}
	})
}

// 没有 id、或 DB 里找不到记录时，不能把无引用路径交给上层。
func TestLegacyCoverRefRequiresDBRecord(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	data := []byte("legacy-no-record")
	path := embeddedCoverPath(data)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := CoverFromEmbedded(codec.TracksFromObj([]map[string]any{{"cover_embedded": data}})); got != "" {
		t.Fatalf("没有 id 时不应返回路径，got %q", got)
	}
	if got := CoverFromEmbedded(codec.TracksFromObj([]map[string]any{{"id": "not-in-db", "cover_embedded": data}})); got != "" {
		t.Fatalf("DB 找不到记录时不应返回路径，got %q", got)
	}
}

// 扫描复用旧缓存时不写盘，只能靠扫描级 pin 跨过「扫描 → DB 提交」窗口。
func TestScanCoverSessionPinsReusedFile(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	CoverExistsClear()
	t.Cleanup(CoverExistsClear)

	data := testScanCoverJPEG(t)
	path := embeddedCoverPath(data)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-24 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}

	session := newEmbeddedCoverSession()
	defer session.release()
	got, payload := session.pick("song.flac", data)
	if got != path || len(payload) != 0 {
		t.Fatalf("应复用已存在缓存：path=%q payload=%d", got, len(payload))
	}
	if _, removed, _, _ := media.CoverStoreGC(map[string]bool{}, map[string]bool{}, 0); removed != 0 {
		t.Fatalf("扫描 pin 生效期间旧缓存不应被删除：removed=%d", removed)
	}
	session.release()
	if _, removed, _, _ := media.CoverStoreGC(map[string]bool{}, map[string]bool{}, 0); removed != 1 {
		t.Fatalf("释放扫描 pin 后旧缓存应可回收：removed=%d", removed)
	}
}

// 放弃扫描只清暂存与 pin，不能把未提交封面落盘。
func TestScanCoverSessionReleaseDiscardsPendingWrite(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	data := testScanCoverJPEG(t)
	path := embeddedCoverPath(data)
	session := newEmbeddedCoverSession()
	got, payload := session.pick("song.flac", data)
	if got != path || len(payload) == 0 {
		t.Fatalf("新封面应进入暂存：path=%q payload=%d", got, len(payload))
	}
	session.release()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("未 flush 就 release 不应留下封面文件：%v", err)
	}
}

// 多张旧库专辑在同一轮视图构建中只能批量回写一次，不能每张专辑递增版本。
func TestLegacyCoverRefBatchWritesOnce(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	tracks := make([]map[string]any, 0, 3)
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		for _, id := range []string{"batch-a", "batch-b", "batch-c"} {
			data := []byte(id + "-cover")
			path := embeddedCoverPath(data)
			if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			ch.SetTrack(id, codec.TrackFromObj(map[string]any{"id": id}))
			tracks = append(tracks, map[string]any{"id": id, "cover_embedded": data})
		}
	}); err != nil {
		t.Fatal(err)
	}
	version := store.DataVersion()
	batch := newLegacyCoverRefBatch()
	defer batch.Release()
	for _, track := range tracks {
		if got := coverFromEmbeddedTracks([]model.Track{codec.TrackFromObj(track)}, batch); got == "" {
			t.Fatalf("旧库封面应进入批量引用：%v", track["id"])
		}
	}
	if got := store.DataVersion(); got != version {
		t.Fatalf("收集阶段不应写库：version=%d want %d", got, version)
	}
	batch.Flush()
	if got := store.DataVersion(); got != version+1 {
		t.Fatalf("三条引用应只写库一次：version=%d want %d", got, version+1)
	}
	store.DbRead(func(lib *model.Library) {
		for _, track := range tracks {
			id := track["id"].(string)
			tr, ok := lib.Tracks[id]
			if !ok || codec.Obj(tr)["cover_hash"] != coverlib.CoverHashOfPath(embeddedCoverPath(track["cover_embedded"].([]byte))) {
				t.Fatalf("批量回写缺少引用：%s => %v", id, codec.Obj(tr))
			}
		}
	})
}

// 回归：视图构建到批量写库之间用户手工换过封面时，批量回写不能把用户的选择
// 覆盖回旧缓存路径。现在整个视图结束才 flush，这个窗口比以前单专辑写库长得多。
func TestLegacyCoverRefBatchKeepsManualCoverEdit(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	data := []byte("legacy-batch-manual-edit")
	path := embeddedCoverPath(data)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.SetTrack("m1", codec.TrackFromObj(map[string]any{"id": "m1"}))
	}); err != nil {
		t.Fatal(err)
	}

	batch := newLegacyCoverRefBatch()
	defer batch.Release()
	if got := coverFromEmbeddedTracks(codec.TracksFromObj([]map[string]any{{"id": "m1", "cover_embedded": data}}), batch); got != path {
		t.Fatalf("旧库封面应进入批量引用，got %q", got)
	}

	// 模拟用户在 flush 之前通过封面编辑换了一张图。
	manualHash := "abcdef0123456789"
	manualPath := "/data/covers/obj/" + manualHash + ".jpg"
	if err := store.UpdateTracksChange(func(_ map[string]model.Track, ch *store.Change) {
		ch.SetTrack("m1", codec.TrackFromObj(map[string]any{"id": "m1", "cover_embedded_path": manualPath, "cover_hash": manualHash}))
	}); err != nil {
		t.Fatal(err)
	}

	batch.Flush()
	store.DbRead(func(lib *model.Library) {
		tr, ok := lib.Tracks["m1"]
		rec := codec.Obj(tr)
		if !ok || rec["cover_hash"] != manualHash || rec["cover_embedded_path"] != manualPath {
			t.Fatalf("人工封面被批量回写覆盖：%v", rec)
		}
	})

	// 记录里没有封面引用时才允许补写（否则旧库永远补不上引用）。
	batch2 := newLegacyCoverRefBatch()
	defer batch2.Release()
	if err := store.UpdateTracksChange(func(_ map[string]model.Track, ch *store.Change) {
		ch.SetTrack("m1", codec.TrackFromObj(map[string]any{"id": "m1"}))
	}); err != nil {
		t.Fatal(err)
	}
	if got := coverFromEmbeddedTracks(codec.TracksFromObj([]map[string]any{{"id": "m1", "cover_embedded": data}}), batch2); got != path {
		t.Fatalf("无引用记录应能补写，got %q", got)
	}
	batch2.Flush()
	store.DbRead(func(lib *model.Library) {
		tr, ok := lib.Tracks["m1"]
		rec := codec.Obj(tr)
		if !ok || rec["cover_hash"] != coverlib.CoverHashOfPath(path) {
			t.Fatalf("无封面引用时应补写缓存引用：%v", rec)
		}
	})
}

// 单曲复检只落盘自己的封面：整表 flush 会把并发请求的暂存一起消费掉，
// 其中失败的那条记录就再也拿不到自己的封面字节。
func TestFlushEmbeddedCoverPathWritesOnlyRequested(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	data := []byte("single-recheck-cover")
	path := embeddedCoverPath(data)
	otherData := []byte("another-request-cover")
	other := embeddedCoverPath(otherData)
	t.Cleanup(func() {
		EmbeddedCoverWork.Delete(path)
		EmbeddedCoverWork.Delete(other)
	})
	EmbeddedCoverWork.Store(path, data)
	EmbeddedCoverWork.Store(other, otherData)

	if !FlushEmbeddedCoverPath(path) {
		t.Fatal("暂存里的封面应能落盘")
	}
	st, err := os.Stat(path)
	if err != nil || st.Size() != int64(len(data)) {
		t.Fatalf("封面文件应已写入：size=%v err=%v", st, err)
	}
	if _, err := os.Stat(other); !os.IsNotExist(err) {
		t.Fatal("不应落盘其它请求的暂存")
	}
	if _, ok := EmbeddedCoverWork.Load(other); !ok {
		t.Fatal("其它请求的暂存不能被消费")
	}
	// 文件已存在时重复调用仍是成功，并且不消费暂存。
	if !FlushEmbeddedCoverPath(path) {
		t.Fatal("文件已存在时应直接返回成功")
	}
	if _, ok := EmbeddedCoverWork.Load(path); ok {
		t.Fatal("落盘成功后应清掉自己的暂存")
	}
	if FlushEmbeddedCoverPath("") {
		t.Fatal("空路径应返回 false")
	}
}

// 复用「已存在但 mtime 较旧」的封面时必须刷新成最近写入：单曲复检落盘后要等
// 调用方 SaveTrackBatch 才写库，这中间文件没有被曲库引用，而封面 GC 只保护
// 最近写入的文件，force GC 恰好跑到就会把它当无引用缓存删掉。
func TestFlushEmbeddedCoverPathRefreshesStaleMtime(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	data := []byte("stale-cover")
	path := embeddedCoverPath(data)
	if err := media.WriteCoverFileAtomic(path, data); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if !FlushEmbeddedCoverPath(path) {
		t.Fatal("已存在的封面应可用")
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(st.ModTime()) > time.Minute {
		t.Fatalf("旧封面的 mtime 应被刷新成当前时间，实际 %v", st.ModTime())
	}
}
