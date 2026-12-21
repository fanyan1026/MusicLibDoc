package jobs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
)

type lyricCaptureRepo struct {
	library.TrackRepository
	recs  []core.Obj
	bases []core.Obj
}

func (r *lyricCaptureRepo) SaveBatch(recs, bases []core.Obj) error {
	r.recs, r.bases = recs, bases
	return nil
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
	base := core.Obj{"id": "a", "path": audio}
	rec := core.Obj{"id": "a", "path": audio, "title": "测试"}
	if _, err := CommitLyrics(LyricCommit{Track: rec, Base: base, Path: lrc, Cfg: core.Obj{"bi": "zh"}, Repo: repo}); err != nil {
		t.Fatalf("CommitLyrics: %v", err)
	}
	if len(repo.recs) != 1 || len(repo.bases) != 1 {
		t.Fatalf("应写入注入仓储：recs=%d bases=%d", len(repo.recs), len(repo.bases))
	}
	if core.Str(repo.recs[0]["lrc_path"]) != lrc || core.Str(repo.bases[0]["id"]) != "a" {
		t.Fatalf("写入内容不对：recs=%v bases=%v", repo.recs, repo.bases)
	}
	if got := library.Tracks.List(); len(got) != 0 {
		t.Fatalf("不应绕过注入仓储写入默认曲库：%v", got)
	}
}
