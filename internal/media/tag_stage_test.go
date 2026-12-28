package media

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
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

// 硬链接 staging 在写入中途失败但未改动原件（如损坏 MP3 校验失败）时，
// 属于普通写入失败，不应记成“疑似原地改写”的 500 异常审计。
func TestWriteTagsSkipsAuditForUnchangedStagingOnError(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", cfgDir)
	store.InitPathsForTest()
	audio := filepath.Join(t.TempDir(), "broken.mp3")
	if err := os.WriteFile(audio, []byte("ID3\x03\x00\x00\x7f\x7f\x7f\x7f"), 0o644); err != nil {
		t.Fatal(err)
	}
	lyrics := "lyric line"
	if err := WriteAudioTagsWithCover(audio, map[string]string{"title": "new"}, nil, &lyrics, false); err == nil {
		t.Fatal("损坏 MP3 写标签应失败")
	}
	if hasSharedStagingAudit() {
		t.Fatalf("普通写入失败且原件未变化时不应记录异常审计；entries=%+v", store.ListAudit(50))
	}
}

func hasSharedStagingAudit() bool {
	for _, e := range store.ListAudit(50) {
		if e.ActionCode == "tag_write_staging_shared" {
			return true
		}
	}
	return false
}

// 只有 staging 仍与原文件共享、且原件元数据已经变化（疑似原位改写）才记审计；
// Stat 失败等无法判定状态只记日志，不产生异常审计。
func TestAuditSharedStagingReportsOnlyOnChangedMetadata(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", cfgDir)
	store.InitPathsForTest()
	dir := t.TempDir()
	orig := makeFakeAudio(t, dir)
	staging, cleanup, err := stageAudioFile(orig)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if !stagingSharesOriginal(staging, orig) {
		t.Skip("当前临时目录不支持硬链接 staging，跳过共享 inode 场景")
	}
	before, err := os.Stat(orig)
	if err != nil {
		t.Fatal(err)
	}
	committed := false
	auditSharedStaging(filepath.Join(dir, "gone-staging"), orig, before, &committed)
	auditSharedStaging(staging, orig, before, &committed)
	if hasSharedStagingAudit() {
		t.Fatal("未改动原件或状态无法判定时不应记异常审计")
	}
	if err := os.WriteFile(staging, []byte("in-place-mutated-longer"), 0o644); err != nil { // #nosec G306 -- 测试临时文件
		t.Fatal(err)
	}
	auditSharedStaging(staging, orig, before, &committed)
	if !hasSharedStagingAudit() {
		t.Fatal("staging 仍共享且原件元数据已变化时应记录审计事件")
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

func TestStageAudioFileSweepsStaleWriteTemps(t *testing.T) {
	dir := t.TempDir()
	orig := makeFakeAudio(t, dir)
	old := time.Now().Add(-store.TxSweepMaxAge - time.Minute)
	stale := []string{
		".ldtag-old.flac",
		".ldtmp-old",
		".mldpublish-old",
		".mldmove-old",
		".song.mldtmp.flac",
		".song.mltx-0123456789ab",
	}
	for _, name := range stale {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("stale"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	keep := []string{".song.mldbak-abc.flac", ".song.mldpart-abc.flac"}
	for _, name := range keep {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	fresh := filepath.Join(dir, ".ldtag-fresh.flac")
	if err := os.WriteFile(fresh, []byte("fresh"), 0o600); err != nil {
		t.Fatal(err)
	}

	staging, cleanup, err := stageAudioFile(orig)
	if err != nil {
		t.Fatalf("stageAudioFile: %v", err)
	}
	defer cleanup()
	if staging == "" {
		t.Fatal("应创建 staging 文件")
	}
	for _, name := range stale {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("超龄临时文件应被清扫: %s err=%v", name, err)
		}
	}
	for _, name := range append(keep, filepath.Base(fresh)) {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("受保护或未超龄文件不应被清扫: %s err=%v", name, err)
		}
	}
}

// 原文件 mtime 很旧时，硬链接 staging 也会继承旧 mtime；同目录再次 staging
// 触发清扫时不能误删仍在使用的 staging。
func TestStageAudioFileKeepsActiveHardlinkStagingWithOldSourceMtime(t *testing.T) {
	store.ResetWriteTempSweepGateForTest()
	t.Cleanup(store.ResetWriteTempSweepGateForTest)
	dir := t.TempDir()
	old := time.Now().Add(-store.TxSweepMaxAge - time.Hour)
	origA := filepath.Join(dir, "a.flac")
	origB := filepath.Join(dir, "b.flac")
	for _, p := range []string{origA, origB} {
		if err := os.WriteFile(p, []byte("audio"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	stagingA, cleanupA, err := stageAudioFile(origA)
	if err != nil {
		t.Fatalf("stageAudioFile A: %v", err)
	}
	defer cleanupA()
	if !stagingSharesOriginal(stagingA, origA) {
		t.Fatal("测试前置：staging A 应为硬链接并继承原文件旧 mtime")
	}

	// 放入一个超龄临时文件，并重置节流门，确保第二次 staging 真正触发清扫。
	stale := filepath.Join(dir, ".ldtmp-sweep-proof.flac")
	if err := os.WriteFile(stale, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	store.ResetWriteTempSweepGateForTest()

	stagingB, cleanupB, err := stageAudioFile(origB)
	if err != nil {
		t.Fatalf("stageAudioFile B: %v", err)
	}
	defer cleanupB()
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("第二次 staging 应触发清扫并删除超龄临时文件：%v", err)
	}
	if _, err := os.Stat(stagingA); err != nil {
		t.Fatalf("同目录并发 staging 不应误删活动 staging A：%v", err)
	}
	if stagingB == stagingA {
		t.Fatal("两次 staging 不应使用同一路径")
	}
}
