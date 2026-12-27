package httpapi

// 大库写路径的局部重算助手：只取证受影响目录，且不触发 ListTracks 整库克隆。

import (
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

type perfTestRepo []model.Track

func (perfTestRepo) ListTracks() []model.Track {
	panic("局部重算不应调用 ListTracks 克隆整库")
}

func (r perfTestRepo) GetTrack(id string) (model.Track, bool) {
	for _, t := range r {
		if t.ID == id {
			return t, true
		}
	}
	return model.Track{}, false
}

func (r perfTestRepo) Each(fn func(model.Track)) {
	for _, t := range r {
		fn(t)
	}
}

func (perfTestRepo) SaveTracks([]model.Track, []model.Track) error { return nil }
func (perfTestRepo) LrcPathOK(model.Track) bool                     { return true }
func (perfTestRepo) CurrentLrcPaths(*model.Library) map[string]string {
	return nil
}

func TestCollectTracksForRecomputeOnlyAffectedDirs(t *testing.T) {
	root := t.TempDir()
	a1 := filepath.Join(root, "a1")
	sub := filepath.Join(a1, "sub")
	a2 := filepath.Join(root, "a2")
	a3 := filepath.Join(root, "a3")
	repo := perfTestRepo{
		{ID: "t1", AlbumDir: a1, Path: filepath.Join(a1, "01.flac")},
		{ID: "t2", AlbumDir: sub, Path: filepath.Join(sub, "01.flac")},
		{ID: "t3", Path: filepath.Join(a2, "01.flac")}, // 老曲目 album_dir 为空，按 path 父目录归类
		{ID: "t4", AlbumDir: a3, Path: filepath.Join(a3, "01.flac")},
	}
	recs := []map[string]any{
		{"album_dir": a1},
		{"path": filepath.Join(a2, "01.flac")},
	}
	// 只应收集 a1/a2 两个精确目录的曲目；a1/sub 是子目录，不能因为父目录命中被一并拉进来。
	got := collectTracksForRecompute(repo, recs)
	if len(got) != 2 {
		t.Fatalf("应只收集 a1/a2 两首，实际 %d：%v", len(got), got)
	}
	ids := map[string]bool{}
	for _, o := range got {
		ids[o["id"].(string)] = true
	}
	if !ids["t1"] || !ids["t3"] || ids["t2"] || ids["t4"] {
		t.Fatalf("局部收集范围不对：%v", ids)
	}
	if empty := collectTracksForRecompute(repo, nil); len(empty) != 0 {
		t.Fatalf("无受影响目录时应返回空切片，实际 %v", empty)
	}
}

func TestTagEditTargetSelectedBoundaries(t *testing.T) {
	root := t.TempDir()
	a1 := filepath.Join(root, "a1")
	sub := filepath.Join(a1, "sub")
	a2 := filepath.Join(root, "a2")
	if !tagEditTargetSelected(model.Track{ID: "t1", AlbumDir: a1}, a1, nil) {
		t.Fatal("同目录曲目应选中")
	}
	if !tagEditTargetSelected(model.Track{ID: "t2", AlbumDir: sub}, a1, nil) {
		t.Fatal("子目录曲目应选中")
	}
	if !tagEditTargetSelected(model.Track{ID: "t3", Path: filepath.Join(a2, "01.flac")}, a2, nil) {
		t.Fatal("album_dir 为空时应按 path 父目录归属")
	}
	if tagEditTargetSelected(model.Track{ID: "t1", AlbumDir: a1}, a1, map[string]bool{"other": true}) {
		t.Fatal("指定 idSet 时不应选中未勾选曲目")
	}
	if !tagEditTargetSelected(model.Track{ID: "t1", AlbumDir: a1}, a1, map[string]bool{"t1": true}) {
		t.Fatal("勾选且目录内应选中")
	}
	if tagEditTargetSelected(model.Track{ID: "t4", Path: filepath.Join(a2, "01.flac")}, a1, nil) {
		t.Fatal("目录外曲目不能选中")
	}
	if tagEditTargetSelected(model.Track{ID: "t5"}, a1, nil) {
		t.Fatal("无 album_dir/path 的曲目无法归属目录")
	}
}