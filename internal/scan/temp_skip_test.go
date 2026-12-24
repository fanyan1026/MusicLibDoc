package scan

// 写入事务的半成品（.名.mldtmp.mp3 等）在 skip_hidden=false 时不能被当成曲目。
import "testing"

func TestIsWriteTempName(t *testing.T) {
	yes := []string{
		".歌.mldtmp.mp3", ".歌.mldbak-ab12cd.flac", ".cover.jpg.mldpart",
		".mldpublish-1234567890", ".mldmove-0987654321",
		".ldtag-abc", ".ldtmp-xyz",
	}
	no := []string{
		"歌.mldtmp.mp3", ".歌.flac", "song.mldbak.wav",
		"mldpublish-1234567890", "mldmove-0987654321",
		".mldpublish_backup", ".mldmove_old", ".mldpublish", ".mldmove",
	}
	for _, n := range yes {
		if !isWriteTempName(n) {
			t.Fatalf("%q 应判为临时文件", n)
		}
	}
	for _, n := range no {
		if isWriteTempName(n) {
			t.Fatalf("%q 不应判为临时文件", n)
		}
	}
}
