package media_test

import (
	"bytes"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// 封面缩略图应落地为界面所需的 240px 小图，而不是把 1000~3000px 原图
// 每次都传给浏览器（首屏慢、内存峰值高）。这里用内存生成的大图验证尺寸。
func TestCoverThumbIsSmall(t *testing.T) {
	src := filepath.Join(t.TempDir(), "source.png")
	big := image.NewRGBA(image.Rect(0, 0, 800, 600))
	for y := 0; y < 600; y++ {
		for x := 0; x < 800; x++ {
			big.Set(x, y, color.RGBA{uint8(x % 256), uint8(y % 256), 80, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, big); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(t.TempDir(), "thumb.jpg")
	if !media.FinishCoverThumb(src, dst) {
		t.Fatal("缩略图生成失败")
	}
	f, err := os.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != 240 || cfg.Height != 180 {
		t.Fatalf("期望 240x180 缩略图，实际 %dx%d", cfg.Width, cfg.Height)
	}
	// 关键是解码后的像素数：800x600=48 万降到 240x180=4.3 万，
	// 浏览器解码内存和首屏传输量都随之下降。文件字节数对合成渐变图
	// 不具代表性（PNG 对渐变的压缩率远高于 JPEG），所以这里比像素数。
	if cfg.Width*cfg.Height >= 800*600/4 {
		t.Fatalf("缩略图像素数应不足原图 1/4，实际 %dx%d", cfg.Width, cfg.Height)
	}
}

// 已经是小图时无需生成缩略图，直接发原图。
func TestCoverThumbSkipsSmallSource(t *testing.T) {
	src := filepath.Join(t.TempDir(), "small.png")
	small := image.NewRGBA(image.Rect(0, 0, 120, 120))
	var buf bytes.Buffer
	if err := png.Encode(&buf, small); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "thumb.jpg")
	if media.FinishCoverThumb(src, dst) {
		t.Fatal("120px 的封面不应再生成缩略图")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal("小图不应落地缩略图文件")
	}
}
