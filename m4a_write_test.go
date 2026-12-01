package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func m4aSTCO(offsets ...uint32) []byte {
	body := make([]byte, 8)
	binary.BigEndian.PutUint32(body[4:8], uint32(len(offsets)))
	for _, o := range offsets {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], o)
		body = append(body, b[:]...)
	}
	return m4aBox("stco", body)
}

// 构造 ftyp + moov(trak>mdia>minf>stbl>stco) + mdat 的典型文件，
// moov 在 mdat 之前——写标签后 moov 变长，stco 必须同步 +delta。
func buildM4AWithChunks(t *testing.T, p string) []byte {
	return buildM4AWithChunksStyle(t, p, false)
}

// bareMeta=true 时构造 QuickTime 风格裸 meta（头后直接 hdlr/ilst，无 version/flags）。
func buildM4AWithChunksStyle(t *testing.T, p string, bareMeta bool) []byte {
	t.Helper()
	const mdatPayload = "AUDIO-DATA-AT-1000"
	// 先放一个占位 mdat，稍后回填真实偏移（chunk offset 指向 mdat payload 起点）。
	stbl := m4aBox("stbl", m4aSTCO(0))
	minf := m4aBox("minf", stbl)
	mdia := m4aBox("mdia", minf)
	trak := m4aBox("trak", mdia)
	ilst := m4aBox("ilst", m4aTextItem("\xa9nam", "旧标题"))
	var meta []byte
	if bareMeta {
		meta = m4aBox("meta", m4aBox("hdlr", make([]byte, 8)), ilst)
	} else {
		meta = m4aBox("meta", []byte{0, 0, 0, 0}, m4aBox("hdlr"), ilst)
	}
	udta := m4aBox("udta", meta)
	moov := m4aBox("moov", trak, udta)
	ftyp := m4aBox("ftyp", []byte("M4A "))
	mdat := m4aBox("mdat", []byte(mdatPayload))
	data := append(append(append([]byte(nil), ftyp...), moov...), mdat...)

	// 回填 stco：指向 mdat payload（mdat box 起点 + 8）
	mdatStart := len(ftyp) + len(moov)
	off := uint32(mdatStart + 8)
	top := m4aParseBoxes(data, 0, len(data))
	moovRef := m4aFindBox(top, "moov")
	trakRef := m4aFindBox(m4aParseBoxes(data, moovRef.body, moovRef.end), "trak")
	mdiaRef := m4aFindBox(m4aParseBoxes(data, trakRef.body, trakRef.end), "mdia")
	minfRef := m4aFindBox(m4aParseBoxes(data, mdiaRef.body, mdiaRef.end), "minf")
	stblRef := m4aFindBox(m4aParseBoxes(data, minfRef.body, minfRef.end), "stbl")
	stco := m4aFindBox(m4aParseBoxes(data, stblRef.body, stblRef.end), "stco")
	if stco == nil {
		t.Fatal("未找到 stco box")
	}
	// body 起点 + 8 = version/flags(4) + entry_count(4)，其后是第一个 offset
	binary.BigEndian.PutUint32(data[stco.body+8:stco.body+12], off)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return []byte(mdatPayload)
}

func readSTCO(t *testing.T, data []byte) uint32 {
	t.Helper()
	top := m4aParseBoxes(data, 0, len(data))
	moov := m4aFindBox(top, "moov")
	if moov == nil {
		t.Fatal("缺少 moov")
	}
	trak := m4aFindBox(m4aParseBoxes(data, moov.body, moov.end), "trak")
	if trak == nil {
		t.Fatal("缺少 trak")
	}
	mdia := m4aFindBox(m4aParseBoxes(data, trak.body, trak.end), "mdia")
	minf := m4aFindBox(m4aParseBoxes(data, mdia.body, mdia.end), "minf")
	stbl := m4aFindBox(m4aParseBoxes(data, minf.body, minf.end), "stbl")
	stco := m4aFindBox(m4aParseBoxes(data, stbl.body, stbl.end), "stco")
	if stco == nil || stco.body+12 > stco.end {
		t.Fatal("缺少 stco")
	}
	return binary.BigEndian.Uint32(data[stco.body+8 : stco.body+12])
}

func TestUpdateM4ATagsAndCover(t *testing.T) {
	p := filepath.Join(t.TempDir(), "song.m4a")
	mdatPayload := buildM4AWithChunks(t, p)
	before, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	oldOffset := readSTCO(t, before)
	oldMdatPos := bytes.Index(before, mdatPayload)
	if oldMdatPos < 0 || int(oldOffset) != oldMdatPos {
		t.Fatalf("构造失败：stco=%d mdat payload=%d", oldOffset, oldMdatPos)
	}

	// 1x1 PNG
	png := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 1, 2, 3, 4}
	updates := map[string]string{"title": "新标题", "artist": "平台歌手", "album": "平台专辑"}
	if err := updateM4ATags(p, updates, nil, false, png); err != nil {
		t.Fatal(err)
	}

	after, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	info, err := readM4A(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "新标题" || info.Artist != "平台歌手" || info.Album != "平台专辑" {
		t.Fatalf("标签未写回：%+v", info)
	}
	if !bytes.Equal(info.Cover, png) {
		t.Fatalf("封面未写回：%v", info.Cover)
	}

	// moov 变长后 mdat 后移，stco 必须指向新的 mdat payload。
	newMdatPos := bytes.Index(after, mdatPayload)
	newOffset := readSTCO(t, after)
	if newMdatPos < 0 || int(newOffset) != newMdatPos {
		t.Fatalf("chunk 偏移未修正：stco=%d mdat payload=%d", newOffset, newMdatPos)
	}
	if newOffset <= oldOffset {
		t.Fatalf("stco 应随 moov 变长而增大：%d -> %d", oldOffset, newOffset)
	}
	// 音频数据本身一字未改
	if !bytes.Contains(after, mdatPayload) {
		t.Fatal("mdat 音频数据被破坏")
	}
}

func TestUpdateM4ATagsViaDispatcher(t *testing.T) {
	for _, ext := range []string{".m4a", ".m4b", ".mp4"} {
		p := filepath.Join(t.TempDir(), "song"+ext)
		buildM4AWithChunks(t, p)
		if err := writeAudioTagsWithCover(p, map[string]string{"artist": "分发歌手"}, nil, nil, false); err != nil {
			t.Fatalf("%s 分发写回失败：%v", ext, err)
		}
	}
}

func TestUpdateM4ATagsCreatesMetaWhenMissing(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bare.m4a")
	moov := m4aBox("moov", m4aBox("mvhd", make([]byte, 20)))
	mdat := m4aBox("mdat", []byte("audio"))
	if err := os.WriteFile(p, append(moov, mdat...), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := updateM4ATags(p, map[string]string{"title": "裸文件标题"}, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	info, err := readM4A(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "裸文件标题" {
		t.Fatalf("无 udta/meta 时应创建并写入，得到 %q", info.Title)
	}
}

// QuickTime 风格裸 meta：头后直接就是 hdlr，没有 4 字节 version/flags。
// 写死 +4 会把 hdlr size 当成 box 长度，整段 ilst 找不到；读写两端都要认。
func TestM4ABareMetaReadWrite(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bare-meta.m4a")
	mdatPayload := buildM4AWithChunksStyle(t, p, true)

	// 读：裸 meta 的旧标题必须能读到。
	info, err := readM4A(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "旧标题" {
		t.Fatalf("裸 meta 读取失败，标题=%q", info.Title)
	}

	before, _ := os.ReadFile(p)
	oldOffset := readSTCO(t, before)

	// 写：裸 meta 保持裸结构（不能凭空塞 version/flags），标签/封面写回，stco 同步。
	png := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 1, 2, 3, 4}
	if err := updateM4ATags(p, map[string]string{"title": "裸元标题", "artist": "裸元歌手"}, nil, false, png); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(p)
	info, err = readM4A(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "裸元标题" || info.Artist != "裸元歌手" {
		t.Fatalf("裸 meta 写回失败：%+v", info)
	}
	if !bytes.Equal(info.Cover, png) {
		t.Fatalf("裸 meta 封面未写回：%v", info.Cover)
	}

	// 结构校验：meta 内仍是裸 hdlr（头后 4:8 == "hdlr"），未被改成 FullBox。
	top := m4aParseBoxes(after, 0, len(after))
	moov := m4aFindBox(top, "moov")
	udta := m4aFindBox(m4aParseBoxes(after, moov.body, moov.end), "udta")
	meta := m4aFindBox(m4aParseBoxes(after, udta.body, udta.end), "meta")
	if meta == nil || meta.body+8 > meta.end || string(after[meta.body+4:meta.body+8]) != "hdlr" {
		t.Fatal("裸 meta 被改成了 FullBox 结构")
	}
	newMdatPos := bytes.Index(after, mdatPayload)
	newOffset := readSTCO(t, after)
	if newMdatPos < 0 || int(newOffset) != newMdatPos || newOffset <= oldOffset {
		t.Fatalf("裸 meta chunk 偏移未修正：stco=%d mdat payload=%d（原 %d）", newOffset, newMdatPos, oldOffset)
	}
}

func TestTagWritableIncludesM4A(t *testing.T) {
	// 直接验证 scan_inspect 的判定结果：构造一个带 M4A 扩展名的最小文件。
	p := filepath.Join(t.TempDir(), "song.m4a")
	ilst := m4aBox("ilst", m4aTextItem("\xa9nam", "曲"))
	meta := m4aBox("meta", []byte{0, 0, 0, 0}, ilst)
	moov := m4aBox("moov", m4aBox("udta", meta))
	if err := os.WriteFile(p, moov, 0o600); err != nil {
		t.Fatal(err)
	}
	rec := inspectTrack(p, "", Obj{})
	if b, _ := rec["tag_writable"].(bool); !b {
		t.Fatalf("M4A 应可写标签，tag_writable=%v", rec["tag_writable"])
	}
}
