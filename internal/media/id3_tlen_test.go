package media

import (
	"strings"
	"testing"
)

// ID3 标准 TLEN 帧以前没有解析，完整 MP3 会被误判为“没有声明时长”。
// 这里覆盖 v2.3/v2.4 的 TLEN 和 v2.2 的 TLE 两种写法。
func TestParseID3Tlen(t *testing.T) {
	info := &AudioInfo{Mp3Text: map[string]string{}}
	frame := func(id string, body []byte) []byte {
		b := make([]byte, 10+len(body))
		copy(b, id)
		n := len(body)
		b[4] = byte(n >> 24)
		b[5] = byte(n >> 16)
		b[6] = byte(n >> 8)
		b[7] = byte(n)
		copy(b[10:], body)
		return b
	}
	parseID3Frames(frame("TLEN", []byte("\x00"+"20036")), 3, false, info)
	if got := info.Mp3Text["TLEN"]; got != "20036" {
		t.Fatalf("v2.3 TLEN=%q，期望 20036", got)
	}

	info = &AudioInfo{Mp3Text: map[string]string{}}
	parseID3Frames(frame("TLEN", []byte("\x00"+"12345")), 4, false, info)
	if got := info.Mp3Text["TLEN"]; got != "12345" {
		t.Fatalf("v2.4 TLEN=%q，期望 12345", got)
	}

	info = &AudioInfo{Mp3Text: map[string]string{}}
	v22 := []byte("TLE")
	v22 = append(v22, 0, 0, 6)
	v22 = append(v22, 0)
	v22 = append(v22, []byte("20036")...)
	parseID3v22(v22, info)
	if got := info.Mp3Text["TLEN"]; got != "20036" {
		t.Fatalf("v2.2 TLE=%q，期望 20036", got)
	}
}

// 部分 ID3v2.4 写入器不按 Syncsafe 写帧长而是直接写普通大端；帧长超过 255
// 时两种读法分叉，必须回退大端，否则第一帧之后的所有帧都会丢。
func TestParseID3v24PlainBigEndianFrameSize(t *testing.T) {
	frameBE := func(id string, body []byte) []byte {
		b := make([]byte, 10+len(body))
		copy(b, id)
		n := len(body)
		b[4], b[5], b[6], b[7] = byte(n>>24), byte(n>>16), byte(n>>8), byte(n)
		copy(b[10:], body)
		return b
	}
	body := make([]byte, 0)
	body = append(body, frameBE("TIT2", []byte("\x03"+strings.Repeat("a", 299)))...)
	body = append(body, frameBE("TPE1", []byte("\x03"+"测试歌手"))...)
	info := &AudioInfo{Mp3Text: map[string]string{}}
	parseID3Frames(body, 4, false, info)
	if info.Title != strings.Repeat("a", 299) {
		t.Fatalf("普通大端 v2.4 TIT2 解析错误：len=%d title=%q", len(info.Title), info.Title)
	}
	if info.Artist != "测试歌手" {
		t.Fatalf("大端帧长回退后后续帧应继续解析：artist=%q", info.Artist)
	}
}
