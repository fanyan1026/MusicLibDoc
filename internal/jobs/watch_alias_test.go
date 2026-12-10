package jobs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// 同一真实目录配置了 direct 与软链两个逻辑根时，watch 事件无论从哪个
// 别名进来，都必须回到配置第一个主根；否则增量扫描会和全库扫描生成不同 TrackID。
func TestNormalizeWatchRootsUsesConfiguredAlias(t *testing.T) {
	base := t.TempDir()
	realRoot := filepath.Join(base, "pool", "music")
	album := filepath.Join(realRoot, "album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "music-link")
	if err := os.Symlink(realRoot, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	cfg := core.Obj{"music_dirs": []interface{}{realRoot, link}, "exclude_dirs": []interface{}{}}
	got := NormalizeWatchRoots(cfg, []string{filepath.Join(link, "album")})
	want := filepath.Join(realRoot, "album")
	if len(got) != 1 || filepath.Clean(got[0]) != want {
		t.Fatalf("watch 别名事件应映射到配置主根 %q，得到 %v", want, got)
	}
}

// 扫描根收敛到主根后，删除判定还必须覆盖旧库里的别名子路径，否则
// 升级前按软链路径写入的曲目不会被增量清掉，和新主根记录重复。
func TestWatchRemovalRootsCoverLegacyAliasSubpath(t *testing.T) {
	base := t.TempDir()
	realRoot := filepath.Join(base, "pool", "music")
	album := filepath.Join(realRoot, "album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "music-link")
	if err := os.Symlink(realRoot, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	cfg := core.Obj{"music_dirs": []interface{}{realRoot, link}, "exclude_dirs": []interface{}{}}
	roots := NormalizeWatchRoots(cfg, []string{filepath.Join(link, "album")})
	removal := WatchRemovalRoots(scan.AliasRoots(cfg, roots), nil)
	legacy := filepath.Join(link, "album", "01.flac")
	if !InAnyRoot(legacy, removal) {
		t.Fatalf("旧别名路径 %q 应进入删除范围，当前范围 %v", legacy, removal)
	}
}
