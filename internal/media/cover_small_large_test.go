package media

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"math/rand"
	"testing"
)

// 有些封面像素不大，但 PNG 原图超过 200KB。旧逻辑因为 cfg.Width <= 240
// 直接 return nil，扫描阶段把封面整个丢掉，页面就不显示图。
func TestThumbnailJPEGKeepsSmallDimensionLargePNG(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 240, 240))
	r := rand.New(rand.NewSource(7))
	for i := range img.Pix {
		img.Pix[i] = byte(r.Intn(256))
	}
	var src bytes.Buffer
	if err := png.Encode(&src, img); err != nil {
		t.Fatal(err)
	}
	if src.Len() <= 200*1024 {
		t.Fatalf("测试图不够大：%d bytes", src.Len())
	}

	out := ThumbnailJPEG(src.Bytes())
	if len(out) == 0 {
		t.Fatal("尺寸不超过 240 但字节数大的 PNG 也应生成缩略图")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("缩略图无效：%v", err)
	}
	if format != "jpeg" || cfg.Width > CoverThumbWidth {
		t.Fatalf("期望 <=%dpx 的 JPEG，实际 %s %dx%d", CoverThumbWidth, format, cfg.Width, cfg.Height)
	}
	// 重新编码后必须真的变小，否则落到扫描暂存表还是浪费内存。
	if len(out) >= src.Len() {
		t.Fatalf("重新编码后没有变小：原 %d / 新 %d", src.Len(), len(out))
	}
	// 确认输出能被正常 JPEG 解码，前端能显示。
	if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("JPEG 解码失败：%v", err)
	}
}
