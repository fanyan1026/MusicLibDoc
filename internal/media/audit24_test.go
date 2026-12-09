package media

// 第二十四份审计：封面完整性/像素上限与标签文本清洗。

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"strings"
	"testing"
)

func TestSanitizeTagTextStripsNULAndControls(t *testing.T) {
	raw := string([]byte{'A', 0x00, 'B', 0x01, 'C', 0x7F, 0xFF, 'D'})
	if got := SanitizeTagText(raw, false); got != "ABCD" {
		t.Fatalf("清洗结果 = %q，应为 %q", got, "ABCD")
	}
}

func TestSanitizeTagTextKeepsNewlinesForLyrics(t *testing.T) {
	got := SanitizeTagText("第一行\n第二行\r\n第三行\t尾", true)
	if !strings.Contains(got, "\n") || !strings.Contains(got, "\r\n") || !strings.Contains(got, "\t") {
		t.Fatalf("歌词换行/制表符被误删：%q", got)
	}
	if strings.ContainsRune(got, 0) {
		t.Fatal("歌词里仍残留 NUL")
	}
}

func TestSanitizeTagTextTruncatesLongValue(t *testing.T) {
	got := SanitizeTagText(strings.Repeat("界", tagTextMaxRunes+50), false)
	if n := len([]rune(got)); n != tagTextMaxRunes {
		t.Fatalf("截断后字符数 = %d，应为 %d", n, tagTextMaxRunes)
	}
}

func TestCoverBytesComplete(t *testing.T) {
	if coverBytesComplete([]byte{0xFF, 0xD8, 0xFF, 0xE0}, "image/jpeg") {
		t.Fatal("没有 EOI 的 JPEG 被判为完整")
	}
	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x01, 0xFF, 0xD9}
	if !coverBytesComplete(jpeg, "image/jpeg") {
		t.Fatal("正常 JPEG 被判为截断")
	}
	pngOK := []byte("0123456789abIENDxxxx")
	if !coverBytesComplete(pngOK, "image/png") {
		t.Fatal("带 IEND 的 PNG 被判为截断")
	}
	if coverBytesComplete([]byte("0123456789abIDATxxxx"), "image/png") {
		t.Fatal("没有 IEND 的 PNG 被判为完整")
	}
}

// 第二十六份复审补充：GIF/WebP 也要做尾部完整性校验，不能默认放行。
func TestCoverBytesCompleteGIFAndWebP(t *testing.T) {
	gif := []byte("GIF89a\x01\x00\x01\x00\x00\x00\x3b")
	if !coverBytesComplete(gif, "image/gif") {
		t.Fatal("以 0x3B 结尾的 GIF 被判为截断")
	}
	if coverBytesComplete(gif[:len(gif)-1], "image/gif") {
		t.Fatal("缺少 trailer 的 GIF 被判为完整")
	}

	webp := make([]byte, 24)
	copy(webp[:4], "RIFF")
	copy(webp[8:12], "WEBP")
	binary.LittleEndian.PutUint32(webp[4:8], uint32(len(webp)-8))
	if !coverBytesComplete(webp, "image/webp") {
		t.Fatal("RIFF 长度与实际一致的 WebP 被判为截断")
	}
	// 声明长度大于实际字节数 = 传输被截断。
	binary.LittleEndian.PutUint32(webp[4:8], uint32(len(webp)))
	if coverBytesComplete(webp, "image/webp") {
		t.Fatal("RIFF 声明长度超过实际数据的 WebP 被判为完整")
	}
}

func TestNormalizeCoverRejectsTruncatedGIF(t *testing.T) {
	data := append([]byte("GIF89a"), make([]byte, 10)...)
	if _, _, err := NormalizeCoverForEmbedding(data); err == nil {
		t.Fatal("截断 GIF 应被拒绝")
	}
}

func TestNormalizeCoverRejectsTruncatedWebP(t *testing.T) {
	data := make([]byte, 24)
	copy(data[:4], "RIFF")
	copy(data[8:12], "WEBP")
	binary.LittleEndian.PutUint32(data[4:8], uint32(len(data))) // 比实际多 8 字节
	if _, _, err := NormalizeCoverForEmbedding(data); err == nil {
		t.Fatal("截断 WebP 应被拒绝")
	}
}

// 完整性校验不能把正常 GIF 一并拒掉：编码器产物应通过并转成 JPEG。
func TestNormalizeCoverAcceptsValidGIF(t *testing.T) {
	pal := image.NewPaletted(image.Rect(0, 0, 1, 1), color.Palette{color.Black})
	var buf bytes.Buffer
	if err := gif.Encode(&buf, pal, nil); err != nil {
		t.Fatalf("生成测试 GIF: %v", err)
	}
	if buf.Len() == 0 || buf.Bytes()[buf.Len()-1] != 0x3B {
		t.Fatalf("测试 GIF 未以 0x3B 结尾")
	}
	out, mime, err := NormalizeCoverForEmbedding(buf.Bytes())
	if err != nil {
		t.Fatalf("正常 GIF 被拒绝: %v", err)
	}
	if mime != "image/jpeg" || len(out) < 2 || out[0] != 0xFF || out[1] != 0xD8 {
		t.Fatalf("GIF 未转成 JPEG：mime=%q len=%d", mime, len(out))
	}
}

func TestCoverPixelsOKRejectsDecompressionBomb(t *testing.T) {
	if coverPixelsOK(image.Config{Width: 20000, Height: 20000}) {
		t.Fatal("20000×20000 应被像素上限拒绝")
	}
	if !coverPixelsOK(image.Config{Width: 4000, Height: 4000}) {
		t.Fatal("4000×4000 在 4000 万像素上限内，不应拒绝")
	}
	if coverPixelsOK(image.Config{Width: 0, Height: 4000}) {
		t.Fatal("宽度为 0 应拒绝")
	}
}

func TestNormalizeCoverRejectsTruncatedJPEG(t *testing.T) {
	data := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10}
	if _, _, err := NormalizeCoverForEmbedding(data); err == nil {
		t.Fatal("截断 JPEG 应被拒绝")
	}
}

func TestBuildTagPlanSanitizesTextAndLyrics(t *testing.T) {
	lyrics := "第一行\x00\n第二行"
	plan, err := buildTagPlan("x.flac", map[string]string{
		"title": "A\x00B",
		"album": " \x01 ",
	}, nil, &lyrics, false)
	if err != nil {
		t.Fatalf("buildTagPlan: %v", err)
	}
	if plan.updates["title"] != "AB" {
		t.Fatalf("title = %q，应为 AB", plan.updates["title"])
	}
	if _, ok := plan.updates["album"]; ok {
		t.Fatalf("只有控制符的 album 应转为清空，实际 updates=%q", plan.updates["album"])
	}
	if len(plan.clear) != 1 || plan.clear[0] != "album" {
		t.Fatalf("clear = %v，应为 [album]", plan.clear)
	}
	if plan.lyrics == nil || strings.ContainsRune(*plan.lyrics, 0) || !strings.Contains(*plan.lyrics, "\n") {
		t.Fatalf("歌词清洗不正确：%v", plan.lyrics)
	}
}
