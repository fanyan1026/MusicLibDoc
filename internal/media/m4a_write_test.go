package media_test

import (
	"bytes"
	"encoding/binary"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// testTinyPNG 生成真正完整的 1×1 PNG：封面上限现在会校验 IEND，
// 原来 12 字节的假 PNG 头会被当成截断图拒绝。
func testTinyPNG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func testTinyJPEG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1, 1)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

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

func m4aCO64(offsets ...uint64) []byte {
	body := make([]byte, 8)
	binary.BigEndian.PutUint32(body[4:8], uint32(len(offsets)))
	for _, o := range offsets {
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], o)
		body = append(body, b[:]...)
	}
	return m4aBox("co64", body)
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
	top := media.M4AParseBoxes(data, 0, len(data))
	moovRef := media.M4AFindBox(top, "moov")
	trakRef := media.M4AFindBox(media.M4AParseBoxes(data, moovRef.Body, moovRef.End), "trak")
	mdiaRef := media.M4AFindBox(media.M4AParseBoxes(data, trakRef.Body, trakRef.End), "mdia")
	minfRef := media.M4AFindBox(media.M4AParseBoxes(data, mdiaRef.Body, mdiaRef.End), "minf")
	stblRef := media.M4AFindBox(media.M4AParseBoxes(data, minfRef.Body, minfRef.End), "stbl")
	stco := media.M4AFindBox(media.M4AParseBoxes(data, stblRef.Body, stblRef.End), "stco")
	if stco == nil {
		t.Fatal("未找到 stco box")
	}
	// body 起点 + 8 = version/flags(4) + entry_count(4)，其后是第一个 offset
	binary.BigEndian.PutUint32(data[stco.Body+8:stco.Body+12], off)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return []byte(mdatPayload)
}

func readSTCO(t *testing.T, data []byte) uint32 {
	t.Helper()
	top := media.M4AParseBoxes(data, 0, len(data))
	moov := media.M4AFindBox(top, "moov")
	if moov == nil {
		t.Fatal("缺少 moov")
	}
	trak := media.M4AFindBox(media.M4AParseBoxes(data, moov.Body, moov.End), "trak")
	if trak == nil {
		t.Fatal("缺少 trak")
	}
	mdia := media.M4AFindBox(media.M4AParseBoxes(data, trak.Body, trak.End), "mdia")
	minf := media.M4AFindBox(media.M4AParseBoxes(data, mdia.Body, mdia.End), "minf")
	stbl := media.M4AFindBox(media.M4AParseBoxes(data, minf.Body, minf.End), "stbl")
	stco := media.M4AFindBox(media.M4AParseBoxes(data, stbl.Body, stbl.End), "stco")
	if stco == nil || stco.Body+12 > stco.End {
		t.Fatal("缺少 stco")
	}
	return binary.BigEndian.Uint32(data[stco.Body+8 : stco.Body+12])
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
	pngData := testTinyPNG(t)
	updates := map[string]string{"title": "新标题", "artist": "平台歌手", "album": "平台专辑"}
	if err := media.UpdateM4ATags(p, updates, nil, false, pngData); err != nil {
		t.Fatal(err)
	}

	after, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	info, err := media.ReadM4A(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "新标题" || info.Artist != "平台歌手" || info.Album != "平台专辑" {
		t.Fatalf("标签未写回：%+v", info)
	}
	if !bytes.Equal(info.Cover, pngData) {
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
		if err := media.WriteAudioTagsWithCover(p, map[string]string{"artist": "分发歌手"}, nil, nil, false); err != nil {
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
	if err := media.UpdateM4ATags(p, map[string]string{"title": "裸文件标题"}, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	info, err := media.ReadM4A(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "裸文件标题" {
		t.Fatalf("无 udta/meta 时应创建并写入，得到 %q", info.Title)
	}
}

func TestRebuildM4AMetaWritesStandardHandler(t *testing.T) {
	ilst := m4aBox("ilst", m4aTextItem("\xa9nam", "标题"))
	metaBox := media.RebuildM4AMeta(nil, nil, ilst)
	top := media.M4AParseBoxes(metaBox, 0, len(metaBox))
	meta := media.M4AFindBox(top, "meta")
	if meta == nil {
		t.Fatal("应生成顶层 meta")
	}
	inner := media.M4AMetaInnerStart(metaBox, meta.Body, meta.End)
	kids := media.M4AParseBoxes(metaBox, inner, meta.End)
	hdlr := media.M4AFindBox(kids, "hdlr")
	if hdlr == nil {
		t.Fatal("meta 内应包含 hdlr")
	}
	payload := metaBox[hdlr.Body:hdlr.End]
	if len(payload) != 25 {
		t.Fatalf("hdlr payload 应为 25 字节，实际 %d", len(payload))
	}
	if string(payload[8:12]) != "mdir" || string(payload[12:16]) != "appl" || payload[24] != 0 {
		t.Fatalf("hdlr 字段不符：%q %q name=%v", payload[8:12], payload[12:16], payload[24])
	}
}

// QuickTime 风格裸 meta：头后直接就是 hdlr，没有 4 字节 version/flags。
// 写死 +4 会把 hdlr size 当成 box 长度，整段 ilst 找不到；读写两端都要认。
func TestM4ABareMetaReadWrite(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bare-meta.m4a")
	mdatPayload := buildM4AWithChunksStyle(t, p, true)

	// 读：裸 meta 的旧标题必须能读到。
	info, err := media.ReadM4A(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "旧标题" {
		t.Fatalf("裸 meta 读取失败，标题=%q", info.Title)
	}

	before, _ := os.ReadFile(p)
	oldOffset := readSTCO(t, before)

	// 写：裸 meta 保持裸结构（不能凭空塞 version/flags），标签/封面写回，stco 同步。
	pngData := testTinyPNG(t)
	if err := media.UpdateM4ATags(p, map[string]string{"title": "裸元标题", "artist": "裸元歌手"}, nil, false, pngData); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(p)
	info, err = media.ReadM4A(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "裸元标题" || info.Artist != "裸元歌手" {
		t.Fatalf("裸 meta 写回失败：%+v", info)
	}
	if !bytes.Equal(info.Cover, pngData) {
		t.Fatalf("裸 meta 封面未写回：%v", info.Cover)
	}

	// 结构校验：meta 内仍是裸 hdlr（头后 4:8 == "hdlr"），未被改成 FullBox。
	top := media.M4AParseBoxes(after, 0, len(after))
	moov := media.M4AFindBox(top, "moov")
	udta := media.M4AFindBox(media.M4AParseBoxes(after, moov.Body, moov.End), "udta")
	meta := media.M4AFindBox(media.M4AParseBoxes(after, udta.Body, udta.End), "meta")
	if meta == nil || meta.Body+8 > meta.End || string(after[meta.Body+4:meta.Body+8]) != "hdlr" {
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
	rec := scan.InspectTrackWithHint(p, "", scan.Config{}, scan.InspectHint{})
	if !rec.TagWritable {
		t.Fatalf("M4A 应可写标签，tag_writable=%v", rec.TagWritable)
	}
}

func m4aSTCORefs(data []byte, moov *media.M4ABoxRef) []media.M4ABoxRef {
	var out []media.M4ABoxRef
	for _, tr := range media.M4AParseBoxes(data, moov.Body, moov.End) {
		if tr.Typ != "trak" {
			continue
		}
		mdia := media.M4AFindBox(media.M4AParseBoxes(data, tr.Body, tr.End), "mdia")
		if mdia == nil {
			continue
		}
		minf := media.M4AFindBox(media.M4AParseBoxes(data, mdia.Body, mdia.End), "minf")
		if minf == nil {
			continue
		}
		stbl := media.M4AFindBox(media.M4AParseBoxes(data, minf.Body, minf.End), "stbl")
		if stbl == nil {
			continue
		}
		if stco := media.M4AFindBox(media.M4AParseBoxes(data, stbl.Body, stbl.End), "stco"); stco != nil {
			out = append(out, *stco)
		}
	}
	return out
}

func TestUpdateM4ATagsMixedMdatPatchesOnlyShiftedChunks(t *testing.T) {
	newTrak := func() []byte {
		return m4aBox("trak", m4aBox("mdia", m4aBox("minf", m4aBox("stbl", m4aSTCO(0)))))
	}
	ilst := m4aBox("ilst", m4aTextItem("\xa9nam", "旧"))
	meta := m4aBox("meta", []byte{0, 0, 0, 0}, m4aBox("hdlr"), ilst)
	moov := m4aBox("moov", newTrak(), newTrak(), m4aBox("udta", meta))
	ftyp := m4aBox("ftyp", []byte("M4A "))
	payloadA := []byte("AUDIO-BEFORE-MOOV-UNIQUE")
	payloadB := []byte("AUDIO-AFTER-MOOV-UNIQUE")
	mdatA := m4aBox("mdat", payloadA)
	mdatB := m4aBox("mdat", payloadB)
	data := append([]byte(nil), ftyp...)
	data = append(data, mdatA...)
	moovStart := len(data)
	data = append(data, moov...)
	moovEnd := len(data)
	data = append(data, mdatB...)
	oldA := len(ftyp) + 8
	oldB := moovEnd + 8

	top := media.M4AParseBoxes(data, 0, len(data))
	mv := media.M4AFindBox(top, "moov")
	if mv == nil || mv.Start != moovStart {
		t.Fatal("夹具缺少预期 moov")
	}
	refs := m4aSTCORefs(data, mv)
	if len(refs) != 2 {
		t.Fatalf("夹具应有两条 stco，实际 %d", len(refs))
	}
	binary.BigEndian.PutUint32(data[refs[0].Body+8:refs[0].Body+12], uint32(oldA))
	binary.BigEndian.PutUint32(data[refs[1].Body+8:refs[1].Body+12], uint32(oldB))
	p := filepath.Join(t.TempDir(), "mixed-mdat.m4a")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := media.UpdateM4ATags(p, map[string]string{"title": "一个明显更长的新标题"}, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	mv = media.M4AFindBox(media.M4AParseBoxes(after, 0, len(after)), "moov")
	refs = m4aSTCORefs(after, mv)
	if len(refs) != 2 {
		t.Fatalf("重写后应有两条 stco，实际 %d", len(refs))
	}
	gotA := int(binary.BigEndian.Uint32(after[refs[0].Body+8 : refs[0].Body+12]))
	gotB := int(binary.BigEndian.Uint32(after[refs[1].Body+8 : refs[1].Body+12]))
	if gotA != oldA || gotA != bytes.Index(after, payloadA) {
		t.Fatalf("前置 mdat 偏移不应改变：old=%d got=%d actual=%d", oldA, gotA, bytes.Index(after, payloadA))
	}
	if gotB != bytes.Index(after, payloadB) || gotB <= oldB {
		t.Fatalf("后置 mdat 偏移未正确调整：old=%d got=%d actual=%d", oldB, gotB, bytes.Index(after, payloadB))
	}
}

func m4aCoverDataType(t *testing.T, data []byte) uint32 {
	t.Helper()
	moov := media.M4AFindBox(media.M4AParseBoxes(data, 0, len(data)), "moov")
	if moov == nil {
		t.Fatal("缺少 moov")
	}
	udta := media.M4AFindBox(media.M4AParseBoxes(data, moov.Body, moov.End), "udta")
	if udta == nil {
		t.Fatal("缺少 udta")
	}
	meta := media.M4AFindBox(media.M4AParseBoxes(data, udta.Body, udta.End), "meta")
	if meta == nil {
		t.Fatal("缺少 meta")
	}
	inner := media.M4AMetaInnerStart(data, meta.Body, meta.End)
	ilst := media.M4AFindBox(media.M4AParseBoxes(data, inner, meta.End), "ilst")
	if ilst == nil {
		t.Fatal("缺少 ilst")
	}
	covr := media.M4AFindBox(media.M4AParseBoxes(data, ilst.Body, ilst.End), "covr")
	if covr == nil {
		t.Fatal("缺少 covr")
	}
	dataBox := media.M4AFindBox(media.M4AParseBoxes(data, covr.Body, covr.End), "data")
	if dataBox == nil || dataBox.Body+4 > dataBox.End {
		t.Fatal("缺少 covr/data 类型")
	}
	return binary.BigEndian.Uint32(data[dataBox.Body : dataBox.Body+4])
}

func TestUpdateM4ATagsConvertsGIFAndWebPToJPEG(t *testing.T) {
	for name, source := range map[string][]byte{"GIF": testGIFCover(t), "WebP": testWebPCover(t)} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "cover.m4a")
			buildM4AWithChunks(t, p)
			if err := media.UpdateM4ATags(p, nil, nil, false, source); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if got := m4aCoverDataType(t, raw); got != 13 {
				t.Fatalf("转换后 covr/data 类型应为 JPEG(13)，实际 %d", got)
			}
			info, err := media.ReadM4A(p)
			if err != nil {
				t.Fatal(err)
			}
			assertJPEGCover(t, info.Cover)
		})
	}
}

// 源文件含多个 ©lyr item 时，写入新歌词只能保留一个，不能逐个替换成重复歌词。
func TestUpdateM4ADeduplicatesLyricItems(t *testing.T) {
	p := filepath.Join(t.TempDir(), "dup-lyric.m4a")
	ilst := m4aBox("ilst",
		m4aTextItem("\xa9nam", "歌名"),
		m4aTextItem("\xa9lyr", "旧歌词一"),
		m4aTextItem("\xa9lyr", "旧歌词二"),
	)
	meta := m4aBox("meta", []byte{0, 0, 0, 0}, m4aBox("hdlr"), ilst)
	moov := m4aBox("moov", m4aBox("udta", meta))
	if err := os.WriteFile(p, moov, 0o600); err != nil {
		t.Fatal(err)
	}
	lyrics := "新歌词"
	if err := media.UpdateM4ATags(p, map[string]string{}, &lyrics, false, nil); err != nil {
		t.Fatal(err)
	}
	info, err := media.ReadM4A(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Lyrics) != 1 || info.Lyrics[0].Text != lyrics {
		t.Fatalf("应只保留一条新歌词，实际 %+v", info.Lyrics)
	}
}

func TestUpdateM4ADeduplicatesCoverItems(t *testing.T) {
	p := filepath.Join(t.TempDir(), "dup-cover.m4a")
	img := testTinyPNG(t)
	covr := media.BuildM4ACoverItem(img)
	ilst := m4aBox("ilst",
		m4aTextItem("\xa9nam", "歌名"),
		covr,
		covr,
	)
	meta := m4aBox("meta", []byte{0, 0, 0, 0}, m4aBox("hdlr"), ilst)
	moov := m4aBox("moov", m4aBox("udta", meta))
	if err := os.WriteFile(p, moov, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := media.UpdateM4ATags(p, map[string]string{}, nil, false, img); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	top := media.M4AParseBoxes(data, 0, len(data))
	mv := media.M4AFindBox(top, "moov")
	if mv == nil {
		t.Fatal("缺少 moov")
	}
	udta := media.M4AFindBox(media.M4AParseBoxes(data, mv.Body, mv.End), "udta")
	if udta == nil {
		t.Fatal("缺少 udta")
	}
	metaBox := media.M4AFindBox(media.M4AParseBoxes(data, udta.Body, udta.End), "meta")
	if metaBox == nil {
		t.Fatal("缺少 meta")
	}
	inner := media.M4AMetaInnerStart(data, metaBox.Body, metaBox.End)
	ilstBox := media.M4AFindBox(media.M4AParseBoxes(data, inner, metaBox.End), "ilst")
	if ilstBox == nil {
		t.Fatal("缺少 ilst")
	}
	count := 0
	for _, b := range media.M4AParseBoxes(data, ilstBox.Body, ilstBox.End) {
		if b.Typ == "covr" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("应只保留一个 covr，实际 %d", count)
	}
}

func TestPatchM4AChunkOffsetsRejectsUint32Overflow(t *testing.T) {
	data := m4aSTCO(0xfffffffe)
	if err := media.PatchM4AChunkOffsetsInRange(data, 0, len(data), 10, 0, 0); err == nil {
		t.Fatal("stco 32 位偏移调整溢出必须报错")
	}
	ok := m4aSTCO(100)
	if err := media.PatchM4AChunkOffsetsInRange(ok, 0, len(ok), 10, 0, 0); err != nil {
		t.Fatalf("正常偏移调整不应失败：%v", err)
	}
	if got := binary.BigEndian.Uint32(ok[16:20]); got != 110 {
		t.Fatalf("偏移应调整为 110，实际 %d", got)
	}
}

func TestPatchM4AChunkOffsetsCo64SkipsOutOfRangeHugeOffset(t *testing.T) {
	huge := uint64(1) << 63
	data := m4aCO64(huge, 100)
	if err := media.PatchM4AChunkOffsetsInRange(data, 0, len(data), 10, 0, 1000); err != nil {
		t.Fatalf("范围外的畸形 co64 偏移不应导致整次失败：%v", err)
	}
	gotHuge := binary.BigEndian.Uint64(data[16:24])
	gotIn := binary.BigEndian.Uint64(data[24:32])
	if gotHuge != huge {
		t.Fatalf("范围外偏移不应被改动：%d", gotHuge)
	}
	if gotIn != 110 {
		t.Fatalf("范围内偏移应调整为 110，实际 %d", gotIn)
	}
	if err := media.PatchM4AChunkOffsetsInRange(data, 0, len(data), 10, 0, 0); err == nil {
		t.Fatal("范围内的 co64 溢出仍必须报错")
	}
}

func TestPatchM4AChunkOffsetsRejectsMalformedBox(t *testing.T) {
	// 声明长度超出容器范围：以前 MP4BoxAt 失败会 return nil 静默成功。
	bad := make([]byte, 16)
	binary.BigEndian.PutUint32(bad[0:4], 1024)
	copy(bad[4:8], "moov")
	copy(bad[8:12], "trak")
	binary.BigEndian.PutUint32(bad[8:12], 1024)
	copy(bad[12:16], "stco")
	if err := media.PatchM4AChunkOffsetsInRange(bad, 0, len(bad), 10, 0, 0); err == nil {
		t.Fatal("截断/畸形 box 必须返回错误，不能静默提交错位偏移")
	}
	// 容器尾不足 8 字节的全 0 填充视为正常结束；非 0 残片必须报错。
	ok := m4aSTCO(100)
	ok = append(ok, 0, 0, 0)
	ok[4] = 'm'
	ok[5] = 'o'
	ok[6] = 'o'
	ok[7] = 'v'
	ok[0] = 0
	ok[1] = 0
	ok[2] = 0
	ok[3] = uint8(len(ok))
	if err := media.PatchM4AChunkOffsetsInRange(ok, 0, len(ok), 10, 0, 0); err != nil {
		t.Fatalf("全 0 对齐填充不应报错：%v", err)
	}
	badTail := m4aSTCO(100)
	// 声明的 box 到 20 字节为止，后面多出的 3 个非 0 字节是容器尾残片。
	badTail = append(badTail, 1, 2, 3)
	if err := media.PatchM4AChunkOffsetsInRange(badTail, 0, len(badTail), 10, 0, 0); err == nil {
		t.Fatal("非 0 尾部残片必须返回错误")
	}
	// stco 声明条目数超过 box 实际容纳数量。
	shortCount := m4aSTCO(100)
	binary.BigEndian.PutUint32(shortCount[12:16], 5)
	if err := media.PatchM4AChunkOffsetsInRange(shortCount, 0, len(shortCount), 10, 0, 0); err == nil {
		t.Fatal("stco 条目数超出 box 范围必须报错")
	}
}
