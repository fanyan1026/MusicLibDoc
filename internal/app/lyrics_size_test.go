package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/lyrics"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestSaveLyricsRefusesOversizedExistingFile(t *testing.T) {
	dir := t.TempDir()
	useTempConfig(t, map[string]any{"music_dirs": []string{dir}})
	target := filepath.Join(dir, "huge.lrc")
	f, err := os.Create(target)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(lyrics.MaxDocumentBytes + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	track := model.Track{Path: filepath.Join(dir, "a.flac"), LrcPath: target}
	s := New()

	if _, fail := s.Lyrics.SaveLyrics(track, "[00:01.00]x", true, nil); fail == nil || fail.Code != "lyrics_write_failed" {
		t.Fatalf("预检也应拒绝覆盖超限歌词：%+v", fail)
	}
	committed := false
	if _, fail := s.Lyrics.SaveLyrics(track, "[00:01.00]x", false, func(_, _ model.Track, _, _ string) error {
		committed = true
		return nil
	}); fail == nil || fail.Code != "lyrics_write_failed" {
		t.Fatalf("保存应拒绝覆盖超限歌词：%+v", fail)
	}
	if committed {
		t.Fatal("拒绝写入后不应继续入库复检")
	}
	st, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() != lyrics.MaxDocumentBytes+1 {
		t.Fatalf("原超限歌词文件不应被覆盖，实际大小 %d", st.Size())
	}
}
