package cue

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseMultiFileGroups(t *testing.T) {
	sh, err := Parse(`PERFORMER "某乐队"
TITLE "示例专辑"
REM GENRE Rock
REM DATE 2003
FILE "01 - 第一首.mp3" MP3
  TRACK 01 AUDIO
    TITLE "第一首"
    PERFORMER "某乐队"
    INDEX 01 00:00:00
FILE "02 - 第二首.mp3" MP3
  TRACK 02 AUDIO
    TITLE "第二首"
    INDEX 01 00:00:00
FILE "03 - 第三首.mp3" MP3
  TRACK 03 AUDIO
    TITLE "第三首"
    INDEX 01 00:00:00
`)
	if err != nil {
		t.Fatal(err)
	}
	if !sh.MultiFile() {
		t.Fatal("三个 FILE 应当判成多 FILE")
	}
	if len(sh.Groups) != 3 {
		t.Fatalf("分组数 = %d，想要 3", len(sh.Groups))
	}
	for i, g := range sh.Groups {
		if g.Count != 1 || g.Start != i {
			t.Fatalf("组 %d = %+v，想要 Start=%d Count=1", i, g, i)
		}
	}
	if len(sh.Tracks) != 3 || sh.Tracks[2].Title != "第三首" {
		t.Fatalf("轨解析不对：%+v", sh.Tracks)
	}
	// 多 FILE 时每轨都是文件开头，不能把下一轨起点当上一轨的终点。
	if sh.Tracks[0].End != 0 || sh.Tracks[1].End != 0 {
		t.Fatalf("跨文件算了终点：%+v", sh.Tracks)
	}
	if sh.Album != "示例专辑" || sh.Genre != "Rock" || sh.Date != "2003" {
		t.Fatalf("专辑级标签丢了：%+v", sh)
	}
	if got := sh.GroupAudio(1); got != "02 - 第二首.mp3" {
		t.Fatalf("GroupAudio(1) = %q", got)
	}
}

// 多 FILE 的 cue 里某组音频缺失时，不允许回落到整轨音频：那会拿错误的
// 文件切出一批「看起来成功」的歌，标签和时长全对不上还不报错。
func TestGroupAudioPathDoesNotFallbackOnMultiFile(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "01 - 第一首.mp3")
	if err := os.WriteFile(first, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := groupAudioPath(dir, "01 - 第一首.mp3", true, filepath.Join(dir, "整轨.flac")); err != nil || got != first {
		t.Fatalf("存在的分组文件应正常返回：got=%q err=%v", got, err)
	}
	if _, err := groupAudioPath(dir, "02 - 缺失.mp3", true, filepath.Join(dir, "整轨.flac")); err == nil {
		t.Fatal("多 FILE 分组文件缺失时必须报错，不能回落到整轨")
	}
	// 单 FILE 的 cue 仍允许用调用方已经找到的整轨路径兜底。
	if got, err := groupAudioPath(dir, "名字对不上.flac", false, filepath.Join(dir, "整轨.flac")); err != nil || got == "" {
		t.Fatalf("单 FILE 应回落到整轨：got=%q err=%v", got, err)
	}
	// 但兜底路径本身也必须落在 cue 所在目录内，不能拿库外路径直接喂给 ffmpeg。
	if _, err := groupAudioPath(dir, "名字对不上.flac", false, filepath.Join(t.TempDir(), "整轨.flac")); err == nil {
		t.Fatal("单 FILE 的回落路径在 cue 目录外时必须拒绝")
	}
}

func TestParseSingleFileStaysOneGroup(t *testing.T) {
	sh, err := Parse(`FILE "整轨.flac" WAVE
  TRACK 01 AUDIO
    INDEX 01 00:00:00
  TRACK 02 AUDIO
    INDEX 01 03:10:00
  TRACK 03 AUDIO
    INDEX 01 06:20:00
`)
	if err != nil {
		t.Fatal(err)
	}
	if sh.MultiFile() {
		t.Fatal("单 FILE 不该判成多 FILE")
	}
	if len(sh.Groups) != 1 || sh.Groups[0].Count != 3 {
		t.Fatalf("分组 = %+v", sh.Groups)
	}
	if sh.Tracks[0].End <= 0 {
		t.Fatal("单 FILE 的终点应按下一轨起点算")
	}
}

func ffMakeTrack(t *testing.T, path, title string) {
	t.Helper()
	err := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-f", "lavfi",
		"-i", "sine=frequency=440:duration=1", "-metadata", "title="+title,
		"-metadata", "artist=旧艺人", path).Run()
	if err != nil {
		t.Skip("没有 ffmpeg，跳过")
	}
}

func probeTitle(t *testing.T, path string) string {
	t.Helper()
	out, err := exec.Command("ffprobe", "-v", "error", "-show_entries",
		"format_tags=title", "-of", "default=nw=1:nk=1", path).Output()
	if err != nil {
		t.Fatalf("读标签失败：%v", err)
	}
	return strings.TrimSpace(string(out))
}

// 整轨写法（一个 FILE 多轨）逐轨返回失败时也要调用 Progress，进度不能停在 0/N。
func TestTagAndRenameWholeCueReportsProgress(t *testing.T) {
	dir := t.TempDir()
	sh := &Sheet{File: "whole.flac", Tracks: []Track{{No: 1, Title: "A"}, {No: 2, Title: "B"}, {No: 3, Title: "C"}}}
	steps := []int{}
	res, err := TagAndRename(sh, dir, TagOptions{
		Progress: func(i, total int, msg string) {
			if total != 3 {
				t.Errorf("total=%d，应为 3", total)
			}
			steps = append(steps, i)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 3 || len(steps) != 3 || steps[0] != 1 || steps[2] != 3 {
		t.Fatalf("整轨 cue 失败也应逐轨推进进度：res=%d steps=%v", len(res), steps)
	}
	for _, r := range res {
		if r.Err == "" {
			t.Fatalf("整轨 cue 每轨应返回需先分割的失败：%+v", r)
		}
	}
}

func TestTagAndRenameMultiFile(t *testing.T) {
	dir := t.TempDir()
	names := []string{"a.mp3", "b.mp3", "c.mp3"}
	for i, n := range names {
		ffMakeTrack(t, filepath.Join(dir, n), "旧标题"+string(rune('1'+i)))
	}
	cueText := `PERFORMER "新艺人"
TITLE "新专辑"
REM DATE 2003
REM GENRE Pop
FILE "a.mp3" MP3
  TRACK 01 AUDIO
    TITLE "第一首"
FILE "b.mp3" MP3
  TRACK 02 AUDIO
    TITLE "第二首"
FILE "c.mp3" MP3
  TRACK 03 AUDIO
    TITLE "第三首"
`
	if err := os.WriteFile(filepath.Join(dir, "album.cue"), []byte(cueText), 0o644); err != nil {
		t.Fatal(err)
	}
	sh, err := ParseFile(filepath.Join(dir, "album.cue"))
	if err != nil {
		t.Fatal(err)
	}
	res, err := TagAndRename(sh, dir, TagOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 3 {
		t.Fatalf("处理 %d 轨，想要 3", len(res))
	}
	for i, r := range res {
		if r.Err != "" {
			t.Fatalf("第 %d 轨失败：%s", r.No, r.Err)
		}
		if !strings.HasPrefix(filepath.Base(r.New), "0"+string(rune('1'+i))+" - ") {
			t.Fatalf("第 %d 轨没按「曲号 - 歌名」改名：%s", i+1, r.New)
		}
		if !strings.HasSuffix(r.New, ".mp3") {
			t.Fatalf("扩展名被改了：%s", r.New)
		}
		if got := probeTitle(t, r.New); got != sh.Tracks[i].Title {
			t.Fatalf("第 %d 轨标题 = %q，想要 %q", i+1, got, sh.Tracks[i].Title)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "01 - 第一首.mp3")); err != nil {
		t.Fatalf("改名后的文件不存在：%v", err)
	}
}

func TestResolveAudioRejectsEscapes(t *testing.T) {
	dir := t.TempDir()
	outer := filepath.Join(filepath.Dir(dir), "outside.flac")
	if err := os.WriteFile(outer, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"../outside.flac", ".." + string(os.PathSeparator) + "outside.flac", outer, "/etc/passwd"} {
		if got := resolveAudio(dir, want); got != "" {
			t.Fatalf("FILE=%q 解析出了越界路径：%s", want, got)
		}
	}
	inside := filepath.Join(dir, "a.flac")
	if err := os.WriteFile(inside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := resolveAudio(dir, "a.flac"); got != inside {
		t.Fatalf("同目录文件应当识别：%q", got)
	}
}

// 目录内软链指向库外音频时必须拒绝：CUE 的 FILE 是外部文本，
// 不能让同目录软链成为读写库外文件的跳板。
func TestResolveAudioRejectsSymlinkEscape(t *testing.T) {
	dir := t.TempDir()
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "outside.flac")
	if err := os.WriteFile(outside, []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "evil.flac")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("当前环境无法创建软链：%v", err)
	}
	if got := resolveAudio(dir, "evil.flac"); got != "" {
		t.Fatalf("指向库外的软链不应被解析：%q", got)
	}
	sh := &Sheet{File: "evil.flac", Tracks: []Track{{No: 1, Title: "A", indexed: true}}}
	if _, err := TagAndRename(sh, dir, TagOptions{}); err == nil {
		t.Fatal("补标签不应通过库外软链成功")
	}
	if b, err := os.ReadFile(outside); err != nil || string(b) != "outside" {
		t.Fatalf("库外文件不应被改写：%q err=%v", string(b), err)
	}
}

func TestTagAndRenameSurvivesSecondRun(t *testing.T) {
	dir := t.TempDir()
	for i, n := range []string{"a.mp3", "b.mp3"} {
		ffMakeTrack(t, filepath.Join(dir, n), "旧"+string(rune('1'+i)))
	}
	cueText := `PERFORMER "专辑艺人"
TITLE "专辑"
FILE "a.mp3" MP3
  TRACK 01 AUDIO
    TITLE "第一首"
FILE "b.mp3" MP3
  TRACK 02 AUDIO
    TITLE "第二首"
`
	if err := os.WriteFile(filepath.Join(dir, "x.cue"), []byte(cueText), 0o644); err != nil {
		t.Fatal(err)
	}
	sh, err := ParseFile(filepath.Join(dir, "x.cue"))
	if err != nil {
		t.Fatal(err)
	}
	for run := 1; run <= 2; run++ {
		res, err := TagAndRename(sh, dir, TagOptions{})
		if err != nil {
			t.Fatalf("第 %d 次跑失败：%v", run, err)
		}
		for _, r := range res {
			if r.Err != "" {
				t.Fatalf("第 %d 次第 %d 轨失败：%s", run, r.No, r.Err)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "02 - 第二首.mp3")); err != nil {
		t.Fatalf("第二次跑之后文件丢失：%v", err)
	}
}
