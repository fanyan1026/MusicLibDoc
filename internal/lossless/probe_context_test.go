package lossless

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 已取消的 ctx 必须在启动 ffprobe/ffmpeg 前就返回，不能阻塞在外部进程上。
func TestProbeContextCanceledReturnsImmediately(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	_, err := ProbeContext(ctx, filepath.Join(t.TempDir(), "missing-ffmpeg"), filepath.Join(t.TempDir(), "missing-ffprobe"), "x.wav")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消 context 应返回 context.Canceled，实际 %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("已取消 context 应立即返回，耗时 %v", time.Since(start))
	}
	if _, err := decodeSegmentContext(ctx, "missing-ffmpeg", "x.wav", 44100, 44100, 0, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消 context 的解码应立即返回 context.Canceled，实际 %v", err)
	}
	if _, _, _, err := probeBitDepthInfoContext(ctx, "missing-ffmpeg", "x.wav", 24, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消 context 的位深探测应立即返回 context.Canceled，实际 %v", err)
	}
}

// 真实子进程 + 取消：确认会杀掉克隆进程，不泄漏；取消后 worker 槽位可立即复用。
func TestDecodeSegmentContextCancelKillsProcessAndReleasesSlot(t *testing.T) {
	t.Setenv("MLD_LOSSLESS_FAKE_HANG", "1")
	exe := os.Args[0]
	sem := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		sem <- struct{}{}
		_, err := decodeSegmentContext(ctx, exe, "in.wav", 44100, 44100, 0, 1)
		<-sem
		result <- err
	}()
	// 等子进程真正起跑后再取消，确保覆盖“运行中被杀掉”的路径。
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("取消后应返回 context.Canceled，实际 %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("取消后子进程未及时退出")
	}
	select {
	case sem <- struct{}{}:
		<-sem
	default:
		t.Fatal("取消返回后槽位应可立即复用")
	}

	// 复用槽位跑一次正常解码（假 ffmpeg 输出有效 PCM），确认取消没有污染后续任务。
	if err := os.Unsetenv("MLD_LOSSLESS_FAKE_HANG"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MLD_LOSSLESS_FAKE_BITDEPTH", "1")
	if chs, err := decodeSegment(exe, "in.wav", 44100, 44100, 0, 1); err != nil || len(chs) != 2 || len(chs[0]) == 0 {
		t.Fatalf("取消后槽位复用解码失败：chs=%v err=%v", len(chs), err)
	}
}
