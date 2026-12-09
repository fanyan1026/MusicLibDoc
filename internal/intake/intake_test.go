package intake

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 改名之后账本必须跟着走：否则撤销指向一个不存在的文件。
func TestRelocateFollowsRename(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatalf("打开账本失败：%v", err)
	}
	oldPath := filepath.Join("music", "未知专辑", "某首.flac")
	newPath := filepath.Join("music", "正确专辑", "某首.flac")
	if _, err := led.Add(Entry{Source: SourceInbox, Src: oldPath, Dst: oldPath, Size: 100}); err != nil {
		t.Fatalf("写入记录失败：%v", err)
	}

	if !led.Relocate(oldPath, newPath) {
		t.Fatal("改名之后应命中账本")
	}
	if e, ok := led.FindByDst(newPath); !ok {
		t.Fatal("账本没有改到新路径")
	} else if e.Dst == oldPath {
		t.Fatal("账本仍指向旧路径")
	}

	// 落盘要真的写进去，重启进程后不能丢。
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("重新打开账本失败：%v", err)
	}
	if _, ok := reopened.FindByDst(newPath); !ok {
		t.Fatal("重新加载后新路径不存在，改名没有落盘")
	}
	if _, ok := reopened.FindByDst(oldPath); ok {
		t.Fatal("重新加载后旧路径仍然存在")
	}
}

func TestRelocateIgnoresUnrelated(t *testing.T) {
	led, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("打开账本失败：%v", err)
	}
	if led.Relocate(filepath.Join("music", "没记录过.flac"), filepath.Join("music", "新.flac")) {
		t.Fatal("账本里没有这个文件，不该命中")
	}
	if led.Relocate("", "music") {
		t.Fatal("空路径不该命中")
	}
	same := filepath.Join("music", "同名.flac")
	if _, err := led.Add(Entry{Src: same, Dst: same}); err != nil {
		t.Fatalf("写入记录失败：%v", err)
	}
	if led.Relocate(same, same) {
		t.Fatal("新旧路径相同时不该改动")
	}
	// 已撤销的记录已经退出活跃集合，改名不该再动它。
	led.Update(led.List(1, "", "")[0].ID, StatusReverted, "")
	if led.Relocate(same, filepath.Join("music", "别的.flac")) {
		t.Fatal("已撤销的记录不该再被改名同步")
	}
}

// 数据目录变了（测试切临时目录、部署目录迁移）必须重建单例：否则展示与撤销
// 继续读写旧目录下的 intake.json，用户在「最近入库」里看到的是过期内容。
func TestDefaultFollowsDataDirChange(t *testing.T) {
	d1, d2 := t.TempDir(), t.TempDir()
	t.Setenv("TRIM_PKGVAR", d1)
	store.InitPaths()
	if _, err := Default(); err != nil {
		t.Fatalf("第一个数据目录下打开账本失败：%v", err)
	}

	t.Setenv("TRIM_PKGVAR", d2)
	store.InitPaths()
	led, err := Default()
	if err != nil {
		t.Fatalf("切换数据目录后打开账本失败：%v", err)
	}
	if _, err := led.Add(Entry{Source: SourceManual, Src: "a.flac", Dst: "a.flac"}); err != nil {
		t.Fatalf("写入记录失败：%v", err)
	}
	// 写盘必须落在新目录，而不是旧实例还指着的 d1。
	if _, err := os.Stat(filepath.Join(d2, "intake.json")); err != nil {
		t.Fatalf("账本没有写进新数据目录：%v", err)
	}
}

// 回归：账本落盘失败必须能被调用方看见（撤销/改名后重启状态复活）。
func TestCheckedUpdateReportsSaveError(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatalf("打开账本失败：%v", err)
	}
	e, err := led.Add(Entry{Source: SourceInbox, Src: "a.flac", Dst: "b.flac", Size: 1})
	if err != nil {
		t.Fatalf("写入记录失败：%v", err)
	}
	// 把账本目录位置占成一个普通文件：建目录必然失败，落盘也就失败。
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	hit, serr := led.UpdateChecked(e.ID, StatusReverted, "x")
	if !hit {
		t.Fatal("记录存在时 UpdateChecked 应命中")
	}
	if serr == nil {
		t.Fatal("落盘失败必须返回错误，不能吞掉")
	}
	if _, serr := led.RelocateChecked("none", "none2"); serr != nil {
		t.Fatalf("未命中时不应报错：%v", serr)
	}
}

// Clear 也必须把落盘错误交给调用方：重建时没清掉，重启后旧记录就复活了。
func TestClearReportsSaveError(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatalf("打开账本失败：%v", err)
	}
	if _, err := led.Add(Entry{Source: SourceInbox, Src: "a.flac", Dst: "b.flac", Size: 1}); err != nil {
		t.Fatalf("写入记录失败：%v", err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	n, cerr := led.Clear()
	if n != 1 {
		t.Fatalf("应清掉 1 条，实际 %d", n)
	}
	if cerr == nil {
		t.Fatal("Clear 落盘失败必须返回错误")
	}
}
