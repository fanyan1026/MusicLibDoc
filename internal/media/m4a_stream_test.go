package media

import (
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestReadM4ASkipsLargeMdatBeforeMoov(t *testing.T) {
	top := M4AParseBoxes(m4aFixture, 0, len(m4aFixture))
	moov := M4AFindBox(top, "moov")
	if moov == nil {
		t.Skip("fixture 没有 moov")
	}
	moovBox := m4aFixture[moov.Start:moov.End]

	path := filepath.Join(t.TempDir(), "moov-after-mdat.m4a")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	// 32 位 size=1 + 64 位长度，构造一个 8MiB 的 mdat，payload 不实际写入。
	var hdr [16]byte
	binary.BigEndian.PutUint32(hdr[0:4], 1)
	copy(hdr[4:8], "mdat")
	const mdatSize = int64(8 << 20)
	binary.BigEndian.PutUint64(hdr[8:16], uint64(mdatSize))
	if _, err := f.Write(hdr[:]); err != nil {
		t.Fatal(err)
	}
	mdatStart := int64(0)
	if err := f.Truncate(mdatStart + mdatSize); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(moovBox); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	info, err := ReadM4A(path)
	if err != nil {
		t.Fatalf("moov 在 mdat 之后应能读取：%v", err)
	}
	if info.Codec != M4ACodec(moovBox) {
		t.Fatalf("编码识别不一致：got %q want %q", info.Codec, M4ACodec(moovBox))
	}
	if info.Size != mdatSize+int64(len(moovBox)) {
		t.Fatalf("文件大小统计错误：%d", info.Size)
	}

	// moov 在 mdat 之后：写标签只替换 moov，前面的大 mdat 必须原样流式复制。
	if err := UpdateM4ATags(path, map[string]string{"title": "Streaming Title"}, nil, false, nil); err != nil {
		t.Fatalf("流式写回失败：%v", err)
	}
	after, err := ReadM4A(path)
	if err != nil {
		t.Fatalf("写回后读取失败：%v", err)
	}
	if after.Title != "Streaming Title" {
		t.Fatalf("写回标题未生效：%q", after.Title)
	}
}
