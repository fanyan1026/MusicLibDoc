package fix

// 孤立歌词配对用的是「去扩展名后互相包含」：单字键会把目录里所有含该字的
// 歌词都当成候选，A.lrc 配给 AB.flac、Love.lrc 配给 Lover.flac，而且配对是
// 改名动作、没有留底，配错无法回溯。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func orphanSetup(t *testing.T, names ...string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	audio := filepath.Join(dir, "AB.flac")
	if err := os.WriteFile(audio, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var orphans []string
	for _, n := range names {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, []byte("[00:01.00]x"), 0o644); err != nil {
			t.Fatal(err)
		}
		orphans = append(orphans, p)
	}
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) { ch.SetMeta("orphans", orphans) }); err != nil {
		t.Fatal(err)
	}
	return dir, audio
}

func TestFindOrphanLrcIgnoresSingleCharContain(t *testing.T) {
	// "A" 是 "AB" 的子串，但只有一个字：不能作为配对依据。
	_, audio := orphanSetup(t, "A.lrc")
	tr := testTrackOf(map[string]any{"path": audio})
	if got := findOrphanLrcForTrack(&tr); got != "" {
		t.Fatalf("单字歌词不该被包含匹配配上，实际 %q", got)
	}
	// 两个字的包含仍然有效（「晴天」配「01 - 晴天」这类常见命名）
	dir, audio2 := orphanSetup(t, "晴天.lrc")
	_ = dir
	tr2 := testTrackOf(map[string]any{"path": audio2, "title": "晴天"})
	if got := findOrphanLrcForTrack(&tr2); got == "" {
		t.Fatal("两字歌名应仍能配上")
	}
}

func TestFindOrphanLrcExactSingleCharStillWorks(t *testing.T) {
	// 完全同名（去扩展名后一致）不受「至少两个字」限制。
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	audio := filepath.Join(dir, "A.flac")
	lrc := filepath.Join(dir, "A.lrc")
	if err := os.WriteFile(audio, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lrc, []byte("[00:01.00]x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) { ch.SetMeta("orphans", []string{lrc}) }); err != nil {
		t.Fatal(err)
	}
	tr := testTrackOf(map[string]any{"path": audio})
	if got := findOrphanLrcForTrack(&tr); got != lrc {
		t.Fatalf("同名歌词必须能配上，实际 %q", got)
	}
}
