package scan_test

import (
	"bytes"
	"image"
	"image/color"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"golang.org/x/image/bmp"
)

// 无法识别或已损坏的内嵌封面字节不能落盘：读时校验会把它们当坏缓存删掉，
// 下次扫描又重新写入，形成 404/重扫循环，所以扫描阶段直接跳过。
func TestPickEmbeddedCoverRejectsUnrecognizedBrokenBytes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()

	broken := bytes.Repeat([]byte{0xFF}, 300*1024)
	audio := filepath.Join(dir, "broken-cover.flac")
	path, data := scan.PickEmbeddedCover(audio, broken)
	if path != "" || len(data) != 0 {
		t.Fatalf("无法识别的坏封面不应落盘：path=%q data=%d", path, len(data))
	}
}

// BMP 等 EmbeddedCoverMIME 不识别的合法内嵌封面，落盘前转成 JPEG，
// 保证读时校验能通过且封面仍可显示。
func TestPickEmbeddedCoverConvertsBMPToJPEG(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()

	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 16), G: uint8(y * 16), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := bmp.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	audio := filepath.Join(dir, "bmp-cover.flac")
	path, data := scan.PickEmbeddedCover(audio, buf.Bytes())
	if path == "" || len(data) == 0 {
		t.Fatal("BMP 内嵌封面应转码后落盘")
	}
	if got := media.EmbeddedCoverMIME(data); got != "image/jpeg" {
		t.Fatalf("BMP 应转成 JPEG，实际 MIME=%q", got)
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width != 16 {
		t.Fatalf("转码后的 JPEG 应可解码：cfg=%+v err=%v", cfg, err)
	}
	scan.EmbeddedCoverWork.Delete(path)
}
