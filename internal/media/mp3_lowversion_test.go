package media

// MPEG2/2.5 Layer III 必须用自己那张码率表：旧的「MPEG1 表减半」把 8 kbps
// 的低版本首帧当成 16 kbps，时长会算成一半（或更离谱）。
import "testing"

func TestMPEG25Layer3UsesOwnBitrateTable(t *testing.T) {
	// FF E2 10 C0：MPEG2.5 / Layer III / 码率索引 1(=8kbps) / 采样率 11025 / 单声道
	head := []byte{0xFF, 0xE2, 0x10, 0xC0, 0, 0, 0, 0}
	// 1 MB 的 8 kbps 音频约 1000 秒；按 16 kbps 算会得到 500 秒。
	got := EstimateMP3Duration(head, 1_000_000)
	if got < 900 || got > 1100 {
		t.Fatalf("8 kbps 的 1MB 时长应约 1000 秒，实际 %.1f", got)
	}
}
