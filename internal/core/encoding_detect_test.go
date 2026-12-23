package core

import (
	"strings"
	"testing"
	"unicode/utf16"
)

func encodeUTF16ForTest(s string, little bool) []byte {
	u := utf16.Encode([]rune(s))
	out := make([]byte, 0, len(u)*2)
	for _, c := range u {
		if little {
			out = append(out, byte(c), byte(c>>8))
		} else {
			out = append(out, byte(c>>8), byte(c))
		}
	}
	return out
}

// 无 BOM 的 UTF-16 LRC 必须按 UTF-16 识别，不能把中文错判成 GB18030，
// 也不能把纯 ASCII（合法 UTF-8 但带 NUL）当成普通 UTF-8 去静默删控制符。
func TestDetectEncodingUTF16WithoutBOM(t *testing.T) {
	texts := []string{
		"[ti:标题]\n[ar:歌手]\n[00:01.00]你好世界\n[00:02.50]第二句\n",
		"[00:01.00]Hello world\n[00:02.00]Plain ASCII\n",
	}
	for _, text := range texts {
		for _, little := range []bool{true, false} {
			info := DetectEncoding(encodeUTF16ForTest(text, little))
			want := "utf-16-be"
			if little {
				want = "utf-16-le"
			}
			if info.Encoding != want || !info.NeedsConvert || info.Text != text {
				t.Fatalf("little=%v 识别错误：enc=%q needs=%v text=%q", little, info.Encoding, info.NeedsConvert, info.Text)
			}
			parsed := ParseText(info.Text)
			if !parsed.HasTimeline || len(parsed.Entries) == 0 || strings.ContainsRune(info.Text, '\x00') {
				t.Fatalf("little=%v 解码后时间轴异常：%+v text=%q", little, parsed, info.Text)
			}
		}
	}
}

func TestDetectEncodingStillPrefersGBKAndUTF8(t *testing.T) {
	gbk := []byte{0xD6, 0xD0, 0xCE, 0xC4, 0xB2, 0xE2, 0xCA, 0xD4}
	if info := DetectEncoding(gbk); info.Encoding != "gb18030" || !strings.Contains(info.Text, "中文测试") {
		t.Fatalf("GBK 不应被无 BOM UTF-16 规则误判：%+v", info)
	}
	if info := DetectEncoding([]byte("[00:01.00]你好")); info.Encoding != "utf-8" || info.NeedsConvert {
		t.Fatalf("普通 UTF-8 不应被误判：%+v", info)
	}
}
