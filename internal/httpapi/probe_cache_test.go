package httpapi

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
	"github.com/fanyan1026/MusicLibDoc/internal/playback"
)

// ffprobe 不可用时 audioProber.Probe 会走内置解析。以前这条回退分支不写缓存，
// 播放器每个 Range 请求都会重新解析整首音频；这里锁住「回退结果也要缓存」。
func TestProbeStreamCachesFallbackResult(t *testing.T) {
	t.Setenv("PATH", "")
	t.Setenv(envkeys.MusicLibFFprobe, "")
	t.Setenv(envkeys.MusicLibFFmpeg, "")

	audioProber.ResetCache()
	t.Cleanup(audioProber.ResetCache)

	path := filepath.Join(t.TempDir(), "a.wav")
	raw := minimalWAVBytes()
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	mt := time.Unix(1700000000, 123000000)
	if err := os.Chtimes(path, mt, mt); err != nil {
		t.Fatal(err)
	}
	first := audioProber.Probe(path)
	if first == (playback.ProbeInfo{}) {
		t.Fatal("内置解析应能读出 WAV 规格")
	}

	// 同大小、同 mtime 改坏内容：没有缓存会重新解析失败，命中缓存则返回第一次结果。
	if err := os.WriteFile(path, bytes.Repeat([]byte{0}, len(raw)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mt, mt); err != nil {
		t.Fatal(err)
	}
	second := audioProber.Probe(path)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("内置解析结果必须缓存：first=%v second=%v", first, second)
	}
}
