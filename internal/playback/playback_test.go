package playback

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func minimalWAV() []byte {
	const (
		sampleRate = 44100
		channels   = 1
		bits       = 16
		dataSize   = 4
	)
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+dataSize))
	b.WriteString("WAVE")
	b.WriteString("fmt ")
	_ = binary.Write(&b, binary.LittleEndian, uint32(16))
	_ = binary.Write(&b, binary.LittleEndian, uint16(1))
	_ = binary.Write(&b, binary.LittleEndian, uint16(channels))
	_ = binary.Write(&b, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&b, binary.LittleEndian, uint32(sampleRate*channels*bits/8))
	_ = binary.Write(&b, binary.LittleEndian, uint16(channels*bits/8))
	_ = binary.Write(&b, binary.LittleEndian, uint16(bits))
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(dataSize))
	b.Write([]byte{0, 0, 0, 0})
	return b.Bytes()
}

func TestProberCachesFallbackResult(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.wav")
	raw := minimalWAV()
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	mt := time.Unix(1700000000, 123000000)
	if err := os.Chtimes(path, mt, mt); err != nil {
		t.Fatal(err)
	}
	p := NewProber(nil)
	first := p.Probe(path)
	if first == (ProbeInfo{}) {
		t.Fatal("内置解析应能读出 WAV 规格")
	}
	// 同大小、同 mtime 改坏内容：没有缓存会重新解析失败，命中缓存则返回第一次结果。
	if err := os.WriteFile(path, bytes.Repeat([]byte{0}, len(raw)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mt, mt); err != nil {
		t.Fatal(err)
	}
	if second := p.Probe(path); !reflect.DeepEqual(first, second) {
		t.Fatalf("解析结果必须缓存：first=%v second=%v", first, second)
	}
	p.ResetCache()
	if got := p.Probe(path); got != (ProbeInfo{}) {
		t.Fatalf("清缓存后坏 WAV 不应再返回旧规格：%+v", got)
	}
}

func TestProberCacheLRUEvictsOldest(t *testing.T) {
	p := NewProber(nil)
	for i := 0; i < probeCacheLimit; i++ {
		p.remember(strconv.Itoa(i), ProbeInfo{SampleRate: i + 1})
	}
	if _, ok := p.lookup("0"); !ok {
		t.Fatal("最旧条目应存在")
	}
	p.remember("overflow", ProbeInfo{SampleRate: 999999})
	if _, ok := p.lookup("1"); ok {
		t.Fatal("超过容量后应只淘汰最久未使用的条目 1")
	}
	if got, ok := p.lookup("0"); !ok || got.SampleRate != 1 {
		t.Fatalf("刚访问过的条目不应被淘汰：%+v ok=%v", got, ok)
	}
	if got, ok := p.lookup("overflow"); !ok || got.SampleRate != 999999 {
		t.Fatalf("新条目应写入缓存：%+v ok=%v", got, ok)
	}
	if len(p.cache) != probeCacheLimit {
		t.Fatalf("缓存应保持上限 %d，实际 %d", probeCacheLimit, len(p.cache))
	}
}

func TestProberCachesFailedProbeAndSingleflights(t *testing.T) {
	oldProbe := probeExecutableFn
	var calls atomic.Int32
	probeExecutableFn = func(context.Context, string, string) (ProbeInfo, bool, bool) {
		calls.Add(1)
		time.Sleep(60 * time.Millisecond)
		return ProbeInfo{}, false, true
	}
	t.Cleanup(func() { probeExecutableFn = oldProbe })

	path := filepath.Join(t.TempDir(), "bad.flac")
	if err := os.WriteFile(path, []byte("not audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := NewProber(func() string { return "ffprobe" })

	results := make(chan ProbeInfo, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- p.Probe(path)
		}()
	}
	wg.Wait()
	close(results)
	for got := range results {
		if got != (ProbeInfo{}) {
			t.Fatalf("坏文件探测应返回零规格，实际 %+v", got)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("同键并发探测应单飞合并，实际探测 %d 次", got)
	}
	if got := p.Probe(path); got != (ProbeInfo{}) {
		t.Fatalf("失败结果应缓存并继续返回零规格，实际 %+v", got)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("失败结果短期缓存命中，不应再次探测，实际探测 %d 次", got)
	}
}

func TestProbeRejectsNonRegularFile(t *testing.T) {
	oldProbe := probeExecutableFn
	var calls atomic.Int32
	probeExecutableFn = func(context.Context, string, string) (ProbeInfo, bool, bool) {
		calls.Add(1)
		return ProbeInfo{}, false, true
	}
	t.Cleanup(func() { probeExecutableFn = oldProbe })
	p := NewProber(func() string { return "ffprobe" })
	if got := p.Probe(t.TempDir()); got != (ProbeInfo{}) {
		t.Fatalf("目录不能当音频文件探测，实际 %+v", got)
	}
	if calls.Load() != 0 {
		t.Fatalf("非普通文件不应进入探测，实际调用 %d 次", calls.Load())
	}
}

func TestProberBreakerFastFailsWhenSlotsStuck(t *testing.T) {
	oldProbe := probeExecutableFn
	release := make(chan struct{})
	entered := make(chan struct{}, probeMaxConcurrency)
	var calls atomic.Int32
	// 模拟底层 IO 连取消也不响应（例如内核态卡死）的挂起探测：只有 release 才返回。
	probeExecutableFn = func(_ context.Context, _ string, _ string) (ProbeInfo, bool, bool) {
		calls.Add(1)
		entered <- struct{}{}
		<-release
		return ProbeInfo{}, false, true
	}
	closed := false
	defer func() {
		if !closed {
			close(release)
		}
		probeExecutableFn = oldProbe
	}()
	dir := t.TempDir()
	p := NewProber(func() string { return "ffprobe" })
	p.gate.timeout = 40 * time.Millisecond
	var wg sync.WaitGroup
	for i := 0; i < probeMaxConcurrency; i++ {
		path := filepath.Join(dir, strconv.Itoa(i)+".flac")
		if err := os.WriteFile(path, []byte("not audio"), 0o600); err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = p.Probe(path)
		}()
	}
	for i := 0; i < probeMaxConcurrency; i++ {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("探测未进入测试钩子")
		}
	}
	waited := make(chan struct{})
	go func() { wg.Wait(); close(waited) }()
	select {
	case <-waited:
	case <-time.After(2 * time.Second):
		t.Fatal("超时探测未在期限后返回")
	}
	if !p.gate.allStuck() {
		t.Fatal("四个超时探测应全部标记为占槽挂起")
	}
	extra := filepath.Join(dir, "extra.flac")
	if err := os.WriteFile(extra, []byte("not audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if got := p.Probe(extra); got != (ProbeInfo{}) {
		t.Fatalf("熔断时应返回零规格，实际 %+v", got)
	}
	if elapsed := time.Since(start); elapsed >= p.gate.timeout {
		t.Fatalf("熔断后应快速失败，不应再等满超时：%v", elapsed)
	}
	if calls.Load() != probeMaxConcurrency {
		t.Fatalf("熔断快速失败不应执行探测，实际调用 %d 次", calls.Load())
	}
	close(release)
	closed = true
	deadline := time.Now().Add(2 * time.Second)
	for p.gate.allStuck() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if p.gate.allStuck() {
		t.Fatal("挂起探测结束后应释放槽位计数")
	}
	if got := p.Probe(extra); got != (ProbeInfo{}) {
		t.Fatalf("恢复后探测应返回零规格（测试钩子返回失败），实际 %+v", got)
	}
	if calls.Load() != probeMaxConcurrency+1 {
		t.Fatalf("熔断快速失败不应写入失败缓存，恢复后应重新执行探测，实际调用 %d 次", calls.Load())
	}
}

func TestProbeIdentityAnchorsSourceNotDerivedMtime(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.wav")
	derived := filepath.Join(dir, "a.nopic.wav")
	raw := minimalWAV()
	if err := os.WriteFile(src, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(derived, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	p := NewProber(nil)
	first := p.ProbeIdentity(src, derived)
	if first == (ProbeInfo{}) {
		t.Fatal("派生文件应能读到规格")
	}
	// 派生缓存被 touch 或被重建：源文件身份没变，仍应命中同一份缓存。
	later := time.Unix(1700000100, 456000000)
	if err := os.Chtimes(derived, later, later); err != nil {
		t.Fatal(err)
	}
	second := p.ProbeIdentity(src, derived)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("派生文件 mtime 变化不应让探测缓存 miss：first=%v second=%v", first, second)
	}
}

func TestNeedsTranscode(t *testing.T) {
	cases := []struct {
		name string
		info ProbeInfo
		want bool
	}{
		{"普通 flac", ProbeInfo{Codec: "flac", SampleRate: 44100, Bits: 16, Channels: 2}, false},
		{"高采样率", ProbeInfo{Codec: "flac", SampleRate: 384000}, true},
		{"24bit 以上", ProbeInfo{Codec: "flac", Bits: 32}, true},
		{"多声道", ProbeInfo{Codec: "flac", Channels: 6}, true},
		{"alac", ProbeInfo{Codec: "ALAC"}, true},
		{"ac3", ProbeInfo{Codec: "ac-3"}, true},
		{"dsd", ProbeInfo{Codec: "dsd64"}, true},
		{"dst", ProbeInfo{Codec: "dst"}, true},
		{"没有探测信息", ProbeInfo{}, false},
	}
	for _, c := range cases {
		if got := NeedsTranscode(c.info); got != c.want {
			t.Errorf("%s: NeedsTranscode=%v，应为 %v", c.name, got, c.want)
		}
	}
}

func TestIntOfAndCtype(t *testing.T) {
	intCases := []struct {
		in   interface{}
		want int
		ok   bool
	}{
		{float64(3), 3, true},
		{int(7), 7, true},
		{"9", 9, true},
		{" 10 ", 10, true},
		{"x", 0, false},
		{nil, 0, false},
		{true, 0, false},
		{float32(2), 0, false},
		{int64(8), 0, false},
	}
	for _, c := range intCases {
		got, ok := IntOf(c.in)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("IntOf(%v)=(%d,%v)，应为 (%d,%v)", c.in, got, ok, c.want, c.ok)
		}
	}
	ctypes := map[string]string{
		"a.mp3": "audio/mpeg", "a.flac": "audio/flac", "a.m4a": "audio/mp4",
		"a.m4b": "audio/mp4", "a.mp4": "audio/mp4",
		"a.ogg": "audio/ogg", "a.wav": "audio/wav", "a.dsf": "audio/x-dsf",
		"a.unknown": "application/octet-stream",
	}
	for path, want := range ctypes {
		if got := Ctype(path); got != want {
			t.Errorf("Ctype(%q)=%q，应为 %q", path, got, want)
		}
	}
}

func makeFlacBlock(last bool, typ byte, body []byte) []byte {
	h := typ & 0x7F
	if last {
		h |= 0x80
	}
	n := len(body)
	return append([]byte{h, byte(n >> 16), byte(n >> 8), byte(n)}, body...)
}

func flacWithPicture(t *testing.T) (string, []byte) {
	t.Helper()
	streaminfo := makeFlacBlock(false, 0, bytes.Repeat([]byte{0}, 34))
	picture := makeFlacBlock(true, 6, bytes.Repeat([]byte{9}, 12))
	audio := bytes.Repeat([]byte{0x5A}, 2000)
	raw := append(append(append([]byte("fLaC"), streaminfo...), picture...), audio...)
	src := filepath.Join(t.TempDir(), "a.flac")
	if err := os.WriteFile(src, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return src, picture
}

func TestBadPictureAndStrip(t *testing.T) {
	src, picture := flacWithPicture(t)
	if !BadPictureUncached(src) {
		t.Fatal("畸形 PICTURE 应被识别")
	}
	dst := filepath.Join(t.TempDir(), "out.flac")
	if !StripPictures(src, dst, nil) {
		t.Fatal("合法 FLAC 应成功剥离封面块")
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(got, []byte("fLaC")) || bytes.Contains(got, picture[4:]) {
		t.Fatal("输出应保留 fLaC 头且剥掉 PICTURE")
	}
	if got[4]&0x80 == 0 {
		t.Fatalf("最后保留块应置 0x80：%#x", got[4])
	}
	bad := filepath.Join(t.TempDir(), "b.bin")
	if err := os.WriteFile(bad, []byte("NOTFLAC..."), 0o600); err != nil {
		t.Fatal(err)
	}
	if BadPictureUncached(bad) || StripPictures(bad, dst, nil) {
		t.Fatal("非 FLAC 文件应返回 false")
	}
}
