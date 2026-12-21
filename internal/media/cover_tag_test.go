package media_test

import (
	"bytes"
	"encoding/base64"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

func mp3ID3v23(body []byte) []byte {
	hdr := []byte{'I', 'D', '3', 3, 0, 0,
		byte((len(body) >> 21) & 0x7f),
		byte((len(body) >> 14) & 0x7f),
		byte((len(body) >> 7) & 0x7f),
		byte(len(body) & 0x7f)}
	return append(hdr, body...)
}
func TestRewriteMP3EmbedsAndReplacesCover(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cover.mp3")
	audio := []byte{0xff, 0xfb, 0x90, 0x64, 0x00, 0x00}
	if err := os.WriteFile(p, append(mp3ID3v23(nil), audio...), 0o600); err != nil {
		t.Fatal(err)
	}
	jpeg := testTinyJPEG(t)
	png := testTinyPNG(t)
	if err := media.RewriteMP3(p, map[string]string{"album": "Album"}, nil, false, jpeg); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(data, []byte("APIC")) != 1 || !bytes.Contains(data, []byte("image/jpeg")) {
		t.Fatalf("JPEG 封面未正确写入 APIC")
	}
	if err := media.RewriteMP3(p, map[string]string{"album": "Album"}, nil, false, png); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(data, []byte("APIC")) != 1 || !bytes.Contains(data, []byte("image/png")) {
		t.Fatalf("替换封面后应只保留一个 PNG APIC，实际 APIC=%d", bytes.Count(data, []byte("APIC")))
	}
}

func TestRewriteMP3KeepsTextFramesUnlessAskedToChange(t *testing.T) {
	p := filepath.Join(t.TempDir(), "tags.mp3")
	body := append(media.TextFrameVersion(3, "TIT2", "Title"), media.TextFrameVersion(3, "TPE1", "Singer")...)
	body = append(body, media.TextFrameVersion(3, "TALB", "Album")...)
	audio := []byte{0xff, 0xfb, 0x90, 0x64}
	if err := os.WriteFile(p, append(mp3ID3v23(body), audio...), 0o600); err != nil {
		t.Fatal(err)
	}
	// 只写封面：三个文本帧必须原样保留。
	if err := media.RewriteMP3(p, nil, nil, false, testTinyJPEG(t)); err != nil {
		t.Fatal(err)
	}
	info, err := media.ReadMP3(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "Title" || info.Artist != "Singer" || info.Album != "Album" {
		t.Fatalf("只嵌封面不应删除标签：%+v", info)
	}
	// 只改歌手：标题和专辑保留，歌手换成新值。
	if err := media.RewriteMP3(p, map[string]string{"artist": "NewSinger"}, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	info, err = media.ReadMP3(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "Title" || info.Album != "Album" || info.Artist != "NewSinger" {
		t.Fatalf("只改歌手后标签错误：%+v", info)
	}
}

func testGIFCover(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	img.Set(1, 1, color.RGBA{B: 255, A: 255})
	var out bytes.Buffer
	if err := gif.Encode(&out, img, nil); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func testWebPCover(t *testing.T) []byte {
	t.Helper()
	// 1x1 VP8L WebP；测试不依赖模块缓存或外部图片文件。
	data, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("WebP 测试图片无效：%v", err)
	}
	return data
}

func assertJPEGCover(t *testing.T, data []byte) {
	t.Helper()
	if len(data) == 0 || len(data) > media.CoverEmbedMax {
		t.Fatalf("转换封面大小非法：%d", len(data))
	}
	if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("转换后的封面不是可解码 JPEG：%v", err)
	}
}

func TestBuildPictureConvertsGIFAndWebPToJPEG(t *testing.T) {
	for name, source := range map[string][]byte{"GIF": testGIFCover(t), "WebP": testWebPCover(t)} {
		t.Run(name, func(t *testing.T) {
			pic := media.ParsePicture(media.BuildPicture(source))
			if pic == nil || pic.Mime != "image/jpeg" {
				t.Fatalf("FLAC PICTURE MIME 错误：%+v", pic)
			}
			assertJPEGCover(t, pic.Data)
		})
	}
}

func TestRewriteMP3ConvertsCoverAndKeepsVersion(t *testing.T) {
	for _, ver := range []byte{3, 4} {
		for name, source := range map[string][]byte{"GIF": testGIFCover(t), "WebP": testWebPCover(t)} {
			t.Run(name+"/v2."+string(rune('0'+ver)), func(t *testing.T) {
				audio := []byte{0xff, 0xfb, 0x90, 0x64, 1, 2, 3}
				tag := mp3ID3v23(nil)
				if ver == 4 {
					tag = id3TagVersionForTest(4, nil)
				}
				p := filepath.Join(t.TempDir(), "cover.mp3")
				if err := os.WriteFile(p, append(tag, audio...), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := media.RewriteMP3(p, nil, nil, false, source); err != nil {
					t.Fatal(err)
				}
				raw, err := os.ReadFile(p)
				if err != nil {
					t.Fatal(err)
				}
				if raw[3] != ver || !bytes.Contains(raw, []byte("image/jpeg")) || bytes.Contains(raw, []byte("image/webp")) || bytes.Contains(raw, []byte("image/gif")) {
					t.Fatalf("APIC 版本或 MIME 错误：version=%d", raw[3])
				}
				info, err := media.ReadMP3(p)
				if err != nil {
					t.Fatal(err)
				}
				assertJPEGCover(t, info.Cover)
			})
		}
	}
}
