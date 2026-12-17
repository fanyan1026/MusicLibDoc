package scan

// 写入事务的半成品（.名.mldtmp.mp3 等）在 skip_hidden=false 时不能被当成曲目。
import "testing"

func TestIsWriteTempName(t *testing.T) {
	yes := []string{".歌.mldtmp.mp3", ".歌.mldbak-ab12cd.flac", ".cover.jpg.mldpart"}
	no := []string{"歌.mldtmp.mp3", ".歌.flac", "song.mldbak.wav"}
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
