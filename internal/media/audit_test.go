package media_test

import (
	"bytes"
	"encoding/binary"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestParsePictureShortBlockNoPanic(t *testing.T) {
	body := make([]byte, 24) // mimeLen=0, descLen=0，只够旧版 16 字节校验，不够 20 字节
	if p := media.ParsePicture(body); p != nil {
		t.Fatalf("损坏封面块应返回 nil，得到 %+v", p)
	}
}

func TestReadMP3TruncatedID3NoPanic(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.mp3")
	h := make([]byte, 10+20)
	copy(h, "ID3")
	h[3] = 3
	h[6], h[7], h[8], h[9] = 0x7f, 0x7f, 0x7f, 0x7f // 声明长度远大于文件实际长度
	if err := os.WriteFile(p, h, 0o600); err != nil {
		t.Fatal(err)
	}
	// 截断 ID3 可能没有音频区可校验；关键是不 panic，允许返回容器不合法错误。
	if _, err := media.ReadMP3(p); err != nil && !strings.Contains(err.Error(), "MPEG") {
		t.Fatalf("截断 ID3 应返回可解释的容器错误而不是其他异常：%v", err)
	}
}

func TestFmtTimeNoSixtySeconds(t *testing.T) {
	if got := core.FmtTime(59.999); strings.Contains(got, "00:60") {
		t.Fatalf("非法时间戳：%s", got)
	}
}

func TestParsePictureDataLen(t *testing.T) {
	body := make([]byte, 8)
	binary.BigEndian.PutUint32(body[4:8], 0) // mime 空
	body = append(body, 0, 0, 0, 0)          // desc 空
	body = append(body, make([]byte, 16)...)
	body = append(body, 0, 0, 0, 0)
	if p := media.ParsePicture(body); p != nil {
		t.Fatalf("dataLen=0 应返回 nil")
	}
}

func TestRewriteMP3RejectsUnsafeID3WithoutChangingSource(t *testing.T) {
	audio := []byte{0xff, 0xfb, 0x90, 0x64, 1, 2, 3, 4}
	body := media.TextFrameVersion(3, "TIT2", "title")
	truncated := append(mp3ID3v23(body), audio...)
	truncated[6], truncated[7], truncated[8], truncated[9] = 0x7f, 0x7f, 0x7f, 0x7f
	extended := append(mp3ID3v23(body), audio...)
	extended[5] = 0x40
	unsync := append(mp3ID3v23(body), audio...)
	unsync[5] = 0x80
	flaggedBody := append([]byte(nil), body...)
	flaggedBody[8] = 0x80
	flaggedFrame := append(mp3ID3v23(flaggedBody), audio...)
	shortHeader := []byte("ID3\x03")

	for name, data := range map[string][]byte{
		"截断标签": truncated, "扩展头": extended, "标签反同步": unsync,
		"帧压缩等标志": flaggedFrame, "截断头": shortHeader,
	} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "unsafe.mp3")
			before := append([]byte(nil), data...)
			if err := os.WriteFile(p, before, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := media.RewriteMP3(p, map[string]string{"artist": "new"}, nil, false, nil); err == nil {
				t.Fatal("不安全 ID3 应拒绝重写")
			}
			after, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(after, before) {
				t.Fatal("拒绝写入后源文件发生变化")
			}
		})
	}
}

func TestRewriteMP3AcceptsPlainID3v24(t *testing.T) {
	audio := []byte{0xff, 0xfb, 0x90, 0x64, 4, 3, 2, 1}
	data := mp3ID3v23(media.TextFrameVersion(3, "TPE1", "old"))
	data[3] = 4
	data = append(data, audio...)
	p := filepath.Join(t.TempDir(), "plain-v24.mp3")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := media.RewriteMP3(p, map[string]string{"artist": "new"}, nil, false, nil); err != nil {
		t.Fatalf("普通 ID3v2.4 应可转换重写：%v", err)
	}
	info, err := media.ReadMP3(p)
	if err != nil || info.Artist != "new" {
		t.Fatalf("v2.4 重写后歌手错误：%q err=%v", info.Artist, err)
	}
	after, _ := os.ReadFile(p)
	if !bytes.HasSuffix(after, audio) {
		t.Fatal("v2.4 重写后音频载荷未保留")
	}
}

func TestUpdateFlacTagsRejectsOversizeBlockWithoutChangingSource(t *testing.T) {
	p := filepath.Join(t.TempDir(), "oversize.flac")
	before := append([]byte("fLaC"), 0x80, 0, 0, 0)
	before = append(before, 0xff, 0xfb, 1, 2, 3)
	if err := os.WriteFile(p, before, 0o600); err != nil {
		t.Fatal(err)
	}
	updates := map[string]string{"title": strings.Repeat("x", 0x1000000)}
	if err := media.UpdateFlacTags(p, updates, nil, false, nil); err == nil {
		t.Fatal("超过 24 位长度的 FLAC metadata block 应拒绝")
	}
	after, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, before) {
		t.Fatal("超限拒绝后源 FLAC 发生变化")
	}
}

func id3TagVersionForTest(ver byte, body []byte) []byte {
	out := []byte{'I', 'D', '3', ver, 0, 0}
	n := len(body)
	out = append(out, byte(n>>21)&0x7F, byte(n>>14)&0x7F, byte(n>>7)&0x7F, byte(n)&0x7F)
	return append(out, body...)
}

func TestRewriteMP3VersionedChineseFrames(t *testing.T) {
	for _, ver := range []byte{3, 4} {
		t.Run("v2."+string(rune('0'+ver)), func(t *testing.T) {
			oldTitle := strings.Repeat("旧标题", 60) // 超过 127 字节，能区分 BE 与 syncsafe 帧长。
			newArtist := strings.Repeat("新歌手", 50) + "🎵"
			sourceBody := media.TextFrameVersion(ver, "TIT2", oldTitle)
			tag := mp3ID3v23(sourceBody)
			if ver == 4 {
				tag = id3TagVersionForTest(4, sourceBody)
			}
			audio := []byte{0xff, 0xfb, 0x90, 0x64, 4, 3, 2, 1}
			p := filepath.Join(t.TempDir(), "versioned.mp3")
			if err := os.WriteFile(p, append(tag, audio...), 0o600); err != nil {
				t.Fatal(err)
			}
			lyrics := "[00:01.00]第一句🎵\n[00:02.00]第二句"
			updates := map[string]string{"artist": newArtist, "album": "新专辑", "自定义键": "自定义值🎵"}
			if err := media.RewriteMP3(p, updates, &lyrics, true, nil); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if raw[3] != ver {
				t.Fatalf("ID3 主版本被改变：got %d want %d", raw[3], ver)
			}
			info, err := media.ReadMP3(p)
			if err != nil {
				t.Fatal(err)
			}
			if info.Title != oldTitle || info.Artist != newArtist || info.Album != "新专辑" || info.Mp3USLT != lyrics {
				t.Fatalf("中文标签/USLT 往返失败：title=%q artist=%q album=%q lyrics=%q", info.Title, info.Artist, info.Album, info.Lyrics)
			}
			bodyEnd := 10 + media.Syncsafe(raw[6:10])
			frames := media.SplitFrames(raw[10:bodyEnd], ver)
			wantEncoding := byte(1)
			if ver == 4 {
				wantEncoding = 3
			}
			var artistFrame, usltFound, txxxFound bool
			for _, fr := range frames {
				switch fr.ID {
				case "TPE1":
					artistFrame = len(fr.Body) > 0 && fr.Body[0] == wantEncoding
				case "USLT":
					usltFound = len(fr.Body) > 0 && fr.Body[0] == wantEncoding
				case "TXXX":
					key, value, ok := media.DecodeTXXX(fr.Body)
					txxxFound = ok && key == "自定义键" && value == "自定义值🎵" && len(fr.Body) > 0 && fr.Body[0] == wantEncoding
				}
			}
			if !artistFrame || !usltFound || !txxxFound {
				t.Fatalf("版本化帧编码错误：artist=%v uslt=%v txxx=%v", artistFrame, usltFound, txxxFound)
			}
			if !bytes.HasSuffix(raw, audio) {
				t.Fatal("版本化重写后音频载荷改变")
			}
		})
	}
}

func TestRewriteMP3NoTagDefaultsToV23UTF16(t *testing.T) {
	p := filepath.Join(t.TempDir(), "new.mp3")
	if err := os.WriteFile(p, []byte{0xff, 0xfb, 0x90, 0x64}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := media.RewriteMP3(p, map[string]string{"title": "中文标题🎵"}, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(p)
	if raw[3] != 3 {
		t.Fatalf("无标签文件应默认 ID3v2.3，实际 v2.%d", raw[3])
	}
	frames := media.SplitFrames(raw[10:10+media.Syncsafe(raw[6:10])], 3)
	if len(frames) != 1 || frames[0].Body[0] != 1 {
		t.Fatal("默认 v2.3 文本必须使用 UTF-16 encoding=1")
	}
	info, err := media.ReadMP3(p)
	if err != nil || info.Title != "中文标题🎵" {
		t.Fatalf("默认 v2.3 中文标题往返失败：%q err=%v", info.Title, err)
	}
}

func syltTestEncode(text string, enc byte) []byte {
	if enc == 3 {
		return []byte(text)
	}
	units := utf16.Encode([]rune(text))
	var out []byte
	if enc == 1 {
		out = append(out, 0xFF, 0xFE)
	}
	for _, u := range units {
		if enc == 1 {
			out = append(out, byte(u), byte(u>>8))
		} else {
			out = append(out, byte(u>>8), byte(u))
		}
	}
	return out
}

func syltTestAppendText(body []byte, text string, enc byte) []byte {
	body = append(body, syltTestEncode(text, enc)...)
	if enc == 1 || enc == 2 {
		return append(body, 0, 0)
	}
	return append(body, 0)
}

func TestDecodeSYLTDescriptorAndEncodingUnits(t *testing.T) {
	for _, enc := range []byte{3, 1, 2} {
		for _, descriptor := range []string{"", "同步歌词描述"} {
			name := "UTF-8"
			if enc == 1 {
				name = "UTF-16LE"
			} else if enc == 2 {
				name = "UTF-16BE"
			}
			t.Run(name+"/empty="+strconv.FormatBool(descriptor == ""), func(t *testing.T) {
				body := []byte{enc, 'e', 'n', 'g', 2, 1}
				body = syltTestAppendText(body, descriptor, enc)
				body = syltTestAppendText(body, "第一句🎵", enc)
				var stamp [4]byte
				binary.BigEndian.PutUint32(stamp[:], 1000)
				body = append(body, stamp[:]...)
				body = syltTestAppendText(body, "second", enc)
				binary.BigEndian.PutUint32(stamp[:], 65000)
				body = append(body, stamp[:]...)
				want := "[" + core.FmtTime(1) + "]第一句🎵\n[" + core.FmtTime(65) + "]second"
				if got := media.DecodeSYLT(body); got != want {
					t.Fatalf("SYLT 解码错误：\ngot  %q\nwant %q", got, want)
				}
			})
		}
	}
}
