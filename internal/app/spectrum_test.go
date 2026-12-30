package app

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/lossless"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func resetSpectrumCache(s *Service) {
	s.Media.spectrumMu.Lock()
	s.Media.spectrumCache = map[string]SpectrumResponse{}
	s.Media.spectrumOrder = nil
	s.Media.spectrumMu.Unlock()
}

func TestSpectrumCacheEvictsOldest(t *testing.T) {
	s := New()
	resetSpectrumCache(s)
	for i := 0; i < spectrumCacheMax+5; i++ {
		s.Media.spectrumCachePut(core.Str(i), SpectrumResponse{})
	}
	s.Media.spectrumMu.Lock()
	n := len(s.Media.spectrumCache)
	s.Media.spectrumMu.Unlock()
	if n != spectrumCacheMax {
		t.Fatalf("缓存条数 = %d，期望 %d", n, spectrumCacheMax)
	}
	for i := 0; i < 5; i++ {
		if _, ok := s.Media.spectrumCacheGet(core.Str(i)); ok {
			t.Fatalf("第 %d 条应已被淘汰", i)
		}
	}
	if _, ok := s.Media.spectrumCacheGet(core.Str(spectrumCacheMax + 4)); !ok {
		t.Fatal("最新一条应命中")
	}
	s.Media.spectrumCachePut(core.Str(spectrumCacheMax+4), SpectrumResponse{})
	s.Media.spectrumMu.Lock()
	orders := len(s.Media.spectrumOrder)
	s.Media.spectrumMu.Unlock()
	if orders != spectrumCacheMax {
		t.Fatalf("重复写同一键后顺序表长度 = %d", orders)
	}
}

func TestSpectrumPayloadCarriesStoredVerdict(t *testing.T) {
	sp := lossless.Spectrum{
		Rate: 44100, NyquistHz: 22050, Freqs: []float64{0, 100},
		DB: []float64{-80, -90}, CutoffHz: 19811, Level: "fake",
		Reasons: []string{"hf_cliff"}, Segment: 1, Segments: 3, StartS: 88.5,
	}
	out := SpectrumPayload(sp, codec.TrackFromObj(map[string]any{"lossless": map[string]any{"level": "fake", "cutoff_hz": 19811.0}}))
	if out.Level != "fake" || out.StoredLevel != "fake" {
		t.Fatalf("判定字段没带上：%+v", out)
	}
	if out.Segments != 3 || out.Segment != 1 {
		t.Fatalf("段落信息不对：%+v", out)
	}
	out2 := SpectrumPayload(sp, model.Track{})
	if out2.Stored != nil {
		t.Fatalf("无入库结论时不应有 stored：%+v", out2)
	}
	if out.Cached {
		t.Fatal("现算结果不应标 cached")
	}
}

// 同一首同段第二次请求命中内存缓存。
func TestSpectrumServeHitsCache(t *testing.T) {
	s := New()
	resetSpectrumCache(s)
	key := "tr|sig|1"
	s.Media.spectrumCachePut(key, SpectrumResponse{Rate: 44100, Level: "fake"})
	if v, ok := s.Media.spectrumCacheGet(key); !ok || v.Rate != 44100 {
		t.Fatalf("缓存未命中：%+v %v", v, ok)
	}
}

func TestTrackAudioSigUsesNanoseconds(t *testing.T) {
	f := filepath.Join(t.TempDir(), "a.flac")
	if err := os.WriteFile(f, []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(f)
	if err != nil {
		t.Fatal(err)
	}
	want := strconv.FormatInt(st.Size(), 10) + "-" + strconv.FormatInt(st.ModTime().UnixNano(), 10)
	if got := TrackAudioSig(model.Track{Path: f}); got != want {
		t.Fatalf("音频签名应为大小-纳秒 mtime：got=%q want=%q", got, want)
	}
}
