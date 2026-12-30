package jobs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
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
	cfg := map[string]any{"music_dirs": []interface{}{realRoot, link}, "exclude_dirs": []interface{}{}}
	got := normalizeWatchRoots(cfg, []string{filepath.Join(link, "album")})
	want := filepath.Join(realRoot, "album")
	if len(got) != 1 || filepath.Clean(got[0]) != want {
		t.Fatalf("watch 别名事件应映射到配置主根 %q，得到 %v", want, got)
	}
}

// 从旧别名路径迁移过来的曲目文件早就在库里，不能被入库账本记成一次新的手动投放。
func TestRecordIntakeOnScanSkipsAliasCarried(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	moved := filepath.Clean("/music/moved/01.flac")
	fresh := filepath.Clean("/music/fresh/01.flac")
	tmap := map[string]any{
		"moved": map[string]any{"id": "moved", "path": moved},
		"fresh": map[string]any{"id": "fresh", "path": fresh},
	}
	recordIntakeOnScan(nil, tracksFromObjIndex(tmap), map[string]string{"moved": "old-id"}, store.Logf)

	led, err := intake.Default()
	if err != nil {
		t.Fatalf("打开账本失败：%v", err)
	}
	if _, ok := led.FindByDst(moved); ok {
		t.Fatal("别名迁移的曲目不应记成新的入库记录")
	}
	if _, ok := led.FindByDst(fresh); !ok {
		t.Fatal("真正新增的曲目仍要登记入库")
	}
}

// 同一路径上留着已撤销/已忽略等失效记录时，新扫描到的曲目仍必须登记，
// 不能被旧记录当成「已有账本记录」挡住。
func TestRecordIntakeOnScanIgnoresInactiveLedger(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	path := filepath.Clean("/music/replaced/01.flac")
	led, err := intake.Default()
	if err != nil {
		t.Fatalf("打开账本失败：%v", err)
	}
	if _, err := led.Add(intake.Entry{Source: intake.SourceInbox, Src: "inbox/old.flac", Dst: path, Status: intake.StatusReverted}); err != nil {
		t.Fatal(err)
	}
	tmap := map[string]any{"fresh": map[string]any{"id": "fresh", "path": path}}
	recordIntakeOnScan(nil, tracksFromObjIndex(tmap), nil, store.Logf)
	got := led.List(0, intake.SourceManual, intake.StatusScanned)
	if len(got) != 1 || got[0].Dst != path {
		t.Fatalf("失效旧记录不应挡住新曲目登记：%+v", got)
	}
}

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
	cfg := map[string]any{"music_dirs": []interface{}{realRoot, link}, "exclude_dirs": []interface{}{}}
	roots := normalizeWatchRoots(cfg, []string{filepath.Join(link, "album")})
	removal := watchRemovalRoots(scan.AliasRoots(testScanConfig(cfg), roots), nil)
	legacy := filepath.Join(link, "album", "01.flac")
	if !inAnyRoot(legacy, removal) {
		t.Fatalf("旧别名路径 %q 应进入删除范围，当前范围 %v", legacy, removal)
	}
}
