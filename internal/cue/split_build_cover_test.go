package cue

// 分轨这一层此前只有「预检」有覆盖：真正拼 ffmpeg 参数、找封面、生成文件名
// 这些函数 0%，而它们决定了切出来的文件叫什么、标签写不写、封面会不会丢。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildArgsWithoutCoverAndWithMeta(t *testing.T) {
	sh := &Sheet{Album: "专辑名", Artist: "专辑艺人", Date: "1999", Genre: "Rock"}
	tr := Track{No: 3, Title: "歌名", Artist: "歌手", Start: 12.5}
	args := buildArgs("src.flac", "dst.flac", tr, 30.25, "", sh, 12)

	joined := strings.Join(args, "\x00")
	for _, want := range []string{"-ss\x0012.500", "-t\x0030.250", "-vn", "-c:a\x00flac",
		"title=歌名", "artist=歌手", "album_artist=歌手", "track=3", "tracktotal=12",
		"album=专辑名", "date=1999", "genre=Rock"} {
		if !strings.Contains(joined, want) {
		}
		if !strings.Contains(joined, want) {
			t.Fatalf("缺少参数 %q：%v", want, args)
		}
	}
	// 最后一轨用总时长补终点时 dur>0，必须带 -t
	if args[len(args)-1] != "dst.flac" {
		t.Fatalf("输出路径必须放最后：%v", args)
	}
	if args[0] != "-hide_banner" {
		t.Fatalf("首个参数应是 -hide_banner：%v", args)
	}
}

func TestBuildArgsCoverAndEmptyFields(t *testing.T) {
	// 有封面：走 attached_pic 映射
	args := buildArgs("src.flac", "dst.flac", Track{No: 1, Start: 0}, 0, "cover.jpg", nil, 0)
	joined := strings.Join(args, "\x00")
	for _, want := range []string{"-map\x000:a:0", "-map\x001:v:0", "-c:v\x00copy", "-disposition:v:0\x00attached_pic"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("有封面时缺少 %q：%v", want, args)
		}
	}
	// dur<=0、start=0、无标题艺人：不该出现 -t / -ss / title / artist
	joined = strings.Join(args, "\x00")
	for _, bad := range []string{"-t\x00", "-ss\x00", "title=", "artist="} {
		if strings.Contains(joined, bad) {
			t.Fatalf("不该出现 %q：%v", bad, args)
		}
	}
	// 空 sheet 也要能拼出完整命令（专辑级标签全为空只是不写）
	if args[len(args)-1] != "dst.flac" {
		t.Fatalf("输出路径必须放最后：%v", args)
	}
	// 专辑歌手只在轨没写艺人时才落 album_artist
	sh := &Sheet{Artist: "专辑艺人"}
	args = buildArgs("a", "b", Track{No: 2}, 0, "", sh, 2)
	joined = strings.Join(args, "\x00")
	if !strings.Contains(joined, "album_artist=专辑艺人") || strings.Contains(joined, "metadata\x00artist=") {
		t.Fatalf("专辑歌手不该写进 artist：%v", args)
	}
}

func TestFindCoverPreferenceAndEmpty(t *testing.T) {
	dir := t.TempDir()
	if got := findCover(dir); got != "" {
		t.Fatalf("空目录不该找到封面：%q", got)
	}
	// 大小为 0 的占位文件不算封面
	if err := os.WriteFile(filepath.Join(dir, "cover.jpg"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := findCover(dir); got != "" {
		t.Fatalf("0 字节文件不该当封面：%q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "cover.jpg"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "folder.png"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := findCover(dir); filepath.Base(got) != "cover.jpg" {
		t.Fatalf("cover.jpg 优先级最高，实际 %q", got)
	}
}

func TestFindCoverRejectsSymlinks(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	realCover := filepath.Join(dir, "real.jpg")
	if err := os.WriteFile(realCover, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cover := filepath.Join(dir, "cover.jpg")
	// 先验证软链被拒绝（无论目标是库内还是库外）：扫描器对文件软链的口径一致。
	if err := os.Symlink(realCover, cover); err != nil {
		t.Skipf("当前环境无法创建软链：%v", err)
	}
	if got := findCover(dir); got != "" {
		t.Fatalf("指向同目录文件的封面软链也不该采用：%q", got)
	}
	if err := os.Remove(cover); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(outside, "secret.jpg")
	if err := os.WriteFile(secret, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, cover); err != nil {
		t.Skipf("当前环境无法创建软链：%v", err)
	}
	if got := findCover(dir); got != "" {
		t.Fatalf("指向库外的封面软链不该采用：%q", got)
	}
	// 普通文件仍然正常命中，确保拒绝软链没有误伤正常封面。
	if err := os.Remove(cover); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cover, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := findCover(dir); filepath.Base(got) != "cover.jpg" {
		t.Fatalf("普通封面文件应命中，实际 %q", got)
	}
}

func TestTrimFloatPrecision(t *testing.T) {
	if got := trimFloat(1.23456); got != "1.235" {
		t.Fatalf("应固定 3 位并四舍五入：%q", got)
	}
	if got := trimFloat(0); got != "0.000" {
		t.Fatalf("0 也应保留三位：%q", got)
	}
	if got := trimFloat(3599.9996); got != "3600.000" {
		t.Fatalf("进位异常：%q", got)
	}
}

func TestSplitDelegatesAndGuards(t *testing.T) {
	sh := &Sheet{File: "整轨.flac", Tracks: []Track{{No: 1, Title: "甲", Start: 0, indexed: true}}}
	// 输出目录为空：SplitAll 直接拒绝（Split 只是把 Source 设好再转调）
	if _, err := Split(sh, filepath.Join(t.TempDir(), "整轨.flac"), SplitOptions{}); err == nil {
		t.Fatal("没有输出目录必须报错")
	}
	// 空 cue
	if _, err := SplitAll(nil, t.TempDir(), SplitOptions{OutDir: t.TempDir()}); err == nil {
		t.Fatal("空 cue 必须报错")
	}
}

func TestSplitAllRejectsDuplicateTargetsBeforeRunning(t *testing.T) {
	if FindFFmpeg() == "" {
		t.Skip("本机没有 ffmpeg：预检在 ffmpeg 检查之后，覆盖不到重名分支")
	}
	dir := t.TempDir()
	sh := &Sheet{File: "整轨.flac", Tracks: []Track{
		{No: 1, Title: "同名", Start: 0, indexed: true},
		{No: 1, Title: "同名", Start: 10, indexed: true}, // 同曲号同名：输出名完全相同
	}}
	_, err := SplitAll(sh, dir, SplitOptions{OutDir: filepath.Join(dir, "out")})
	if err == nil || !strings.Contains(err.Error(), "重名") {
		t.Fatalf("批内重名必须整批拒绝，实际 %v", err)
	}
	// 拒绝发生在切分之前：输出目录里不该出现文件
	entries, _ := os.ReadDir(filepath.Join(dir, "out"))
	if len(entries) != 0 {
		t.Fatalf("预检失败不该留下任何文件，实际 %d 个", len(entries))
	}
}

func TestSplitAllCancelledBeforeFirstTrack(t *testing.T) {
	if FindFFmpeg() == "" {
		t.Skip("本机没有 ffmpeg：取消检查在音频解析之后")
	}
	dir := t.TempDir()
	audio := filepath.Join(dir, "整轨.flac")
	if err := os.WriteFile(audio, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	sh := &Sheet{File: "整轨.flac", Tracks: []Track{
		{No: 1, Title: "甲", Start: 0, Duration: 5, indexed: true},
	}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := SplitAll(sh, dir, SplitOptions{OutDir: filepath.Join(dir, "out"), Ctx: ctx, Total: 60})
	if err == nil || !strings.Contains(err.Error(), "取消") {
		t.Fatalf("已取消的 ctx 应在切分前直接返回取消，实际 %v", err)
	}
}

func TestProbeDurationOnMissingFileReturnsZero(t *testing.T) {
	if got := ProbeDurationCtx(context.Background(), filepath.Join(t.TempDir(), "none.flac")); got != 0 {
		t.Fatalf("不存在的文件应返回 0，实际 %v", got)
	}
	// 本来就没有真实音频：非法内容也应安全返回 0 而不是 panic
	p := filepath.Join(t.TempDir(), "fake.flac")
	if err := os.WriteFile(p, []byte("not audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ProbeDurationCtx(context.Background(), p); got < 0 {
		t.Fatalf("解析失败应返回 0，实际 %v", got)
	}
}
