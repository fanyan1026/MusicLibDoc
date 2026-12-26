package media

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func id3v23TIT2(title string) []byte {
	body := append([]byte{0}, []byte(title)...)
	frame := make([]byte, 10, 10+len(body))
	copy(frame[:4], "TIT2")
	binary.BigEndian.PutUint32(frame[4:8], uint32(len(body)))
	frame = append(frame, body...)
	size := len(frame)
	hdr := []byte{'I', 'D', '3', 3, 0, 0,
		byte((size >> 21) & 0x7F), byte((size >> 14) & 0x7F), byte((size >> 7) & 0x7F), byte(size & 0x7F)}
	return append(hdr, frame...)
}

func writeMinimalDSF(t *testing.T, metaPtr uint64, withTag bool) string {
	t.Helper()
	hdr := make([]byte, 28)
	copy(hdr[:4], "DSD ")
	binary.LittleEndian.PutUint64(hdr[4:12], 28)
	binary.LittleEndian.PutUint64(hdr[20:28], metaPtr)

	fmtb := make([]byte, 52)
	copy(fmtb[:4], "fmt ")
	binary.LittleEndian.PutUint64(fmtb[4:12], 52)
	binary.LittleEndian.PutUint32(fmtb[24:28], 2)
	binary.LittleEndian.PutUint32(fmtb[28:32], 44100)
	binary.LittleEndian.PutUint32(fmtb[32:36], 1)
	binary.LittleEndian.PutUint64(fmtb[36:44], 100)

	data := make([]byte, 12)
	copy(data[:4], "data")

	all := append(append(hdr, fmtb...), data...)
	if withTag {
		all = append(all, id3v23TIT2("Trailing Title")...)
	}
	binary.LittleEndian.PutUint64(all[12:20], uint64(len(all)))

	path := filepath.Join(t.TempDir(), "sample.dsf")
	if err := os.WriteFile(path, all, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadDSFTrailingID3WithoutMetaPointer(t *testing.T) {
	path := writeMinimalDSF(t, 0, true)
	info, err := ReadDSF(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "Trailing Title" {
		t.Fatalf("未回填 metadata pointer 的 DSF 标题=%q", info.Title)
	}
}

func TestReadDSFIgnoresStaleFileSize(t *testing.T) {
	path := writeMinimalDSF(t, 0, true)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// 模拟第三方工具把 header fileSize 留在旧值：标签读取仍应成功。
	binary.LittleEndian.PutUint64(raw[12:20], uint64(len(raw)/2))
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := ReadDSF(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "Trailing Title" {
		t.Fatalf("fileSize 未回填时标题=%q", info.Title)
	}
}

func TestReadDSFReportsTruncatedTrailingTag(t *testing.T) {
	path := writeMinimalDSF(t, 0, true)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw[:len(raw)-3], 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDSF(path); err == nil {
		t.Fatal("尾部 ID3 被截断时应报错，不能返回空标签")
	}
}

func TestReadDSFReportsBadMetadataPointer(t *testing.T) {
	path := writeMinimalDSF(t, 500, false)
	if _, err := ReadDSF(path); err == nil {
		t.Fatal("metadata pointer 越界且无尾部标签时应报错")
	}
	// pointer 指向文件内非 ID3 内容，也应报错而不是静默空标签。
	path2 := writeMinimalDSF(t, 90, false)
	if _, err := ReadDSF(path2); err == nil {
		t.Fatal("metadata pointer 指向非 ID3 内容时应报错")
	}
}
