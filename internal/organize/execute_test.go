package organize

// 执行层单测：用真实（极小的合法 WAV）文件验证落位行为，不依赖 ffmpeg。

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// makeWAV 生成一个 16bit/44.1k 单声道的最小合法 WAV。
func makeWAV(path string, seconds int) error {
	dataSize := 44100 * 2 * seconds
	buf := make([]byte, 0, 44+dataSize)

	put := func(s string) { buf = append(buf, []byte(s)...) }
	u32 := func(v uint32) {
		b := make([]byte, 4)
		binary.LittleEndian.PutUint32(b, v)
		buf = append(buf, b...)
	}
	u16 := func(v uint16) {
		b := make([]byte, 2)
		binary.LittleEndian.PutUint16(b, v)
		buf = append(buf, b...)
	}

	put("RIFF")
	u32(uint32(36 + dataSize))
	put("WAVE")
	put("fmt ")
	u32(16)
	u16(1)     // PCM
	u16(1)     // 单声道
	u32(44100) // 采样率
	u32(44100 * 2)
	u16(2)
	u16(16)
	put("data")
	u32(uint32(dataSize))
	buf = append(buf, make([]byte, dataSize)...)
	return os.WriteFile(path, buf, 0o644)
}

func testItem(root string) Item {
	return Item{
		Src:     filepath.Join(root, "inbox", "01 - 测试.wav"),
		DstDir:  filepath.Join(root, "lib", "歌手", "专辑"),
		Dst:     filepath.Join(root, "lib", "歌手", "专辑", "01 - 测试.wav"),
		DstName: "01 - 测试.wav",
	}
}

func TestExecutePlacesAndRemovesSource(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "inbox"), 0o755)
	it := testItem(root)
	if err := makeWAV(it.Src, 1); err != nil {
		t.Fatal(err)
	}

	out := ExecuteItem(it, ExecOptions{DeleteSource: true})
	if out.Status != ExecPlaced {
		t.Fatalf("应落位成功，实际 %s：%s", out.Status, out.Note)
	}
	if _, err := os.Stat(it.Dst); err != nil {
		t.Fatalf("目标文件不存在：%v", err)
	}
	if _, err := os.Stat(it.Src); !os.IsNotExist(err) {
		t.Fatalf("源文件应已删除，实际 err=%v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(it.DstDir, ".*.mld*")); len(left) > 0 {
		t.Fatalf("中间文件应已清理，实际残留 %v", left)
	}
}

func TestExecuteKeepsSourceWhenNotAsked(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "inbox"), 0o755)
	it := testItem(root)
	if err := makeWAV(it.Src, 1); err != nil {
		t.Fatal(err)
	}
	out := ExecuteItem(it, ExecOptions{DeleteSource: false})
	if out.Status != ExecPlaced {
		t.Fatalf("应落位成功：%s", out.Note)
	}
	if _, err := os.Stat(it.Src); err != nil {
		t.Fatalf("未要求删源时源必须保留：%v", err)
	}
}

func TestExecuteSkipsExistingTarget(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "inbox"), 0o755)
	it := testItem(root)
	if err := makeWAV(it.Src, 1); err != nil {
		t.Fatal(err)
	}
	// 目标已存在（内容随意）：执行必须跳过，且不能改动已有文件。
	os.MkdirAll(it.DstDir, 0o755)
	if err := os.WriteFile(it.Dst, []byte("already here"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(it.Dst)

	out := ExecuteItem(it, ExecOptions{DeleteSource: true})
	if out.Status != ExecSkipped {
		t.Fatalf("目标已存在时应跳过，实际 %s", out.Status)
	}
	after, _ := os.ReadFile(it.Dst)
	if string(after) != string(before) {
		t.Fatal("跳过时不应改动已有目标文件")
	}
	if _, err := os.Stat(it.Src); err != nil {
		t.Fatalf("跳过后源文件必须保留：%v", err)
	}
}

func TestExecuteSkipsConflictPlan(t *testing.T) {
	it := testItem(t.TempDir())
	it.Conflict = "exists"
	out := ExecuteItem(it, ExecOptions{DeleteSource: true})
	if out.Status != ExecSkipped {
		t.Fatalf("规划已判冲突时应跳过，实际 %s", out.Status)
	}
}

// 手动入库允许显式覆盖，但必须真的换掉旧文件并清理备份，不能留残件。
func TestExecuteOverwriteReplacesTarget(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "inbox", "歌.wav")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := makeWAV(src, 4); err != nil {
		t.Fatal(err)
	}
	dstDir := filepath.Join(dir, "library", "专辑")
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dstDir, "歌.wav")
	if err := makeWAV(dst, 1); err != nil { // 旧版本更小
		t.Fatal(err)
	}

	before, _ := os.Stat(dst)
	out := ExecuteItem(Item{Src: src, Dst: dst, DstDir: dstDir, DstName: filepath.Base(dst)},
		ExecOptions{DeleteSource: true, Overwrite: true})
	if out.Status != ExecPlaced {
		t.Fatalf("覆盖应成功，得到 %s：%s", out.Status, out.Note)
	}
	after, err := os.Stat(dst)
	if err != nil {
		t.Fatal("覆盖后目标文件不见了")
	}
	if after.Size() == before.Size() {
		t.Fatal("目标没有被替换，大小还是旧的")
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatal("删源打开时源文件应已删除")
	}
	ents, _ := os.ReadDir(dstDir)
	for _, e := range ents {
		if strings.Contains(e.Name(), ".mldbak") {
			t.Fatalf("备份残件没有清理：%s", e.Name())
		}
	}
}

// 提交发布期间源路径被外部替换成另一个 inode：已落位后删源前必须复核，
// 不能把刚换进来的新源文件删掉；结果仍是 placed，并留下明确备注。
func TestExecuteCommitKeepsReplacedSource(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "inbox", "歌.wav")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := makeWAV(src, 2); err != nil {
		t.Fatal(err)
	}
	dstDir := filepath.Join(dir, "library", "专辑")
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dstDir, "歌.wav")
	if err := makeWAV(dst, 1); err != nil {
		t.Fatal(err)
	}
	oldPublish := overwritePublish
	t.Cleanup(func() { overwritePublish = oldPublish })
	overwritePublish = func(part, target, backup string) error {
		if err := os.Remove(src); err != nil {
			return err
		}
		if err := os.WriteFile(src, []byte("replacement-source"), 0o644); err != nil {
			return err
		}
		return oldPublish(part, target, backup)
	}

	out := ExecuteItem(Item{Src: src, Dst: dst, DstDir: dstDir, DstName: filepath.Base(dst)},
		ExecOptions{DeleteSource: true, Overwrite: true})
	if out.Status != ExecPlaced {
		t.Fatalf("目标已发布应判 placed，实际 %s：%s", out.Status, out.Note)
	}
	if got, err := os.ReadFile(src); err != nil || string(got) != "replacement-source" {
		t.Fatalf("删源前复核发现被替换时必须保留新源文件：%q err=%v", got, err)
	}
	saw := false
	for _, n := range out.Notes {
		if n.Code == "organize_source_changed_kept" {
			saw = true
		}
	}
	if !saw {
		t.Fatalf("应记录源文件被替换的备注，实际 %+v", out.Notes)
	}
}

// 覆盖前备份不能使用固定 .歌名.mldbak.ext：用户自己恰好有同名文件时，
// 旧实现会无条件 os.Remove 把它删掉，崩溃后连唯一副本都没了。
func TestExecuteOverwriteKeepsUserBackupFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "inbox", "歌.wav")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := makeWAV(src, 4); err != nil {
		t.Fatal(err)
	}
	dstDir := filepath.Join(dir, "library", "专辑")
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dstDir, "歌.wav")
	if err := makeWAV(dst, 1); err != nil {
		t.Fatal(err)
	}
	userBackup := filepath.Join(dstDir, ".歌.mldbak.wav")
	if err := os.WriteFile(userBackup, []byte("用户自己的备份"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := ExecuteItem(Item{Src: src, Dst: dst, DstDir: dstDir, DstName: filepath.Base(dst)},
		ExecOptions{DeleteSource: true, Overwrite: true})
	if out.Status != ExecPlaced {
		t.Fatalf("覆盖应成功，得到 %s：%s", out.Status, out.Note)
	}
	if _, err := os.Stat(userBackup); err != nil {
		t.Fatalf("用户已有的同名 .mldbak 文件被删掉：%v", err)
	}
}

// 预览要把「能入库」和「需先修正」分开数：用户拿这个数字决定是自己先改标签，还是直接跑。
func TestSummarizeTiers(t *testing.T) {
	items := []Item{
		{Conflict: ""},
		{Conflict: "", Notes: []string{"标签无音轨号"}},
		{Conflict: "", Notes: []string{"标签无专辑，取自目录名", "标签无年份"}},
		{Conflict: "unknown", Blocked: true},
		{Conflict: "exists"},
		{Conflict: "dup"},
	}
	s := Summarize(items)
	if s.Total != 6 || s.Ready != 1 || s.Warned != 2 || s.Uncertain != 1 || s.Conflicts != 2 {
		t.Fatalf("分级统计不对：total=%d ready=%d warned=%d uncertain=%d conflicts=%d",
			s.Total, s.Ready, s.Warned, s.Uncertain, s.Conflicts)
	}
}

func TestExecuteFailsOnUnreadableCopy(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "inbox"), 0o755)
	it := testItem(root)
	// 不是合法音频：复制能成功，但校验必须把它挡下来，并且不留残渣。
	if err := os.WriteFile(it.Src, []byte("not an audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := ExecuteItem(it, ExecOptions{})
	if out.Status != ExecFailed {
		t.Fatalf("读不出音频时应失败，实际 %s：%s", out.Status, out.Note)
	}
	if _, err := os.Stat(it.Dst); !os.IsNotExist(err) {
		t.Fatal("校验失败时目标不能存在")
	}
	if left, _ := filepath.Glob(filepath.Join(it.DstDir, ".*.mld*")); len(left) > 0 {
		t.Fatalf("校验失败时中间文件必须清理，实际残留 %v", left)
	}
	if _, err := os.Stat(it.Src); err != nil {
		t.Fatal("失败时源文件必须保留")
	}
}
