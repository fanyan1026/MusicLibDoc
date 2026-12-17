package media

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

// makeFakeAudio 造一个占位“音频”文件，仅用于验证 staging 的 inode 关系。
func makeFakeAudio(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "fake.flac")
	if err := os.WriteFile(p, []byte("fake-audio-body"), 0o644); err != nil {
		t.Fatalf("写测试文件失败: %v", err)
	}
	return p
}

// 正常路径：硬链接造 staging 后两者同 inode；库“另建+改名”完成后 staging 独立，
// 提交检查放行，原文件内容保持写入前的样子（只是被改名顶替前的旧内容）。
func TestStagingSeparatesAfterRewrite(t *testing.T) {
	dir := t.TempDir()
	orig := makeFakeAudio(t, dir)
	staging, cleanup, err := stageAudioFile(orig)
	if err != nil {
		t.Fatalf("stageAudioFile: %v", err)
	}
	defer cleanup()

	if !stagingSharesOriginal(staging, orig) {
		t.Fatal("硬链接 staging 在改写前应与原文件同一份数据")
	}
	if err := writeAtomicStream(staging, func(w io.Writer) error {
		_, werr := w.Write([]byte("fake-audio-body+tag"))
		return werr
	}); err != nil {
		t.Fatalf("模拟库改写失败: %v", err)
	}
	if stagingSharesOriginal(staging, orig) {
		t.Fatal("改写后 staging 应已独立，检查必须放行")
	}
	got, err := os.ReadFile(orig) // #nosec G304 -- 测试临时文件
	if err != nil {
		t.Fatalf("读原文件失败: %v", err)
	}
	if string(got) != "fake-audio-body" {
		t.Fatalf("改写 staging 不应影响原文件，实际内容 %q", string(got))
	}
}

// 危险路径：某个实现改成原地写 staging（硬链接共享 inode），原文件会被一起改掉，
// 提交检查必须报“仍是同一份数据”。
func TestStagingInPlaceDetection(t *testing.T) {
	dir := t.TempDir()
	orig := makeFakeAudio(t, dir)
	staging, cleanup, err := stageAudioFile(orig)
	if err != nil {
		t.Fatalf("stageAudioFile: %v", err)
	}
	defer cleanup()

	// 原地截断写，模拟“不做临时文件、直接改”的行为。
	if err := os.WriteFile(staging, []byte("in-place-broken"), 0o644); err != nil { // #nosec G306 -- 测试临时文件
		t.Fatalf("原地写失败: %v", err)
	}
	if !stagingSharesOriginal(staging, orig) {
		t.Fatal("原地写之后 inode 仍相同，检查必须拦住")
	}
	got, _ := os.ReadFile(orig) // #nosec G304 -- 测试临时文件
	if string(got) != "in-place-broken" {
		t.Fatalf("原地写应联动改掉原文件（这说明该检查的必要性），实际 %q", string(got))
	}
}

// MUSICLIB_TAG_STAGE_COPY=1 时 staging 直接整份复制，一开始就独立。
func TestForceStageCopySeparatesImmediately(t *testing.T) {
	t.Setenv("MUSICLIB_TAG_STAGE_COPY", "1")
	dir := t.TempDir()
	orig := makeFakeAudio(t, dir)
	staging, cleanup, err := stageAudioFile(orig)
	if err != nil {
		t.Fatalf("stageAudioFile: %v", err)
	}
	defer cleanup()

	if stagingSharesOriginal(staging, orig) {
		t.Fatal("强制复制模式下 staging 不应与原文件共享 inode")
	}
	got, err := os.ReadFile(staging) // #nosec G304 -- 测试临时文件
	if err != nil {
		t.Fatalf("读 staging 失败: %v", err)
	}
	if string(got) != "fake-audio-body" {
		t.Fatalf("复制内容应等同原文件，实际 %q", string(got))
	}
}
