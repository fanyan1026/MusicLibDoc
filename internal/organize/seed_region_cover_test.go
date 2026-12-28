package organize

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/filetx"
	"github.com/fanyan1026/MusicLibDoc/internal/naming"
	"github.com/fanyan1026/MusicLibDoc/internal/seed"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestSeedCompatAndRegionVersion(t *testing.T) {
	all := seed.SeedArtists()
	if len(all) == 0 {
		t.Fatal("SeedArtists 不能为空")
	}
	if e, ok := all[naming.NormArtistKey("周杰伦")]; !ok || e.Code != "CN" {
		t.Fatalf("SeedArtists 周杰伦 = %#v, ok=%v", e, ok)
	}
	_ = RegionCacheVersion()
}

func TestOverwriteHelpers(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "part")
	dst := filepath.Join(dir, "dst")
	if err := os.WriteFile(src, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := filetx.PublishOverwrite(src, dst, ""); err != nil {
		t.Fatalf("发布失败：%v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "new" {
		t.Fatalf("发布内容不对：%q", got)
	}
	backup := filepath.Join(dir, "backup")
	if err := os.WriteFile(backup, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	if err := filetx.RestoreOverwrite(backup, dst); err != nil {
		t.Fatalf("回滚失败：%v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "old" {
		t.Fatalf("回滚内容不对：%q", got)
	}
}

func TestRegionCacheBatchWrites(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	before := RegionCacheVersion()
	n, err := UpdateRegionCache(func(m map[string]seed.RegionEntry) {
		m["测试歌手"] = seed.RegionEntry{Name: "测试歌手", Code: "CN", Source: "manual"}
	})
	if err != nil || n != 1 {
		t.Fatalf("UpdateRegionCache n=%d err=%v", n, err)
	}
	if RegionCacheVersion() != before+1 {
		t.Fatal("成功落盘后版本应递增")
	}
	n, err = MergeRegionCache(map[string]seed.RegionEntry{"另一歌手": {Code: "JP", Source: "manual"}})
	if err != nil || n != 2 {
		t.Fatalf("MergeRegionCache n=%d err=%v", n, err)
	}
}
