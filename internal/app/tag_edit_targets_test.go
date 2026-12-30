package app

import (
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestSelectTagEditTargetsRespectsSelectedIDsAndDirBoundary(t *testing.T) {
	sep := string(filepath.Separator)
	dir := filepath.Join(string(sep), "music", "albumA")
	all := []model.Track{
		{ID: "t1", AlbumDir: dir},                                             // 目录内，选中
		{ID: "t2", AlbumDir: filepath.Join(dir, "CD1")},                       // 子目录，选中
		{ID: "t3", AlbumDir: filepath.Join(string(sep), "music", "albumB")},   // 其它目录，即使 id 被伪造也不能写
		{ID: "t4", AlbumDir: filepath.Join(string(sep), "music", "albumA-2")}, // 前缀同名，边界外
		{ID: "t5", AlbumDir: ""},                                              // 无目录
	}
	idSet := map[string]bool{"t1": true, "t2": true, "t3": true, "t5": true} // t3 伪造混入
	got := selectTagEditTargets(all, dir, idSet)
	if len(got) != 2 {
		t.Fatalf("勾选过滤后应有 2 首（t1/t2），实际 %d 首：%v", len(got), got)
	}
	for _, rec := range got {
		if rec.ID != "t1" && rec.ID != "t2" {
			t.Fatalf("越界曲目 %s 不应入选", rec.ID)
		}
	}
	// 不传 ids：整目录（含子目录），仍受边界约束。
	allDir := selectTagEditTargets(all, dir, nil)
	if len(allDir) != 2 {
		t.Fatalf("无 ids 应按整目录取 2 首，实际 %d 首", len(allDir))
	}
	// 只勾目录外的曲目：结果为空，后端应返回 404 而不是写盘。
	none := selectTagEditTargets(all, dir, map[string]bool{"t3": true, "t4": true})
	if len(none) != 0 {
		t.Fatalf("只勾边界外曲目应无命中，实际 %d 首", len(none))
	}
}

// album_dir 为空的老曲目用 path 父目录兜底归属目录——与前端 buildDirTree /
// tracksInDir 同一套规则；否则树里可见、批量写标签永远选不中。
func TestSelectTagEditTargetsFallsBackToPathParent(t *testing.T) {
	sep := string(filepath.Separator)
	dir := filepath.Join(string(sep), "music", "albumA")
	all := []model.Track{
		// 无 album_dir，path 兜底命中
		{ID: "t1", Path: filepath.Join(dir, "01 song.flac")},
		// 正常命中
		{ID: "t2", AlbumDir: dir},
		// 兜底后在别的目录
		{ID: "t3", Path: filepath.Join(string(sep), "music", "albumB", "x.mp3")},
		// 两处都没有，跳过
		{ID: "t4"},
	}
	got := selectTagEditTargets(all, dir, nil)
	ids := map[string]bool{}
	for _, rec := range got {
		ids[rec.ID] = true
	}
	if !ids["t1"] || !ids["t2"] || ids["t3"] || ids["t4"] {
		t.Fatalf("path 兜底选择结果不符，期望 t1/t2 命中，实际 %v", ids)
	}
}

func TestAlbumDirInside(t *testing.T) {
	sep := string(filepath.Separator)
	dir := filepath.Join(string(sep), "music", "Taylor Swift")
	cases := []struct {
		ad   string
		want bool
	}{
		// 目录自身
		{dir, true},
		// 子目录
		{filepath.Join(dir, "2021 - Red"), true},
		// 更深层
		{filepath.Join(dir, "CD1"), true},
		// 前缀同名但不是子目录
		{filepath.Join(string(sep), "music", "Taylor Swift 2"), false},
		// 父目录
		{filepath.Join(string(sep), "music"), false},
		// 无关
		{filepath.Join(string(sep), "other", "x"), false},
	}
	for _, c := range cases {
		if got := albumDirInside(c.ad, dir); got != c.want {
			t.Fatalf("albumDirInside(%q, %q)=%v，期望 %v", c.ad, dir, got, c.want)
		}
	}
}
