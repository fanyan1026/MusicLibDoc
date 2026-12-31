package cue

// 完成标记的失效条件：
// 只改 cue 的标签不该被当成「已切好」跳过；同一目录并发切分不能共用固定临时名。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 改了专辑标签后（源音频、时间轴都没变）必须重切，不能按旧标记跳过。
func TestResumeRecutsWhenCueTagsChanged(t *testing.T) {
	dir := t.TempDir()
	writeAudio(t, dir, "专辑.flac")
	out := t.TempDir()
	useFakeFFmpeg(t, "ok")
	if _, err := SplitAll(twoTrackSheet("专辑.flac"), dir, SplitOptions{OutDir: out, Total: 200}); err != nil {
		t.Fatalf("首遍切分失败：%v", err)
	}
	// 改专辑名与流派：标签指纹失配，续切必须重切（fail 模式真去切就会报错）。
	sh := twoTrackSheet("专辑.flac")
	sh.Album = "改过的专辑"
	sh.Genre = "Rock"
	useFakeFFmpeg(t, "fail")
	var steps []string
	_, err := SplitAll(sh, dir, SplitOptions{
		OutDir: out, Total: 200, Resume: true,
		Progress: func(i, total int, msg string) { steps = append(steps, msg) },
	})
	if err == nil {
		t.Fatal("标签变了仍按旧标记跳过，应该重切")
	}
	for _, m := range steps {
		if strings.Contains(m, "已存在，跳过") {
			t.Fatalf("标签变了的轨不该被跳过：%v", steps)
		}
	}
}

// 目标输出被外部改写成同样大小、甚至把 mtime 改回原值，也必须靠内容哈希失配重切。
func TestResumeRecutsWhenTargetContentTampered(t *testing.T) {
	dir := t.TempDir()
	writeAudio(t, dir, "专辑.flac")
	out := t.TempDir()
	useFakeFFmpeg(t, "ok")
	if _, err := SplitAll(twoTrackSheet("专辑.flac"), dir, SplitOptions{OutDir: out, Total: 200}); err != nil {
		t.Fatalf("首遍切分失败：%v", err)
	}
	first := filepath.Join(out, "01 - 第一首.flac")
	st, err := os.Stat(first)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) == 0 {
		t.Fatal("假 ffmpeg 应生成非空输出")
	}
	b[0] ^= 0xff
	if err := os.WriteFile(first, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(first, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	useFakeFFmpeg(t, "fail")
	var steps []string
	_, err = SplitAll(twoTrackSheet("专辑.flac"), dir, SplitOptions{
		OutDir: out, Total: 200, Resume: true,
		Progress: func(i, total int, msg string) { steps = append(steps, msg) },
	})
	if err == nil {
		t.Fatal("目标内容被篡改仍被当成已完成跳过")
	}
	for _, m := range steps {
		if strings.Contains(m, "已存在，跳过") {
			t.Fatalf("内容失配的轨不应跳过：%v", steps)
		}
	}
}

// 大文件只采样头/中/尾，但任一样本区域被同大小篡改都必须改变指纹。
func TestContentFingerprintDetectsHeadMiddleAndTailTamper(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "s.flac")
	buf := make([]byte, markSampleBytes*5)
	for i := range buf {
		buf[i] = byte(i * 7)
	}
	if err := os.WriteFile(p, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	base, err := fileContentHash(p)
	if err != nil || !strings.HasPrefix(base, "s1:") {
		t.Fatalf("指纹计算失败：%q %v", base, err)
	}
	// 未变化时指纹稳定。
	if again, err := fileContentHash(p); err != nil || again != base {
		t.Fatalf("未修改时指纹应稳定：%q %v", again, err)
	}
	for name, idx := range map[string]int{
		"头": 0,
		"中": len(buf) / 2,
		"尾": len(buf) - 1,
	} {
		orig := buf[idx]
		buf[idx] ^= 0xff
		if err := os.WriteFile(p, buf, 0o644); err != nil {
			t.Fatal(err)
		}
		if got, err := fileContentHash(p); err != nil || got == base {
			t.Fatalf("%s部篡改后指纹应变化：%q %v", name, got, err)
		}
		buf[idx] = orig
	}
}

// 完成标记的临时文件必须是唯一名：固定 ".tmp" 在并发下会互相截断。
func TestDoneMarkTempNameUnique(t *testing.T) {
	dir := t.TempDir()
	audio := writeAudio(t, dir, "专辑.flac")
	out := t.TempDir()
	useFakeFFmpeg(t, "ok")
	sh := twoTrackSheet("专辑.flac")
	run := &splitRun{sh: sh, outDir: out, opt: SplitOptions{OutDir: out, Total: 200}}
	dst := filepath.Join(out, "01 - 第一首.flac")
	if err := os.WriteFile(dst, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run.writeDoneMark(dst, audio, sh.Tracks[0], 100); err != nil {
		t.Fatalf("写标记失败：%v", err)
	}
	// 标记目录里不应留下任何临时文件。
	ents, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("临时标记没清掉：%s", e.Name())
		}
	}
}
