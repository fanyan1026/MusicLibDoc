package main

import (
	"bytes"
	"encoding/binary"
	"github.com/fanyan1026/MusicLibDoc/internal/httpapi"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"os"
	"path/filepath"
	"testing"
)

// 构造 moov 在文件尾的 M4A（ftyp + mdat + moov），stco 指向 mdat payload。
// 这是 ffmpeg 默认产出的布局，浏览器读不到文件尾的 moov → 时长 0/0、无法播放。
func buildTailMoovM4A(t *testing.T, codec string) (data []byte, mdatPayload []byte) {
	t.Helper()
	payload := []byte("AUDIO-DATA-AT-TAIL-1234567890")
	mdatPayload = payload

	// stsd：FullBox(version/flags + entry_count=1) + 采样条目（编码类型）。
	stsdBody := make([]byte, 8)
	binary.BigEndian.PutUint32(stsdBody[4:8], 1)
	stsdBody = append(stsdBody, m4aBox(codec, make([]byte, 8))...)
	// stbl 同时含 stsd（编码识别）与 stco（chunk 偏移）。
	stbl := m4aBox("stbl", m4aBox("stsd", stsdBody), m4aSTCO(0))
	minf := m4aBox("minf", stbl)
	mdia := m4aBox("mdia", minf)
	trak2 := m4aBox("trak", mdia)

	ilst := m4aBox("ilst", m4aTextItem("\xa9nam", "试听曲"))
	meta := m4aBox("meta", []byte{0, 0, 0, 0}, m4aBox("hdlr"), ilst)
	udta := m4aBox("udta", meta)
	moov := m4aBox("moov", trak2, udta)

	ftyp := m4aBox("ftyp", []byte("M4A "))
	mdat := m4aBox("mdat", payload)
	out := append(append(append([]byte(nil), ftyp...), mdat...), moov...)

	// 回填 stco：指向 mdat payload 起点。
	mdatStart := len(ftyp)
	off := uint32(mdatStart + 8)
	tops := media.M4AParseBoxes(out, 0, len(out))
	mv := media.M4AFindBox(tops, "moov")
	tr := media.M4AFindBox(media.M4AParseBoxes(out, mv.Body, mv.End), "trak")
	mm := media.M4AFindBox(media.M4AParseBoxes(out, tr.Body, tr.End), "mdia")
	mi := media.M4AFindBox(media.M4AParseBoxes(out, mm.Body, mm.End), "minf")
	sb := media.M4AFindBox(media.M4AParseBoxes(out, mi.Body, mi.End), "stbl")
	sc := media.M4AFindBox(media.M4AParseBoxes(out, sb.Body, sb.End), "stco")
	if sc == nil || sc.Body+12 > sc.End {
		t.Fatal("夹具缺少 stco")
	}
	binary.BigEndian.PutUint32(out[sc.Body+8:sc.Body+12], off)
	return out, payload
}

func readSTCOFrom(t *testing.T, data []byte) uint32 {
	t.Helper()
	tops := media.M4AParseBoxes(data, 0, len(data))
	mv := media.M4AFindBox(tops, "moov")
	tr := media.M4AFindBox(media.M4AParseBoxes(data, mv.Body, mv.End), "trak")
	mm := media.M4AFindBox(media.M4AParseBoxes(data, tr.Body, tr.End), "mdia")
	mi := media.M4AFindBox(media.M4AParseBoxes(data, mm.Body, mm.End), "minf")
	sb := media.M4AFindBox(media.M4AParseBoxes(data, mi.Body, mi.End), "stbl")
	sc := media.M4AFindBox(media.M4AParseBoxes(data, sb.Body, sb.End), "stco")
	if sc == nil || sc.Body+12 > sc.End {
		t.Fatal("缺少 stco")
	}
	return binary.BigEndian.Uint32(data[sc.Body+8 : sc.Body+12])
}

func TestM4AFaststartRearrangesAndFixesOffsets(t *testing.T) {
	orig, _ := buildTailMoovM4A(t, "mp4a")
	oldOff := readSTCOFrom(t, orig)

	fast := httpapi.M4AFaststart(orig)
	if fast == nil {
		t.Fatal("moov 在尾却未重排")
	}
	tops := media.M4AParseBoxes(fast, 0, len(fast))
	var moovStart, mdatStart int
	for _, b := range tops {
		if b.Typ == "moov" {
			moovStart = b.Start
		}
		if b.Typ == "mdat" && mdatStart == 0 {
			mdatStart = b.Start
		}
	}
	if moovStart == 0 || mdatStart == 0 || moovStart >= mdatStart {
		t.Fatalf("moov 未前置：moov=%d mdat=%d", moovStart, mdatStart)
	}
	if len(fast) != len(orig) {
		t.Fatalf("重排改变长度 %d->%d", len(orig), len(fast))
	}
	newOff := readSTCOFrom(t, fast)
	if int(newOff) != bytes.Index(fast, []byte("AUDIO-DATA-AT-TAIL")) {
		t.Fatalf("stco 未同步修正：%d（原 %d）", newOff, oldOff)
	}
	if newOff <= oldOff {
		t.Fatalf("moov 前移后 mdat 应后移，stco 应增大：%d -> %d", oldOff, newOff)
	}
	// 重排后标签/时长仍可读。
	p := filepath.Join(t.TempDir(), "fast.m4a")
	if err := os.WriteFile(p, fast, 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := media.ReadM4A(p)
	if err != nil || info.Title != "试听曲" {
		t.Fatalf("重排后标签读取失败：%+v err=%v", info, err)
	}
}

func TestM4AFaststartMixedMdatPatchesOnlyMovedChunks(t *testing.T) {
	newTrak := func() []byte {
		return m4aBox("trak", m4aBox("mdia", m4aBox("minf", m4aBox("stbl", m4aSTCO(0)))))
	}
	moov := m4aBox("moov", newTrak(), newTrak())
	ftyp := m4aBox("ftyp", []byte("M4A "))
	payloadA := []byte("FASTSTART-BEFORE-MOOV")
	payloadB := []byte("FASTSTART-AFTER-MOOV")
	data := append([]byte(nil), ftyp...)
	data = append(data, m4aBox("mdat", payloadA)...)
	moovStart := len(data)
	data = append(data, moov...)
	moovEnd := len(data)
	data = append(data, m4aBox("mdat", payloadB)...)
	oldA, oldB := len(ftyp)+8, moovEnd+8
	mv := media.M4AFindBox(media.M4AParseBoxes(data, 0, len(data)), "moov")
	refs := m4aSTCORefs(data, mv)
	if len(refs) != 2 {
		t.Fatalf("夹具应有两条 stco，实际 %d", len(refs))
	}
	binary.BigEndian.PutUint32(data[refs[0].Body+8:refs[0].Body+12], uint32(oldA))
	binary.BigEndian.PutUint32(data[refs[1].Body+8:refs[1].Body+12], uint32(oldB))

	fast := httpapi.M4AFaststart(data)
	if fast == nil {
		t.Fatal("混合 mdat 布局未执行 faststart")
	}
	mv = media.M4AFindBox(media.M4AParseBoxes(fast, 0, len(fast)), "moov")
	refs = m4aSTCORefs(fast, mv)
	gotA := int(binary.BigEndian.Uint32(fast[refs[0].Body+8 : refs[0].Body+12]))
	gotB := int(binary.BigEndian.Uint32(fast[refs[1].Body+8 : refs[1].Body+12]))
	if gotA != oldA+moovEnd-moovStart || gotA != bytes.Index(fast, payloadA) {
		t.Fatalf("被移动的前置 mdat 偏移错误：old=%d got=%d actual=%d", oldA, gotA, bytes.Index(fast, payloadA))
	}
	if gotB != oldB || gotB != bytes.Index(fast, payloadB) {
		t.Fatalf("未移动的后置 mdat 偏移被改写：old=%d got=%d actual=%d", oldB, gotB, bytes.Index(fast, payloadB))
	}
}

func TestM4AFaststartAlreadyFastIsNoop(t *testing.T) {
	// moov 已在 mdat 前时不应改动。
	stbl := m4aBox("stbl", m4aSTCO(8))
	mdia := m4aBox("mdia", m4aBox("minf", stbl))
	moov := m4aBox("moov", m4aBox("trak", mdia))
	data := append(append([]byte(nil), moov...), m4aBox("mdat", []byte("audio"))...)
	if got := httpapi.M4AFaststart(data); got != nil {
		t.Fatal("已 faststart 的文件不应重排")
	}
}

func TestM4ACodecAndTranscodeDecision(t *testing.T) {
	// stsd 里的编码必须被识别：alac 要转码，mp4a(AAC) 直连。
	cases := []struct {
		codec     string
		wantCode  string
		transcode bool
	}{
		{"mp4a", "mp4a", false},
		{"alac", "alac", true},
	}
	for _, c := range cases {
		data, _ := buildTailMoovM4A(t, c.codec)
		p := filepath.Join(t.TempDir(), "song.m4a")
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		info, err := media.ReadM4A(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Codec != c.wantCode {
			t.Fatalf("编码识别：%s 期望 %q 得到 %q", c.codec, c.wantCode, info.Codec)
		}
		// 走内置兜底（无 ffprobe 场景）：codec 从 stsd 拿到，ALAC 仍判转码。
		r := Obj{"sample_rate": 44100, "channels": 1}
		if info.Codec != "" {
			r["codec"] = info.Codec
		}
		if got := httpapi.NeedsTranscode(r); got != c.transcode {
			t.Fatalf("%s 转码判定：期望 %v 得到 %v", c.codec, c.transcode, got)
		}
	}
}

// TestNeedsTranscodeBrowserSupported 锁定回归：浏览器原生支持的编码（尤其 FLAC）
// 不能因为 codec 字段被探到就强制转码——那会让所有 FLAC 试听无端走 ffmpeg 转码。
func TestNeedsTranscodeBrowserSupported(t *testing.T) {
	cases := []struct {
		name string
		info Obj
		want bool
	}{
		{"flac", Obj{"sample_rate": 44100, "bits": 16, "channels": 2, "codec": "flac"}, false},
		{"aac", Obj{"sample_rate": 44100, "bits": 16, "channels": 2, "codec": "aac"}, false},
		{"mp3", Obj{"sample_rate": 44100, "bits": 16, "channels": 2, "codec": "mp3"}, false},
		{"alac", Obj{"sample_rate": 44100, "bits": 16, "channels": 2, "codec": "alac"}, true},
		{"flac-24bit", Obj{"sample_rate": 44100, "bits": 24, "channels": 2, "codec": "flac"}, false},
		{"flac-32bit", Obj{"sample_rate": 44100, "bits": 32, "channels": 2, "codec": "flac"}, true},
		{"flac-5.1", Obj{"sample_rate": 44100, "bits": 16, "channels": 6, "codec": "flac"}, true},
	}
	for _, c := range cases {
		if got := httpapi.NeedsTranscode(c.info); got != c.want {
			t.Fatalf("%s：期望转码=%v 得到 %v", c.name, c.want, got)
		}
	}
}
