package jobs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

type lyricCaptureRepo struct {
	library.TrackRepository
	recs  []model.Track
	bases []model.Track
}

func (r *lyricCaptureRepo) SaveTracks(recs, bases []model.Track) error {
	r.recs, r.bases = recs, bases
	return nil
}

func TestLyricConfigToObj(t *testing.T) {
	got := lyricConfigToObj(LyricConfig{Bi: "zh", WriteInstrumentalLRC: true})
	if got["bi"] != "zh" || got["write_instrumental_lrc"] != true {
		t.Fatalf("歌词配置映射不对：%v", got)
	}
}

func TestCommitLyricsUsesInjectedRepo(t *testing.T) {
	tempLibrary(t)
	dir := t.TempDir()
	audio := filepath.Join(dir, "a.mp3")
	lrc := filepath.Join(dir, "a.lrc")
	if err := os.WriteFile(audio, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lrc, []byte("[00:01.00]一\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := &lyricCaptureRepo{}
	base := map[string]any{"id": "a", "path": audio}
	rec := map[string]any{"id": "a", "path": audio, "title": "测试"}
	if _, err := CommitLyrics(LyricCommit{Track: model.TrackFromObj(rec), Base: model.TrackFromObj(base), Path: lrc, Config: LyricConfig{Bi: "zh"}, Repo: repo}); err != nil {
		t.Fatalf("CommitLyrics: %v", err)
	}
	if len(repo.recs) != 1 || len(repo.bases) != 1 {
		t.Fatalf("应写入注入仓储：recs=%d bases=%d", len(repo.recs), len(repo.bases))
	}
	if repo.recs[0].LrcPath != lrc || repo.bases[0].ID != "a" {
		t.Fatalf("写入内容不对：recs=%v bases=%v", repo.recs, repo.bases)
	}
	if got := library.Tracks.ListTracks(); len(got) != 0 {
		t.Fatalf("不应绕过注入仓储写入默认曲库：%v", got)
	}
}
