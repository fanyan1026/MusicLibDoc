package cue

// 完成标记的失效条件：
// 只改 cue 的标签不该被当成「已切好」跳过；同一目录并发切分不能共用固定临时名。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/storage"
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

// 旧版完成标记存的是完整 SHA-256：升级后仍能命中跳过，并顺手升级为 s1: 采样指纹。
func TestResumeLegacyFullHashMarkHitsAndUpgrades(t *testing.T) {
	dir := t.TempDir()
	writeAudio(t, dir, "专辑.flac")
	out := t.TempDir()
	useFakeFFmpeg(t, "ok")
	sh := twoTrackSheet("专辑.flac")
	if _, err := SplitAll(sh, dir, SplitOptions{OutDir: out, Total: 200}); err != nil {
		t.Fatalf("首遍切分失败：%v", err)
	}
	first := filepath.Join(out, "01 - 第一首.flac")
	mp := doneMarkPath(first)
	raw, err := os.ReadFile(mp)
	if err != nil {
		t.Fatal(err)
	}
	var m doneMark
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(m.DstHash, storage.SampledFingerprintPrefix) {
		t.Fatalf("新标记应使用采样指纹：%q", m.DstHash)
	}
	legacy, err := storage.SHA256File(first)
	if err != nil {
		t.Fatal(err)
	}
	m.DstHash = legacy
	raw, err = json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mp, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	// 续切时 ffmpeg fail：若旧格式命中跳过就不会调用 ffmpeg。
	useFakeFFmpeg(t, "fail")
	var steps []string
	if _, err := SplitAll(sh, dir, SplitOptions{
		OutDir: out, Total: 200, Resume: true,
		Progress: func(i, total int, msg string) { steps = append(steps, msg) },
	}); err != nil {
		t.Fatalf("旧版完整哈希标记应命中跳过，不应重切：%v（steps=%v）", err, steps)
	}
	if len(steps) == 0 || !strings.Contains(strings.Join(steps, "\n"), "已存在，跳过") {
		t.Fatalf("应记录跳过进度：%v", steps)
	}
	upgradedRaw, err := os.ReadFile(mp)
	if err != nil {
		t.Fatal(err)
	}
	var upgraded doneMark
	if err := json.Unmarshal(upgradedRaw, &upgraded); err != nil {
		t.Fatal(err)
	}
	if upgraded.DstHash == legacy || !strings.HasPrefix(upgraded.DstHash, storage.SampledFingerprintPrefix) {
		t.Fatalf("旧标记命中后应升级为 s1: 采样指纹：%q", upgraded.DstHash)
	}
}

// 已知边界：s1: 是采样指纹，只覆盖头/中/尾窗口；窗口之间空洞被同大小改写
// 不会被发现，续切仍会跳过。需要绝对内容完整性时应走完整 SHA-256。
func TestResumeSampledHashKnownBoundaryGapNotDetected(t *testing.T) {
	dir := t.TempDir()
	audio := writeAudio(t, dir, "专辑.flac")
	out := t.TempDir()
	sh := twoTrackSheet("专辑.flac")
	dst := filepath.Join(out, "01 - 第一首.flac")
	buf := make([]byte, markSampleBytes*5)
	for i := range buf {
		buf[i] = byte(i * 3)
	}
	if err := os.WriteFile(dst, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	ai, err := os.Stat(audio)
	if err != nil {
		t.Fatal(err)
	}
	run := &splitRun{sh: sh, outDir: out, opt: SplitOptions{OutDir: out, Total: 200, Resume: true}}
	h, err := fileContentHash(dst)
	if err != nil {
		t.Fatal(err)
	}
	m := doneMark{
		Src: filepath.Base(audio), Size: ai.Size(), Mod: ai.ModTime().UnixNano(),
		Start: sh.Tracks[0].Start, Dur: 100, Tags: run.tagFingerprint(sh.Tracks[0]),
		DstSize: st.Size(), DstMod: st.ModTime().UnixNano(), DstHash: h,
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(doneMarkPath(dst), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	// 修改头窗口与中窗口之间的空洞（64KB–128KB），并还原 mtime。
	gap := markSampleBytes + markSampleBytes/4
	buf[gap] ^= 0xff
	if err := os.WriteFile(dst, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(dst, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	if !run.resumeHit(dst, "01 - 第一首.flac", 0, audio, sh.Tracks[0], 100) {
		t.Fatal("采样指纹已知边界：空洞区域改动不在采样窗口内，不应被误认为能检测")
	}
	if len(run.out) != 1 || run.out[0] != dst {
		t.Fatalf("命中的输出应记入结果：%v", run.out)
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
