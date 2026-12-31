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

func TestReadDSFSkipsTruncatedTrailingTagCandidate(t *testing.T) {
	path := writeMinimalDSF(t, 0, true)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw[:len(raw)-3], 0o600); err != nil {
		t.Fatal(err)
	}
	// 尾部的 ID3 候选被截断时跳过即可，不能把整首 DSF 判成读取失败。
	info, err := ReadDSF(path)
	if err != nil {
		t.Fatalf("截断的尾部 ID3 候选不应让整首文件读取失败：%v", err)
	}
	if info.Title != "" {
		t.Fatalf("截断候选不应解析出标题=%q", info.Title)
	}
}

// 真正的尾部 ID3 标签内部末尾混入一段像 ID3 头但声明长度越界的字节，
// 反向扫描命中该伪候选时应跳过继续向前，最终找到完整标签而不是整首失败。
func TestReadDSFSkipsTruncatedCandidateBeforeValidTag(t *testing.T) {
	valid := id3v23PaddedTag("Earlier Valid", 200)
	fake := []byte{'I', 'D', '3', 3, 0, 0, 0, 0, 0, 32} // 声明长度 42，但后面只剩 10 字节
	copy(valid[len(valid)-10:], fake)
	path := writeDSFWithTrailingTag(t, valid)
	info, err := ReadDSF(path)
	if err != nil {
		t.Fatalf("伪截断候选之前的完整标签应被找到：%v", err)
	}
	if info.Title != "Earlier Valid" {
		t.Fatalf("应命中前面的完整标签，标题=%q", info.Title)
	}
}

// 未打标签的 DSF 随机数据里可能出现 "ID3" + 版本号；头部校验不完整时不能
// 误当成截断标签，否则整首文件永远读不到标签。
func TestReadDSFIgnoresRandomID3LookingBytes(t *testing.T) {
	path := writeMinimalDSF(t, 0, false)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// 保留位非 0 / 版本修订非 0 / syncsafe 高位为 1 的伪 ID3 头都应被忽略。
	raw = append(raw, []byte{'I', 'D', '3', 3, 0, 0, 0x80, 0, 0, 0x10}...)
	binary.LittleEndian.PutUint64(raw[12:20], uint64(len(raw)))
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := ReadDSF(path)
	if err != nil {
		t.Fatalf("随机 ID3 字节不应被误判为截断标签：%v", err)
	}
	if info.Title != "" {
		t.Fatalf("未打标签的 DSF 不应读出标题=%q", info.Title)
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

func id3v23PaddedTag(title string, total int) []byte {
	if total < len(id3v23TIT2(title))+10 {
		panic("total too small")
	}
	out := make([]byte, total)
	copy(out, id3v23TIT2(title))
	body := total - 10
	out[6] = byte((body >> 21) & 0x7F)
	out[7] = byte((body >> 14) & 0x7F)
	out[8] = byte((body >> 7) & 0x7F)
	out[9] = byte(body & 0x7F)
	return out
}

func writeDSFWithTrailingTag(t *testing.T, tag []byte) string {
	t.Helper()
	path := writeMinimalDSF(t, 0, false)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, tag...)
	binary.LittleEndian.PutUint64(raw[12:20], uint64(len(raw)))
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadDSFTrailingTagLargerThan4MB(t *testing.T) {
	tag := id3v23PaddedTag("Big Cover Title", (5<<20)+123)
	path := writeDSFWithTrailingTag(t, tag)
	info, err := ReadDSF(path)
	if err != nil {
		t.Fatalf("超过 4MB 的尾部标签不应读取失败：%v", err)
	}
	if info.Title != "Big Cover Title" {
		t.Fatalf("超过 4MB 的尾部标签标题=%q", info.Title)
	}
}

func TestReadDSFTrailingTagCrossesChunkBoundary(t *testing.T) {
	// 基础 DSF 92 字节 + 65541 字节标签：标签头起点在末块起点前 5 字节，跨块。
	tag := id3v23PaddedTag("Chunk Boundary Title", trailingID3Chunk+5)
	if len(tag) != trailingID3Chunk+5 {
		t.Fatalf("测试标签长度=%d", len(tag))
	}
	path := writeDSFWithTrailingTag(t, tag)
	info, err := ReadDSF(path)
	if err != nil {
		t.Fatalf("跨块标签头应被重叠窗口命中：%v", err)
	}
	if info.Title != "Chunk Boundary Title" {
		t.Fatalf("跨块标签标题=%q", info.Title)
	}
}
