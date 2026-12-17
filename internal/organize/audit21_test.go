package organize

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
)

// 只有 DISCTOTAL、没有 DISCNUMBER 时，当前碟号必须为空：
// 以前把 disctotal 也当碟号回退，整张专辑会被塞进 "Disc 2"。
func TestPlanDiscTotalIsNotCurrentDisc(t *testing.T) {
	info := &media.AudioInfo{
		Path:  filepath.Join(t.TempDir(), "01 - 夜曲.flac"),
		Title: "夜曲", Artist: "周杰伦", Album: "十一月的萧邦", Track: "01",
		Comments: []media.Comment{{Key: "disctotal", Value: "2"}},
	}
	it := PlanFile(info, Rule{Root: t.TempDir(), Template: DefaultTemplate}, nil)
	if strings.Contains(it.Dst, "Disc 2") {
		t.Fatalf("只有 DISCTOTAL 时不应进 Disc 2：%s", it.Dst)
	}
	if it.Disc != "" {
		t.Fatalf("碟号应为空，实际 %q", it.Disc)
	}
}

// 源与目标字符串不同但指向同一文件（硬链）时，覆盖+删源绝不能落位：
// 否则 os.Remove(src) 会把刚落位的目标一起删掉。
func TestExecuteItemRejectsSameFileOverwrite(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.flac")
	if err := os.WriteFile(src, []byte("ID3-fake-audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "b.flac")
	if err := os.Link(src, dst); err != nil {
		t.Skipf("当前文件系统不支持硬链接：%v", err)
	}
	out := ExecuteItem(Item{Src: src, Dst: dst, DstDir: dir, DstName: "b.flac"},
		ExecOptions{DeleteSource: true, Overwrite: true})
	if out.Status != ExecFailed {
		t.Fatalf("同一文件的覆盖应被拒绝，实际 %s：%s", out.Status, out.Note)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatal("源文件必须保留")
	}
}

// 同文件判定必须先于「是否覆盖」：不覆盖时也应明确失败，而不是笼统跳过。
func TestExecuteItemRejectsSameFileWithoutOverwrite(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.flac")
	if err := os.WriteFile(src, []byte("ID3-fake-audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "b.flac")
	if err := os.Link(src, dst); err != nil {
		t.Skipf("当前文件系统不支持硬链接：%v", err)
	}
	out := ExecuteItem(Item{Src: src, Dst: dst, DstDir: dir, DstName: "b.flac"},
		ExecOptions{DeleteSource: false, Overwrite: false})
	if out.Status != ExecFailed {
		t.Fatalf("同一文件即使不覆盖也应明确失败，实际 %s：%s", out.Status, out.Note)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatal("源文件必须保留")
	}
}
