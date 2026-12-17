package albummeta

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
)

// 封面幂等：音频里已有与目标等价的封面时应返回 true，避免重写刷新 mtime
// 而被实时监控再次捕获，形成"刮削→改mtime→重扫→再刮削"的自激循环。
func TestCoverAlreadyPresent_Idempotent(t *testing.T) {
	// 构造一张小 JPEG
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: 200, G: 30, B: 30, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	cover := buf.Bytes()

	dir := t.TempDir()
	path := filepath.Join(dir, "song.mp3")
	// 最小 MP3 帧头 +  enough padding，让 ID3 写入有落点。
	audio := make([]byte, 512)
	copy(audio, []byte{0xFF, 0xFB, 0x90, 0x64})
	if err := os.WriteFile(path, audio, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := media.WriteAudioTagsWithCover(path, map[string]string{}, cover, nil, false); err != nil {
		t.Fatalf("写入封面失败: %v", err)
	}

	// 已有等价封面 -> true
	if !coverAlreadyPresent(path, cover) {
		t.Fatal("已有等价封面应判定为已存在（幂等跳过写入）")
	}
	// 已有封面但目标不同 -> false
	other := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			other.Set(x, y, color.RGBA{R: 30, G: 30, B: 200, A: 255})
		}
	}
	var buf2 bytes.Buffer
	_ = jpeg.Encode(&buf2, other, &jpeg.Options{Quality: 90})
	if coverAlreadyPresent(path, buf2.Bytes()) {
		t.Fatal("目标封面与已有封面不同，不应判定为已存在")
	}
}

func TestCoverAlreadyPresent_NoFileOrEmpty(t *testing.T) {
	if coverAlreadyPresent("", []byte{0xFF, 0xD8, 0xFF}) {
		t.Fatal("空路径应返回 false")
	}
	if coverAlreadyPresent(filepath.Join(t.TempDir(), "none.mp3"), []byte{0xFF, 0xD8, 0xFF}) {
		t.Fatal("文件不存在应返回 false")
	}
	if coverAlreadyPresent("x.mp3", nil) {
		t.Fatal("空目标封面应返回 false")
	}
}
