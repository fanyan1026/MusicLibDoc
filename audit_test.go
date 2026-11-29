package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParsePictureShortBlockNoPanic(t *testing.T) {
	body := make([]byte, 24) // mimeLen=0, descLen=0，只够旧版 16 字节校验，不够 20 字节
	if p := parsePicture(body); p != nil {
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
	if _, err := readMP3(p); err != nil {
		t.Fatalf("截断 ID3 不应报错：%v", err)
	}
}

func TestFmtTimeNoSixtySeconds(t *testing.T) {
	if got := fmtTime(59.999); strings.Contains(got, "00:60") {
		t.Fatalf("非法时间戳：%s", got)
	}
}

func TestParsePictureDataLen(t *testing.T) {
	body := make([]byte, 8)
	binary.BigEndian.PutUint32(body[4:8], 0) // mime 空
	body = append(body, 0, 0, 0, 0)          // desc 空
	body = append(body, make([]byte, 16)...)
	body = append(body, 0, 0, 0, 0)
	if p := parsePicture(body); p != nil {
		t.Fatalf("dataLen=0 应返回 nil")
	}
}
