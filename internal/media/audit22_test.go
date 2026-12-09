package media

// 审计 22：ID3v1.1 回写必须补齐 128 字节，曲目号在 126 字节。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestID3v1RoundTripKeepsTrack(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "song.mp3")
	audio := []byte{0xFF, 0xFB, 0x90, 0x00, 0x01, 0x02}
	v1 := make([]byte, 128)
	copy(v1, "TAG")
	copy(v1[3:33], []byte("Old Title"))
	copy(v1[33:63], []byte("Old Artist"))
	copy(v1[63:93], []byte("Old Album"))
	copy(v1[93:97], []byte("1999"))
	// v1.1：comment 28 字节后是 0x00 分隔符、曲目号、流派。
	v1[125] = 0
	v1[126] = 7
	v1[127] = 17
	data := append(append([]byte{}, audio...), v1...)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	tag, ok := readID3v1(path)
	if !ok || tag.track != 7 {
		t.Fatalf("读回曲目号错误：ok=%v track=%d", ok, tag.track)
	}

	if err := RewriteMP3(path, map[string]string{"title": "New Title"}, nil, false, nil); err != nil {
		t.Fatalf("写标签失败：%v", err)
	}
	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tail := out[len(out)-128:]
	if string(tail[:3]) != "TAG" {
		t.Fatalf("尾部不是 ID3v1：%q", tail[:3])
	}
	if tail[125] != 0 || tail[126] != 7 {
		t.Fatalf("v1.1 布局错误：分隔符=%d 曲目号=%d", tail[125], tail[126])
	}
	if got := strings.TrimRight(string(tail[3:33]), "\x00"); got != "New Title" {
		t.Fatalf("标题未更新：%q", got)
	}
	// 回写后再读一次：必须仍能读到，且曲目号还是 7。
	tag2, ok2 := readID3v1(path)
	if !ok2 || tag2.track != 7 {
		t.Fatalf("回写后 ID3v1 不可读：ok=%v track=%d 文件=%d 字节", ok2, tag2.track, len(out))
	}
}
