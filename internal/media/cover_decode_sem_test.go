package media

import (
	"bytes"
	"errors"
	"image"
	"image/gif"
	"testing"
	"time"

	"golang.org/x/image/bmp"
)

// 扫描归一化与上传归一化都要走 coverDecodeSem，不能在解码槽位占满时继续展开大图。
func TestCoverNormalizationWaitsForDecodeSlot(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	var bmpBuf bytes.Buffer
	if err := bmp.Encode(&bmpBuf, img); err != nil {
		t.Fatal(err)
	}
	var gifBuf bytes.Buffer
	if err := gif.Encode(&gifBuf, img, nil); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		run  func() error
	}{
		{"scan_cache", func() error {
			if _, ok := NormalizeEmbeddedCoverForCache(bmpBuf.Bytes()); !ok {
				return errors.New("BMP 规范化应成功")
			}
			return nil
		}},
		{"embedding", func() error {
			if _, _, err := NormalizeCoverForEmbedding(gifBuf.Bytes()); err != nil {
				return err
			}
			return nil
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			held := 0
			defer func() {
				for held > 0 {
					<-coverDecodeSem
					held--
				}
			}()
			coverDecodeSem <- struct{}{}
			held++
			coverDecodeSem <- struct{}{}
			held++
			done := make(chan error, 1)
			go func() { done <- tc.run() }()
			select {
			case err := <-done:
				t.Fatalf("解码槽位已满时不应直接返回：%v", err)
			case <-time.After(100 * time.Millisecond):
			}
			<-coverDecodeSem
			held--
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("释放解码槽位后应成功：%v", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("释放解码槽位后仍未返回")
			}
		})
	}
}
