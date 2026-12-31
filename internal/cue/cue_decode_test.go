package cue

import (
	"strings"
	"testing"
	"unicode/utf16"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

const big5Cue = "PERFORMER \"周杰倫\"\nTITLE \"葉惠美\"\nFILE \"周杰倫 - 葉惠美.flac\" WAVE\n  TRACK 01 AUDIO\n    TITLE \"晴天\"\n    INDEX 01 00:00:00\n"

const gbCue = "PERFORMER \"周杰伦\"\nTITLE \"叶惠美\"\nFILE \"周杰伦 - 叶惠美.flac\" WAVE\n  TRACK 01 AUDIO\n    TITLE \"晴天\"\n    INDEX 01 00:00:00\n"

func encodeUTF16ForTest(s string, little, bom bool) []byte {
	u := utf16.Encode([]rune(s))
	var out []byte
	if bom {
		if little {
			out = append(out, 0xFF, 0xFE)
		} else {
			out = append(out, 0xFE, 0xFF)
		}
	}
	for _, v := range u {
		if little {
			out = append(out, byte(v), byte(v>>8))
		} else {
			out = append(out, byte(v>>8), byte(v))
		}
	}
	return out
}

func TestDecodeTextPrefersBig5OverGB18030(t *testing.T) {
	raw, err := traditionalchinese.Big5.NewEncoder().Bytes([]byte(big5Cue))
	if err != nil {
		t.Fatal(err)
	}
	got := decodeText(raw)
	if !strings.Contains(got, "周杰倫") || !strings.Contains(got, "葉惠美") || !strings.Contains(got, "晴天") {
		t.Fatalf("Big5 cue 应正确解码，实际：%q", got)
	}
	if strings.ContainsRune(got, '\ufffd') {
		t.Fatalf("Big5 cue 解码出现替换符：%q", got)
	}
}

func TestDecodeTextKeepsGB18030(t *testing.T) {
	raw, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(gbCue))
	if err != nil {
		t.Fatal(err)
	}
	got := decodeText(raw)
	if !strings.Contains(got, "周杰伦") || !strings.Contains(got, "叶惠美") {
		t.Fatalf("GB18030 cue 应正确解码，实际：%q", got)
	}
}

func TestDecodeTextUTF16(t *testing.T) {
	cases := []struct {
		name   string
		little bool
		bom    bool
	}{
		{"LE-BOM", true, true},
		{"BE-BOM", false, true},
		{"LE-noBOM", true, false},
		{"BE-noBOM", false, false},
	}
	for _, tc := range cases {
		raw := encodeUTF16ForTest(big5Cue, tc.little, tc.bom)
		got := decodeText(raw)
		if !strings.Contains(got, "TRACK 01 AUDIO") || !strings.Contains(got, "周杰倫") || strings.ContainsRune(got, '\ufffd') {
			t.Fatalf("%s UTF-16 cue 解码不正确：%q", tc.name, got)
		}
	}
}
