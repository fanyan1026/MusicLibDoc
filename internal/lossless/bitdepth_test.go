package lossless

import (
	"testing"
	"time"
)

func TestZeroPadded24BitIsFlagged(t *testing.T) {
	// 16bit 内容左移 8 位冒充 24bit：低 8 位全零。
	samples := make([]int32, 5000)
	s := uint64(99)
	for i := range samples {
		s = s*6364136223846793005 + 1442695040888963407
		v := int32(int64(s>>12) % 65536)
		samples[i] = v << 8
	}
	eff, padded := CheckBitDepth(samples, 24)
	if !padded {
		t.Fatalf("零填充的 24bit 应判注水，实际 effective=%d", eff)
	}
	if eff != 16 {
		t.Fatalf("有效位深应为 16，实际 %d", eff)
	}
}

func TestGenuine24BitNotFlagged(t *testing.T) {
	samples := make([]int32, 5000)
	s := uint64(1234)
	for i := range samples {
		s = s*6364136223846793005 + 1442695040888963407
		// 取 24bit 范围；低位由 LCG 自然随机（真 24bit 最低几位不会恒零）。
		v := int32(int64(s>>16)%16777216) - 8388608
		samples[i] = v
	}
	eff, padded := CheckBitDepth(samples, 24)
	if padded {
		t.Fatalf("真 24bit 不应判注水，实际 effective=%d", eff)
	}
	if eff != 24 {
		t.Fatalf("有效位深应为 24，实际 %d", eff)
	}
}

func Test16BitNeverFlagged(t *testing.T) {
	samples := make([]int32, 5000)
	for i := range samples {
		samples[i] = int32((i * 37) % 65536)
	}
	if _, padded := CheckBitDepth(samples, 16); padded {
		t.Fatal("16bit 文件本身就只该有 16 位有效数据，不能判注水")
	}
}

func TestSampleTooFewSkips(t *testing.T) {
	if _, padded := CheckBitDepth(make([]int32, 100), 24); padded {
		t.Fatal("样本太少时应直接放过，不能凭 100 个样本判注水")
	}
}

// 全零窗口（间奏静音）不能被判成注水：0 的尾零恒等于位宽，
// 统计时若不剔除，2% 分位会直接落到 24，真 24bit 文件会被挂上 bit_depth_padded。
func TestSilentWindowIsNotPadded(t *testing.T) {
	if _, padded := CheckBitDepth(make([]int32, 48000), 24); padded {
		t.Fatal("整段数字静音应判「不判」，不能算注水")
	}
	// 九成静音、一成真 24bit：同样不判。
	samples := make([]int32, 48000)
	for i := 4800; i < 48000; i++ {
		samples[i] = int32(i*7919)%8388608 - 4194304
	}
	if _, padded := CheckBitDepth(samples, 24); padded {
		t.Fatal("零样本过半时不应给出注水结论")
	}
}

// 计数排序版必须扛得住 96k/192k 立体声的样本量（当初插入排序在这里要十几秒）。
func TestBitDepthScalesToHiResSamples(t *testing.T) {
	samples := make([]int32, 384000)
	s := uint64(7)
	for i := range samples {
		s = s*6364136223846793005 + 1442695040888963407
		samples[i] = int32(int64(s>>20)%8388608) - 4194304
	}
	done := make(chan struct{})
	go func() {
		CheckBitDepth(samples, 24)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("38.4 万样本应在毫秒级完成，检查是否又退化成 O(n²) 排序")
	}
}
