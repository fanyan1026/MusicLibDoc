package media_test

import (
	"encoding/binary"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/playback"
	"os"
	"path/filepath"
	"testing"
)

// buildTailMoovM4A 构造 moov 在文件尾的 M4A（ftyp + mdat + moov），stco 指向 mdat payload，
// 用来验证编码识别与转码判定。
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
		r := core.Obj{"sample_rate": 44100, "channels": 1}
		if info.Codec != "" {
			r["codec"] = info.Codec
		}
		if got := playback.NeedsTranscode(r); got != c.transcode {
			t.Fatalf("%s 转码判定：期望 %v 得到 %v", c.codec, c.transcode, got)
		}
	}
}

// TestNeedsTranscodeBrowserSupported 锁定回归：浏览器原生支持的编码（尤其 FLAC）
// 不能因为 codec 字段被探到就强制转码——那会让所有 FLAC 试听无端走 ffmpeg 转码。
func TestNeedsTranscodeBrowserSupported(t *testing.T) {
	cases := []struct {
		name string
		info core.Obj
		want bool
	}{
		{"flac", core.Obj{"sample_rate": 44100, "bits": 16, "channels": 2, "codec": "flac"}, false},
		{"aac", core.Obj{"sample_rate": 44100, "bits": 16, "channels": 2, "codec": "aac"}, false},
		{"mp3", core.Obj{"sample_rate": 44100, "bits": 16, "channels": 2, "codec": "mp3"}, false},
		{"alac", core.Obj{"sample_rate": 44100, "bits": 16, "channels": 2, "codec": "alac"}, true},
		{"flac-24bit", core.Obj{"sample_rate": 44100, "bits": 24, "channels": 2, "codec": "flac"}, false},
		{"flac-32bit", core.Obj{"sample_rate": 44100, "bits": 32, "channels": 2, "codec": "flac"}, true},
		{"flac-5.1", core.Obj{"sample_rate": 44100, "bits": 16, "channels": 6, "codec": "flac"}, true},
	}
	for _, c := range cases {
		if got := playback.NeedsTranscode(c.info); got != c.want {
			t.Fatalf("%s：期望转码=%v 得到 %v", c.name, c.want, got)
		}
	}
}
