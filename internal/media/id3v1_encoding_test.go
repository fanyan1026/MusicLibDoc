package media

// ID3v1 的字符段没有编码字段：读侧按 gb18030 解，写侧以前直接塞 UTF-8 原始
// 字节。结果中文车机显示乱码，超过 10 个汉字还会在截断处把一个汉字切成两半。

import (
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestID3v1FieldEncodesGB18030(t *testing.T) {
	f := id3v1Field("中文标题")
	raw := f[:]
	if strings.Contains(string(raw), "中") {
		t.Fatalf("字段里不该出现 UTF-8 原始字节：%q", raw)
	}
	out, ok := core.DecodeWith(raw, "gb18030")
	if !ok {
		t.Fatal("写出的字段必须能被 gb18030 解码")
	}
	if got := strings.Trim(strings.TrimSpace(out), "\x00"); got != "中文标题" {
		t.Fatalf("回读不一致：%q", got)
	}
}

func TestID3v1FieldTruncatesOnCharBoundary(t *testing.T) {
	// 15 个汉字 = 30 字节（gb18030 双字节），刚好填满；16 个汉字必须整字舍弃。
	long := strings.Repeat("歌", 16)
	f := id3v1Field(long)
	out, ok := core.DecodeWith(f[:], "gb18030")
	if !ok {
		t.Fatalf("截断后的字节不完整（切在多字节序列中间）：%x", f)
	}
	if got := strings.Trim(strings.TrimSpace(out), "\x00"); got != strings.Repeat("歌", 15) {
		t.Fatalf("应保留 15 个完整汉字，实际 %q（%d 字节）", got, len([]byte(got)))
	}
}

func TestID3v1FieldKeepsASCII(t *testing.T) {
	f := id3v1Field("  Hello  ")
	if got := strings.TrimRight(string(f[:]), "\x00"); got != "Hello" {
		t.Fatalf("ASCII 应原样保留并去掉首尾空白：%q", got)
	}
}

// 西欧语言不能再按 GB18030 写/读：德文 Ü、法文 é 这类字符在 ID3v1 里
// 应按单字节 Latin-1 存；中文继续走 GB18030，UTF-8 老标签也能正确读回。
func TestID3v1Latin1AndUTF8Compatibility(t *testing.T) {
	for _, text := range []string{"Über alles", "Café", "Björk"} {
		f := id3v1Field(text)
		if got := decodeID3v1Text(f[:]); got != text {
			t.Fatalf("Latin-1 往返 %q → %q（字段 %x）", text, got, f)
		}
	}
	if f := id3v1Field("中文标题"); decodeID3v1Text(f[:]) != "中文标题" {
		t.Fatalf("GB18030 中文应能读回：%q", decodeID3v1Text(f[:]))
	}
	if got := decodeID3v1Text([]byte("Björk 日本語")); got != "Björk 日本語" {
		t.Fatalf("合法 UTF-8 标签应优先按 UTF-8 读：%q", got)
	}

	tag := make([]byte, 128)
	copy(tag[:3], "TAG")
	copy(tag[3:33], []byte{0xDC, 'b', 'e', 'r'}) // Latin-1 "Über"
	artist := id3v1Field("周杰伦")
	copy(tag[33:63], artist[:])
	info := &AudioInfo{}
	parseID3v1(tag, info)
	if info.Title != "Über" || info.Artist != "周杰伦" {
		t.Fatalf("ID3v1 解码混合编码错误：title=%q artist=%q", info.Title, info.Artist)
	}
}
