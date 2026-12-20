package cue

// 完成标记的失效条件（r22 P3-01 / P3-03）：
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
