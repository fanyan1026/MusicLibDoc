package media

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// 损坏的 ID3 size 不能一次分配上百 MB：读取按 32MB 封顶（审计第六份 major 2）。
func TestReadID3AtCapsSize(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "dsf-*.bin")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// 10 字节 ID3 头 + size 字段填 syncsafe 上限，文件本身造 64MB 稀疏文件
	head := []byte{'I', 'D', '3', 4, 0, 0, 0x7f, 0x7f, 0x7f, 0x7f}
	if _, err := f.WriteAt(head, 0); err != nil {
		t.Fatal(err)
	}
	const fileSize = 64 << 20
	if err := f.Truncate(fileSize); err != nil {
		t.Fatal(err)
	}
	tag, ok := readID3At(f, 0, fileSize)
	if !ok {
		t.Fatal("应读到 ID3 头")
	}
	if len(tag) > id3MaxRead {
		t.Fatalf("读取长度 %d 超过上限 %d", len(tag), id3MaxRead)
	}
}

// 音频数据里偶然出现的「OggS」不能被当尾页（审计第六份 minor 3）。
func TestOggDurationRejectsBogusPageHeader(t *testing.T) {
	mk := func(version byte, segs byte, granule uint64) []byte {
		b := make([]byte, oggHeadSize)
		copy(b, "OggS")
		b[4] = version
		binary.LittleEndian.PutUint64(b[6:14], granule)
		b[26] = segs
		return b
	}
	cases := []struct {
		name string
		page []byte
		want float64
	}{
		{"version 非 0", mk(1, 0, 480000), 0},
		{"段表越界", mk(0, 200, 480000), 0},
		{"合法页", mk(0, 0, 480000), 10},
	}
	for _, c := range cases {
		p := filepath.Join(t.TempDir(), "x.ogg")
		if err := os.WriteFile(p, c.page, 0o644); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		got := oggDuration(f, int64(len(c.page)), 48000, false)
		f.Close()
		if got != c.want {
			t.Fatalf("%s：oggDuration=%v，期望 %v", c.name, got, c.want)
		}
	}
}

// valType 0 的 WM/PICTURE 用 Base64 写图片时也要能读出来（审计第六份 minor 4）。
func TestAsfPictureStringBase64(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0}
	enc := base64.StdEncoding.EncodeToString(png)
	if got := asfPictureString(enc); !bytes.Equal(got, png) {
		t.Fatalf("Base64 图片应能解出: % x", got)
	}
	if got := asfPictureString("not-base64!!"); got != nil {
		t.Fatalf("非法内容应返回 nil: % x", got)
	}
}
