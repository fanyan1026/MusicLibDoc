package playback_test

import (
	"bytes"
	"encoding/binary"
	"github.com/fanyan1026/MusicLibDoc/internal/playback"
	"os"
	"path/filepath"
	"testing"
)

// flacPictureFile 构造只有单个 PICTURE 块的 FLAC 头，dataLen 可以故意写错。
func flacPictureFile(t *testing.T, dataLen uint32) string {
	t.Helper()
	jpeg := []byte{0xff, 0xd8, 0xff, 0x01, 0x02}
	var body bytes.Buffer
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], 3) // picture type
	body.Write(n[:])
	binary.BigEndian.PutUint32(n[:], uint32(len("image/jpeg")))
	body.Write(n[:])
	body.WriteString("image/jpeg")
	binary.BigEndian.PutUint32(n[:], 0) // description length
	body.Write(n[:])
	body.Write(make([]byte, 16)) // width/height/depth/colors
	binary.BigEndian.PutUint32(n[:], dataLen)
	body.Write(n[:])
	body.Write(jpeg)

	var out bytes.Buffer
	out.WriteString("fLaC")
	out.WriteByte(0x86) // last metadata block + PICTURE
	out.WriteByte(byte(len(body.Bytes()) >> 16))
	out.WriteByte(byte(len(body.Bytes()) >> 8))
	out.WriteByte(byte(len(body.Bytes())))
	out.Write(body.Bytes())
	out.WriteByte(0xff) // 最小音频帧占位
	p := filepath.Join(t.TempDir(), "picture.flac")
	if err := os.WriteFile(p, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFlacBadPictureValidAndTruncated(t *testing.T) {
	jpeg := []byte{0xff, 0xd8, 0xff, 0x01, 0x02}
	if playback.BadPicture(flacPictureFile(t, uint32(len(jpeg)))) {
		t.Fatal("正常 JPEG 封面不应判为坏封面")
	}
	if !playback.BadPicture(flacPictureFile(t, 4096)) {
		t.Fatal("声明长度远超实际数据的 PICTURE 必须判为坏封面")
	}
}
