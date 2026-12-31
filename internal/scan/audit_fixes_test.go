package scan

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestProcessPanicMarksScanIncompleteAndPreservesOldTrack(t *testing.T) {
	audio := filepath.Join(t.TempDir(), "book.flac")
	if err := os.WriteFile(audio, []byte("not-a-real-flac"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 不设 budget：buildTrack 在申请内存预算时会 nil 指针 panic，正好触发 process 的 recover。
	a := newTrackAnalyzer(Config{}, true, nil, nil, nil, nil, nil, nil, nil)
	if rec, _ := a.process(scanJob{path: audio}); rec.ID != "" {
		t.Fatalf("无旧记录时 panic 应返回空记录，实际 %+v", rec)
	}
	if !a.panicked.Load() {
		t.Fatal("process 内部 recover 后必须记录 panicked，供调度层放弃提交")
	}

	id := TrackID(audio)
	old := model.Track{ID: id, Path: audio, Title: "旧标题", Artist: "旧歌手"}
	a2 := newTrackAnalyzer(Config{}, true, map[string]model.Track{id: old}, nil, nil, nil, nil, nil, nil)
	rec, _ := a2.process(scanJob{path: audio})
	if !a2.panicked.Load() {
		t.Fatal("有旧记录时 panic 也必须标记扫描不完整")
	}
	if rec.ID != id || rec.Title != "旧标题" || rec.Path != audio {
		t.Fatalf("panic 后应保留旧记录并更新路径，实际 %+v", rec)
	}
}

func TestAudioReadFailureKeepsNewlyPairedLyricPath(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "song.flac")
	lrc := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(audio, []byte("not-a-real-flac"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lrc, []byte("[00:01.00]第一句\n[00:02.00]第二句\n[00:03.00]第三句\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	id := TrackID(audio)
	old := model.Track{ID: id, Path: audio, Title: "旧标题", Artist: "旧歌手"}
	a := newTrackAnalyzer(Config{}, true, map[string]model.Track{id: old}, nil,
		map[string]string{audio: lrc}, newEmbeddedCoverSession(),
		newMemBudget(scanMemoryBudgetBytes), nil, newStatMemo(64))
	rec, _, ok := a.buildTrack(scanJob{path: audio}, id, old, true, "")
	if !ok {
		t.Fatal("buildTrack 应返回旧记录兜底")
	}
	if rec.Title != "旧标题" {
		t.Fatalf("读音频失败应保留旧标签，实际标题 %q", rec.Title)
	}
	if rec.LrcPath != lrc || rec.LrcName != "song.lrc" {
		t.Fatalf("读音频失败时也必须保留本次新配对的歌词路径，实际 path=%q name=%q", rec.LrcPath, rec.LrcName)
	}
}

func TestAnnotateDuplicateLyricsMarksBackfilledFingerprintDirty(t *testing.T) {
	dir := t.TempDir()
	makeLrc := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("[00:01.00]同一句\n[00:02.00]第二句\n[00:03.00]第三句\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	tracks := []model.Track{
		{ID: "a", Title: "同一首歌", Name: "同一首歌", LrcPath: makeLrc("a.lrc")},
		{ID: "b", Title: "同一首歌", Name: "同一首歌", LrcPath: makeLrc("b.lrc")},
	}
	for i := range tracks {
		tracks[i].Reused = true
	}
	dirty := map[string]bool{}
	annotateDuplicateLyrics(tracks, dirty)
	for i := range tracks {
		if tracks[i].LrcFP == "" {
			t.Fatalf("曲目 %d 应补算歌词指纹", i)
		}
		if !dirty[tracks[i].ID] {
			t.Fatalf("补算的 LrcFP 必须标脏落库: %s", tracks[i].ID)
		}
	}
}

func TestStatMemoEvictsOldestWithoutFullReset(t *testing.T) {
	dir := t.TempDir()
	paths := make([]string, 10)
	for i := range paths {
		paths[i] = filepath.Join(dir, "f"+string(rune('0'+i))+".mp3")
		if err := os.WriteFile(paths[i], []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	memo := newStatMemo(4)
	for _, p := range paths {
		if _, err := statWithMemo(p, memo); err != nil {
			t.Fatal(err)
		}
	}
	// 改写全部文件：被淘汰的最早条目会读到新大小，最近仍在缓存里的条目仍是旧大小。
	for _, p := range paths {
		if err := os.WriteFile(p, []byte("xxxxx"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if fi, err := statWithMemo(paths[0], memo); err != nil || fi.Size() != 5 {
		t.Fatalf("最旧条目应已被淘汰并重新 stat，实际 size=%d err=%v", fi.Size(), err)
	}
	if fi, err := statWithMemo(paths[len(paths)-1], memo); err != nil || fi.Size() != 1 {
		t.Fatalf("最新条目应保留在缓存中，实际 size=%d err=%v", fi.Size(), err)
	}
}

func TestWalkerDiscoverDoesNotClearGlobalCoverCache(t *testing.T) {
	rootA := t.TempDir()
	rootB := t.TempDir()
	if err := os.WriteFile(filepath.Join(rootA, "a.flac"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	albumB := filepath.Join(rootB, "Album")
	if err := os.MkdirAll(albumB, 0o755); err != nil {
		t.Fatal(err)
	}
	coverB := filepath.Join(albumB, "cover.jpg")
	if err := os.WriteFile(coverB, []byte("cover"), 0o644); err != nil {
		t.Fatal(err)
	}
	CoverClear()
	t.Cleanup(CoverClear)
	if got := FindCover(albumB, true); got != coverB {
		t.Fatalf("准备缓存失败，got %q", got)
	}
	if _, ok := CoverCached(albumB, true); !ok {
		t.Fatal("准备缓存未命中")
	}
	newWalker(Config{}, nil).Discover([]string{rootA})
	if _, ok := CoverCached(albumB, true); !ok {
		t.Fatal("Discover 不应无条件清空全库封面缓存")
	}
}
