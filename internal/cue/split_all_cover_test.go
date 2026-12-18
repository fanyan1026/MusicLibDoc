package cue

// SplitAll 是「整轨切分」的总入口，此前只有预检（checkSplitTargets）被覆盖，
// 真正的 FFmpeg 调用、中间态、续切、覆盖备份、取消与失败清理全靠人工点。
// 这里用一个假 ffmpeg（测试二进制自身 + 环境变量分派）把整条链路跑通，
// 不依赖本机装没装 ffmpeg。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
)

const fakeFFmpegEnv = "MLD_FAKE_FFMPEG"

// TestMain 让测试二进制在 MLD_FAKE_FFMPEG 非空时冒充 ffmpeg：
// 输出文件（.mldpart）时写一段字节，探测（-i 输入）时打印 Duration 行。
func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeFFmpegEnv); mode != "" {
		fakeFFmpegMain(mode)
	}
	os.Exit(m.Run())
}

func fakeFFmpegMain(mode string) {
	args := os.Args[1:]
	if len(args) == 0 {
		os.Exit(2)
	}
	last := args[len(args)-1]
	switch {
	case mode == "fail":
		if strings.Contains(last, "mldpart") {
			_ = os.WriteFile(last, []byte("半成品"), 0o644)
		}
		fmt.Fprintln(os.Stderr, "fake ffmpeg: 无法打开输出文件")
		os.Exit(1)
	case mode == "hang":
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case strings.Contains(last, "mldpart"):
		if err := os.WriteFile(last, []byte(strings.Repeat("f", 2048)), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	default:
		fmt.Fprintln(os.Stderr, "Duration: 00:03:20.00, start: 0.000000, bitrate: 1411 kb/s")
		os.Exit(0)
	}
}

// useFakeFFmpeg 把 MUSICLIB_FFMPEG 指向测试二进制并选定行为，返回可执行路径。
func useFakeFFmpeg(t *testing.T, mode string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("取测试二进制路径失败：%v", err)
	}
	t.Setenv(envkeys.MusicLibFFmpeg, exe)
	t.Setenv(fakeFFmpegEnv, mode)
}

// writeAudio 造一个能被 resolveAudio 认到的整轨文件。
func writeAudio(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func twoTrackSheet(file string) *Sheet {
	return &Sheet{Album: "专辑", Artist: "歌手", File: file, Tracks: []Track{
		{No: 1, Title: "第一首", Artist: "歌手", Start: 0, Duration: 100, indexed: true},
		{No: 2, Title: "第二首", Artist: "歌手", Start: 100, Duration: 0, indexed: true},
	}}
}

func partFiles(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, e := range ents {
		if strings.Contains(e.Name(), partSuffix) {
			out = append(out, e.Name())
		}
	}
	return out
}

// 基础形状检查：nil/空表、无输出目录、时间轴损坏都必须在动 ffmpeg 之前拒绝。
func TestSplitAllRejectsBadInput(t *testing.T) {
	if _, err := SplitAll(nil, t.TempDir(), SplitOptions{OutDir: t.TempDir()}); err == nil ||
		!strings.Contains(err.Error(), "没有可切的曲目") {
		t.Fatalf("nil 表应报没有曲目：%v", err)
	}
	if _, err := SplitAll(&Sheet{}, t.TempDir(), SplitOptions{OutDir: t.TempDir()}); err == nil {
		t.Fatalf("空轨道应报错：%v", err)
	}
	useFakeFFmpeg(t, "ok")
	dir := t.TempDir()
	audio := writeAudio(t, dir, "专辑.flac")
	if _, err := SplitAll(twoTrackSheet("专辑.flac"), dir, SplitOptions{Total: 200}); err == nil ||
		!strings.Contains(err.Error(), "没有指定输出目录") {
		t.Fatalf("缺 OutDir 应报错：%v", err)
	}
	// INDEX 跑到前面去了：ValidateTimeline 必须拦下。
	bad := &Sheet{File: "专辑.flac", Tracks: []Track{
		{No: 1, Title: "A", Start: 100, Duration: 50},
		{No: 2, Title: "B", Start: 10, Duration: 50},
	}}
	if _, err := SplitAll(bad, dir, SplitOptions{OutDir: t.TempDir(), Total: 200}); err == nil {
		t.Fatalf("时间轴倒序应报错：%v", err)
	}
	_ = audio
}

// 单 FILE 正常切分：两轨都要落盘，进度回调按轨计数，中间态不残留。
func TestSplitAllHappyPath(t *testing.T) {
	useFakeFFmpeg(t, "ok")
	dir := t.TempDir()
	writeAudio(t, dir, "专辑.flac")
	out := t.TempDir()
	var steps []string
	res, err := SplitAll(twoTrackSheet("专辑.flac"), dir, SplitOptions{
		OutDir: out, Total: 200,
		Progress: func(i, total int, msg string) { steps = append(steps, fmt.Sprintf("%d/%d %s", i, total, msg)) },
	})
	if err != nil {
		t.Fatalf("切分失败：%v", err)
	}
	if len(res) != 2 {
		t.Fatalf("应产出 2 个文件：%v", res)
	}
	for _, p := range res {
		st, serr := os.Stat(p)
		if serr != nil || st.Size() != 2048 {
			t.Fatalf("分轨未落盘或大小不对：%s %v", p, serr)
		}
	}
	if len(steps) != 2 || !strings.HasPrefix(steps[0], "1/2 ") || !strings.HasPrefix(steps[1], "2/2 ") {
		t.Fatalf("进度回调不对：%v", steps)
	}
	if left := partFiles(t, out); len(left) != 0 {
		t.Fatalf("不应残留中间态：%v", left)
	}
	if filepath.Base(res[0]) != "01 - 第一首.flac" {
		t.Fatalf("命名不一致：%s", filepath.Base(res[0]))
	}
}

// 续切：只有存在匹配完成标记的同名输出才跳过；标记缺失按冲突先备份再重切。
func TestSplitAllResumeSkipsExisting(t *testing.T) {
	dir := t.TempDir()
	writeAudio(t, dir, "专辑.flac")
	out := t.TempDir()
	// 第一遍：用 ok 假 ffmpeg 生成正式文件与完成标记。
	useFakeFFmpeg(t, "ok")
	if _, err := SplitAll(twoTrackSheet("专辑.flac"), dir, SplitOptions{OutDir: out, Total: 200}); err != nil {
		t.Fatalf("首遍切分失败：%v", err)
	}
	first := filepath.Join(out, "01 - 第一首.flac")
	if _, serr := os.Stat(doneMarkPath(first)); serr != nil {
		t.Fatalf("完成标记应已写入：%v", serr)
	}
	// 第二遍 Resume：标记匹配，第一轨跳过；若没跳过就会真去切，fail 模式会报错。
	var steps []string
	useFakeFFmpeg(t, "fail")
	_, err := SplitAll(twoTrackSheet("专辑.flac"), dir, SplitOptions{
		OutDir: out, Total: 200, Resume: true,
		Progress: func(i, total int, msg string) { steps = append(steps, msg) },
	})
	if err != nil {
		t.Fatalf("标记匹配的轨应被跳过，不应重切：%v", err)
	}
	if len(steps) != 2 || !strings.Contains(steps[0], "已存在，跳过") {
		t.Fatalf("第一轨应命中完成标记跳过：%v", steps)
	}
}

// 续切遇到没有完成标记的既有文件（无关文件/手工放入）：不能当成已完成，
// 会走备份 rename 窗口重切，而不是静默顶掉一个无法恢复的旧文件。
func TestSplitAllResumeBacksUpUnmarkedFile(t *testing.T) {
	useFakeFFmpeg(t, "ok")
	dir := t.TempDir()
	writeAudio(t, dir, "专辑.flac")
	out := t.TempDir()
	first := filepath.Join(out, "01 - 第一首.flac")
	if err := os.WriteFile(first, []byte(strings.Repeat("x", 5000)), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := SplitAll(twoTrackSheet("专辑.flac"), dir, SplitOptions{OutDir: out, Total: 200, Resume: true})
	if err != nil {
		t.Fatalf("无标记冲突应先备份再重切，不应报错：%v", err)
	}
	if len(res) != 2 {
		t.Fatalf("应切出两轨：%v", res)
	}
	// 旧文件未被当成完成而跳过：正式轨已被本次重切的新内容替换。
	st, serr := os.Stat(first)
	if serr != nil || st.Size() != 2048 {
		t.Fatalf("无标记旧文件应被重切替换为新内容：%v", serr)
	}
}

// 覆盖：旧文件先改名成备份，提交成功后再删；不能先删后写。
func TestSplitAllOverwriteKeepsBackupUntilCommit(t *testing.T) {
	useFakeFFmpeg(t, "ok")
	dir := t.TempDir()
	writeAudio(t, dir, "专辑.flac")
	out := t.TempDir()
	first := filepath.Join(out, "01 - 第一首.flac")
	if err := os.WriteFile(first, []byte("旧内容"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := SplitAll(twoTrackSheet("专辑.flac"), dir, SplitOptions{OutDir: out, Total: 200, Overwrite: true}); err != nil {
		t.Fatalf("覆盖切分失败：%v", err)
	}
	st, serr := os.Stat(first)
	if serr != nil || st.Size() != 2048 {
		t.Fatalf("覆盖后应是新内容：%v", serr)
	}
	ents, _ := os.ReadDir(out)
	for _, e := range ents {
		if strings.Contains(e.Name(), ".mldbak") {
			t.Fatalf("提交成功后备份应删除，实际残留 %s", e.Name())
		}
	}
}

// 同名目标是目录（手工建了 01 - 第一首.flac/）：必须拒绝，不能把目录 rename
// 成备份再删掉，否则非空目录会永久残留在隐藏备份名下。
func TestSplitAllRejectsDirectoryTarget(t *testing.T) {
	useFakeFFmpeg(t, "ok")
	dir := t.TempDir()
	writeAudio(t, dir, "专辑.flac")
	out := t.TempDir()
	target := filepath.Join(out, "01 - 第一首.flac")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := SplitAll(twoTrackSheet("专辑.flac"), dir, SplitOptions{OutDir: out, Total: 200, Overwrite: true})
	if err == nil {
		t.Fatal("同名目录目标必须拒绝，不能把目录当文件备份/覆盖")
	}
	if _, serr := os.Stat(target); serr != nil {
		t.Fatalf("目录目标不应被改名或删除：%v", serr)
	}
}

// ffmpeg 失败：必须清掉中间态并带出 stderr 片段，不能留下「看起来正常」的半成品。
func TestSplitAllRemovesPartOnFailure(t *testing.T) {
	useFakeFFmpeg(t, "fail")
	dir := t.TempDir()
	writeAudio(t, dir, "专辑.flac")
	out := t.TempDir()
	_, err := SplitAll(twoTrackSheet("专辑.flac"), dir, SplitOptions{OutDir: out, Total: 200})
	if err == nil || !strings.Contains(err.Error(), "转码失败") {
		t.Fatalf("应报转码失败：%v", err)
	}
	if !strings.Contains(err.Error(), "fake ffmpeg") {
		t.Fatalf("应带出 ffmpeg 的 stderr 片段：%v", err)
	}
	if left := partFiles(t, out); len(left) != 0 {
		t.Fatalf("失败后必须清掉中间态：%v", left)
	}
	if _, serr := os.Stat(filepath.Join(out, "01 - 第一首.flac")); serr == nil {
		t.Fatal("失败轨不能落成正式文件名")
	}
}

// 取消：中断在途 ffmpeg 并返回 ErrCancelled（调用方据此区分「失败」与「主动停」）。
func TestSplitAllCancelReturnsErrCancelled(t *testing.T) {
	useFakeFFmpeg(t, "hang")
	dir := t.TempDir()
	writeAudio(t, dir, "专辑.flac")
	out := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(300 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, err := SplitAll(twoTrackSheet("专辑.flac"), dir, SplitOptions{OutDir: out, Total: 200, Ctx: ctx})
	if !errors.Is(err, ErrCancelled) {
		t.Fatalf("取消后应返回 ErrCancelled：%v", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("取消没有打断在途 ffmpeg")
	}
}

// 最后一轨缺 Duration 时用总时长补（中间轨不许补，见下一条）。
func TestSplitAllFillsLastTrackWithoutDuration(t *testing.T) {
	useFakeFFmpeg(t, "ok")
	dir := t.TempDir()
	writeAudio(t, dir, "专辑.flac")
	sh := &Sheet{File: "专辑.flac", Tracks: []Track{
		{No: 1, Title: "第一首", Start: 0, Duration: 100, indexed: true},
		{No: 2, Title: "第二首", Start: 100, indexed: true}, // Duration 0 → 由总时长补
	}}
	out := t.TempDir()
	res, err := SplitAll(sh, dir, SplitOptions{OutDir: out, Total: 200})
	if err != nil {
		t.Fatalf("切分失败：%v", err)
	}
	if len(res) != 2 {
		t.Fatalf("应产出 2 个文件：%v", res)
	}
	if filepath.Base(res[1]) != "02 - 第二首.flac" {
		t.Fatalf("第二轨命名不对：%s", filepath.Base(res[1]))
	}
}

// 起点为负的轨在 ValidateTimeline 就被拦下（SplitAll 里那句 `t.Start < 0 → continue`
// 对通过校验的表是走不到的防御代码）。这里钉住「拒绝」这个对外行为。
func TestSplitAllRejectsNegativeStart(t *testing.T) {
	useFakeFFmpeg(t, "ok")
	dir := t.TempDir()
	writeAudio(t, dir, "专辑.flac")
	sh := &Sheet{File: "专辑.flac", Tracks: []Track{
		{No: 1, Title: "无效", Start: -1, Duration: 10, indexed: true},
		{No: 2, Title: "第一首", Start: 0, Duration: 100, indexed: true},
	}}
	_, err := SplitAll(sh, dir, SplitOptions{OutDir: t.TempDir(), Total: 200})
	if err == nil || !strings.Contains(err.Error(), "起点为负") {
		t.Fatalf("负起点应被时间轴校验拒绝：%v", err)
	}
}

// 中间轨缺终点不能拿总时长补（会吞掉后面所有轨），必须报错。
func TestSplitAllRejectsMidTrackWithoutEnd(t *testing.T) {
	useFakeFFmpeg(t, "ok")
	dir := t.TempDir()
	writeAudio(t, dir, "专辑.flac")
	sh := &Sheet{File: "专辑.flac", Tracks: []Track{
		{No: 1, Title: "A", Start: 0, indexed: true}, // 不是最后一轨却缺终点
		{No: 2, Title: "B", Start: 100, Duration: 50, indexed: true},
	}}
	_, err := SplitAll(sh, dir, SplitOptions{OutDir: t.TempDir(), Total: 200})
	if err == nil || !strings.Contains(err.Error(), "缺少有效的结束时间") {
		t.Fatalf("中间轨缺终点应报错：%v", err)
	}
}

// 多 FILE：每组用自己的音频，缺文件时不能回落到整轨（否则切出的内容全错）。
func TestSplitAllMultiFileRequiresGroupAudio(t *testing.T) {
	useFakeFFmpeg(t, "ok")
	dir := t.TempDir()
	writeAudio(t, dir, "cd1.flac")
	sh := &Sheet{Tracks: []Track{
		{No: 1, Title: "A", Start: 0, Duration: 100},
		{No: 2, Title: "B", Start: 0, Duration: 100},
	}, Groups: []Group{{File: "cd1.flac", Start: 0, Count: 1}, {File: "cd2.flac", Start: 1, Count: 1}}}
	if _, err := SplitAll(sh, dir, SplitOptions{OutDir: t.TempDir()}); err == nil ||
		!strings.Contains(err.Error(), "多 FILE cue 的音频文件缺失") {
		t.Fatalf("缺组音频应报错：%v", err)
	}

	// 两个组都在：各组按自己的文件切一次。
	writeAudio(t, dir, "cd2.flac")
	out := t.TempDir()
	res, err := SplitAll(sh, dir, SplitOptions{OutDir: out})
	if err != nil {
		t.Fatalf("多 FILE 切分失败：%v", err)
	}
	if len(res) != 2 {
		t.Fatalf("应产出 2 个文件：%v", res)
	}
}

// cue 里写的音频名在目录里对不上、也没有 Source 兜底时，必须明确报错。
func TestSplitAllMissingAudio(t *testing.T) {
	useFakeFFmpeg(t, "ok")
	dir := t.TempDir()
	_, err := SplitAll(&Sheet{File: "不存在.flac", Tracks: []Track{{No: 1, Title: "A", Start: 0, Duration: 100}}},
		dir, SplitOptions{OutDir: t.TempDir(), Total: 100})
	if err == nil || !strings.Contains(err.Error(), "找不到 cue 里写的音频文件") {
		t.Fatalf("缺音频应报错：%v", err)
	}
}
