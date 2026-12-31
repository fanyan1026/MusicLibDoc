package coverlib

import (
	"path/filepath"
	"testing"
	"time"
)

func TestClearRootsScopesCoverCaches(t *testing.T) {
	rootA := t.TempDir()
	rootB := t.TempDir()
	albumA := filepath.Join(rootA, "Album")
	albumB := filepath.Join(rootB, "Album")
	coverA := filepath.Join(albumA, "cover.jpg")
	coverB := filepath.Join(albumB, "cover.jpg")
	audioA := filepath.Join(albumA, "a.flac")
	audioB := filepath.Join(albumB, "b.flac")

	CoverClear()
	ClearScanCaches()
	t.Cleanup(func() {
		CoverClear()
		ClearScanCaches()
	})

	coverMu.Lock()
	coverCache[coverKey(albumA, true)] = coverCacheEntry{path: coverA, dirMod: 1, checkedAt: time.Now()}
	coverCache[coverKey(albumB, true)] = coverCacheEntry{path: coverB, dirMod: 2, checkedAt: time.Now()}
	coverFileMods[coverA] = coverFileModEntry{mod: 1, checkedAt: time.Now()}
	coverFileMods[coverB] = coverFileModEntry{mod: 2, checkedAt: time.Now()}
	coverMu.Unlock()

	coverExists.Store(coverA, struct{}{})
	coverExists.Store(coverB, struct{}{})
	embeddedCoverMemo.Store(audioA+"\x001", coverA)
	embeddedCoverMemo.Store(audioB+"\x002", coverB)
	coverNoEmbedded.Store(audioA+"\x001", struct{}{})
	coverNoEmbedded.Store(audioB+"\x002", struct{}{})
	coverReadFailed.Store(audioA+"\x001", time.Now().UnixNano())
	coverReadFailed.Store(audioB+"\x002", time.Now().UnixNano())

	ClearRoots([]string{rootA})

	coverMu.Lock()
	_, aCache := coverCache[coverKey(albumA, true)]
	_, bCache := coverCache[coverKey(albumB, true)]
	_, aMod := coverFileMods[coverA]
	_, bMod := coverFileMods[coverB]
	coverMu.Unlock()
	if aCache || aMod {
		t.Fatal("扫描根 A 的封面缓存未清掉")
	}
	if !bCache || !bMod {
		t.Fatal("扫描根 B 的封面缓存被误清")
	}
	if HasCachedCover(coverA) {
		t.Fatal("扫描根 A 的落盘封面缓存未清掉")
	}
	if !HasCachedCover(coverB) {
		t.Fatal("扫描根 B 的落盘封面缓存被误清")
	}
	if _, ok := embeddedCoverMemo.Load(audioA + "\x001"); ok {
		t.Fatal("扫描根 A 的内嵌封面 memo 未清掉")
	}
	if _, ok := embeddedCoverMemo.Load(audioB + "\x002"); !ok {
		t.Fatal("扫描根 B 的内嵌封面 memo 被误清")
	}
	if _, ok := coverNoEmbedded.Load(audioA + "\x001"); ok {
		t.Fatal("扫描根 A 的无内嵌封面负缓存未清掉")
	}
	if _, ok := coverNoEmbedded.Load(audioB + "\x002"); !ok {
		t.Fatal("扫描根 B 的负缓存被误清")
	}
	if _, ok := coverReadFailed.Load(audioA + "\x001"); ok {
		t.Fatal("扫描根 A 的读取失败缓存未清掉")
	}
	if _, ok := coverReadFailed.Load(audioB + "\x002"); !ok {
		t.Fatal("扫描根 B 的读取失败缓存被误清")
	}
}
