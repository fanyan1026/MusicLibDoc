package jobs

import (
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 回归：扫描补记的曲目（SourceManual/scanned）不能被当成「整理落位」，
// 否则自动流程会跳过所有新入库曲目的改名，而不只是整理搬来的那些。
func TestOrganizeOwnedPathsOnlyInbox(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	led, err := intake.Default()
	if err != nil {
		t.Fatalf("打开账本失败：%v", err)
	}
	placed := filepath.Clean("/music/华语/整理落位.flac")
	scanned := filepath.Clean("/music/华语/手动投放.flac")
	autoPlaced := filepath.Clean("/music/华语/自动入库.flac")
	if _, err := led.Add(intake.Entry{Source: intake.SourceInbox, Src: "inbox/a.flac", Dst: placed, Status: intake.StatusScanned}); err != nil {
		t.Fatal(err)
	}
	if _, err := led.Add(intake.Entry{Source: intake.SourceAuto, Src: "inbox/b.flac", Dst: autoPlaced, Status: intake.StatusPlaced}); err != nil {
		t.Fatal(err)
	}
	if _, err := led.Add(intake.Entry{Source: intake.SourceManual, Src: scanned, Dst: scanned, Status: intake.StatusScanned}); err != nil {
		t.Fatal(err)
	}

	owned, err := organizeOwnedPaths()
	if err != nil {
		t.Fatalf("organizeOwnedPaths: %v", err)
	}
	if !owned[placed] {
		t.Fatal("整理落位的曲目必须仍被视作路径归整理所有")
	}
	if owned[scanned] {
		t.Fatal("扫描补记的曲目不该获得「路径归整理所有」的语义")
	}
	if !owned[autoPlaced] {
		t.Fatal("自动入库的曲目也必须保护整理算出的路径，否则自动改名会让账本对不上")
	}
}

// 自动整理落位的曲目必须被认出来，否则自动刮削会去改它的标签或文件名，
// 把整理算出来的路径冲掉。这里锁的是判定本身。
func TestPathOwned(t *testing.T) {
	dst := filepath.Join("music", "中文歌手", "周杰伦", "2005 - 十一月的萧邦", "09 - 发如雪.flac")
	owned := map[string]bool{filepath.Clean(dst): true}

	if !pathOwned(owned, model.Track{Path: dst}) {
		t.Fatal("整理落位的曲目应被识别")
	}
	if pathOwned(owned, model.Track{Path: filepath.Join("music", "别的专辑", "某首.flac")}) {
		t.Fatal("不在账本里的曲目不该被限制")
	}
	if pathOwned(owned, model.Track{}) {
		t.Fatal("没有 path 的记录不该被限制")
	}
	if pathOwned(nil, model.Track{Path: dst}) {
		t.Fatal("空集合时不该限制任何曲目")
	}
}

// 账本条目可能带着多余的分隔符或大小写差异，判定要按规范化后的路径比。
func TestPathOwnedNormalizes(t *testing.T) {
	dst := filepath.Join("music", "a", "b.flac")
	owned := map[string]bool{filepath.Clean(dst): true}
	// 多一层冗余分隔符
	messy := dst + string(filepath.Separator) + "."
	if !pathOwned(owned, model.Track{Path: messy}) {
		t.Fatalf("规范化后应相同：%q", messy)
	}
}
