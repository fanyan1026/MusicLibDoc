package app

// 频谱读取用例：单段频谱缓存与全曲时频谱计算。
// HTTP 层只负责曲目解析、ACL 校验、ffmpeg 路径解析与错误映射。

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"

	"github.com/fanyan1026/MusicLibDoc/internal/lossless"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

// spectrumCacheMax 是按「曲目 id + 文件签名 + 段号」缓存的谱面上限。
// 单条 JSON 约 6KB（512 点 × 2 个数组），200 条约 1.2MB。
const spectrumCacheMax = 200

// SpectrumResponse 是单段频谱接口的响应，同时作为缓存值；JSON 字段保持旧协议。
type SpectrumResponse struct {
	Rate        int            `json:"rate"`
	NyquistHz   float64        `json:"nyquist_hz"`
	Freqs       []float64      `json:"freqs"`
	DB          []float64      `json:"db"`
	CutoffHz    float64        `json:"cutoff_hz"`
	Level       string         `json:"level"`
	Channel     string         `json:"channel"`
	Reasons     []string       `json:"reasons"`
	Segment     int            `json:"segment"`
	Segments    int            `json:"segments"`
	StartS      float64        `json:"start_s"`
	Cached      bool           `json:"cached"`
	Stored      map[string]any `json:"stored,omitempty"`
	StoredLevel string         `json:"stored_level,omitempty"`
}

func (s *MediaService) spectrumCacheGet(key string) (SpectrumResponse, bool) {
	s.spectrumMu.Lock()
	defer s.spectrumMu.Unlock()
	if s.spectrumCache == nil {
		return SpectrumResponse{}, false
	}
	v, ok := s.spectrumCache[key]
	return v, ok
}

func (s *MediaService) spectrumCachePut(key string, val SpectrumResponse) {
	s.spectrumMu.Lock()
	defer s.spectrumMu.Unlock()
	if s.spectrumCache == nil {
		s.spectrumCache = map[string]SpectrumResponse{}
	}
	if _, ok := s.spectrumCache[key]; !ok {
		s.spectrumOrder = append(s.spectrumOrder, key)
	}
	s.spectrumCache[key] = val
	for len(s.spectrumOrder) > spectrumCacheMax {
		old := s.spectrumOrder[0]
		s.spectrumOrder = s.spectrumOrder[1:]
		delete(s.spectrumCache, old)
	}
}

// TrackSpectrum 返回单曲某一段的频谱曲线与判定。
func (s *MediaService) TrackSpectrum(rec model.Track, ffmpegPath, ffprobePath string, seg int) (SpectrumResponse, error) {
	key := fmt.Sprintf("%s|%s|%d", rec.ID, trackAudioSig(rec), seg)
	if v, hit := s.spectrumCacheGet(key); hit {
		v.Cached = true
		return v, nil
	}
	sp, err := lossless.SpectrumAt(ffmpegPath, ffprobePath, rec.Path, seg)
	if err != nil {
		return SpectrumResponse{}, err
	}
	out := spectrumPayload(sp, rec)
	s.spectrumCachePut(key, out)
	return out, nil
}

// spectrumPayload 把判定结果和谱面压成前端直接用的结构。
// 已入库的判定优先展示（避免每次开窗都因采样段不同而换结论），
// 曲线本身仍是这次现算的。
func spectrumPayload(sp lossless.Spectrum, rec model.Track) SpectrumResponse {
	out := SpectrumResponse{
		Rate:      sp.Rate,
		NyquistHz: sp.NyquistHz,
		Freqs:     sp.Freqs,
		DB:        sp.DB,
		CutoffHz:  sp.CutoffHz,
		Level:     sp.Level,
		Channel:   sp.Channel,
		Reasons:   sp.Reasons,
		Segment:   sp.Segment,
		Segments:  sp.Segments,
		StartS:    sp.StartS,
		Cached:    false,
	}
	if v := rec.Lossless; v != nil {
		out.Stored = codec.LosslessToMap(v)
		out.StoredLevel = v.Level
	}
	return out
}

// trackAudioSig 与 jobs.audioSig 同构：大小 + 纳秒级 mtime。秒级精度会漏掉
// 同一秒内的覆盖写，导致无损缓存命中旧文件结论。
func trackAudioSig(rec model.Track) string {
	path := rec.Path
	if path == "" {
		return ""
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return ""
	}
	return fmt.Sprintf("%d-%d", st.Size(), st.ModTime().UnixNano())
}

// 全曲时频谱与单段频谱的分工：
//   - 扫描判定走三段抽样（8s × 3），结果入库，弹窗里显示的判定就来自那里；
//   - 这里是手动查看，整首逐帧，900×256 字节 ≈ 230KB，算一次 1-5 秒。
//
// 因此不缓存也不落库：算完直接发给前端，弹窗关掉数据就没了。
// 用 1 个槽位的信号量串行化，避免几个人同时点把 NAS 的 CPU 打满。
const (
	spectroWidth  = 900
	spectroHeight = 256
	// spectroBins 与曲线接口一致：512 点足够画出断崖位置。
	spectroBins = 512
)

// FullSpectrumResponse 是全曲频谱接口响应；data 为 base64 编码的时频谱字节。
type FullSpectrumResponse struct {
	Rate        int            `json:"rate"`
	NyquistHz   float64        `json:"nyquist_hz"`
	Seconds     float64        `json:"seconds"`
	Width       int            `json:"width"`
	Height      int            `json:"height"`
	Frame       int            `json:"frame"`
	Hop         int            `json:"hop"`
	Freqs       []float64      `json:"freqs"`
	DB          []float64      `json:"db"`
	CutoffHz    float64        `json:"cutoff_hz"`
	Data        string         `json:"data"`
	Stored      map[string]any `json:"stored,omitempty"`
	StoredLevel string         `json:"stored_level,omitempty"`
}

// TrackFullSpectrum 串行算一次全曲谱面并附带已入库判定。
// 排队可取消：前一张正在算时，等的人一关弹窗（ctx 取消）就退出，不再白占
// 一个位置、也不白算一遍。注意：拿到槽位后 FullAt 不接收 ctx，算的这几秒
// （600 秒曲目实测约 3-5 秒）不响应取消，会一路算完再释放槽位；单用户场景可接受。
func (s *MediaService) TrackFullSpectrum(ctx context.Context, rec model.Track, ffmpegPath, ffprobePath string) (FullSpectrumResponse, error) {
	sem := s.spectroSlot()
	// 排到槽位之前就退出，不留空占位。
	select {
	case sem <- struct{}{}:
	case <-ctx.Done():
		return FullSpectrumResponse{}, ctx.Err()
	}
	defer func() { <-sem }()
	fs, err := lossless.FullAt(ffmpegPath, ffprobePath, rec.Path, spectroWidth, spectroHeight, spectroBins)
	if err != nil {
		return FullSpectrumResponse{}, err
	}
	out := FullSpectrumResponse{
		Rate:      fs.Rate,
		NyquistHz: fs.NyquistHz,
		Seconds:   fs.Seconds,
		Width:     fs.Width,
		Height:    fs.Height,
		Frame:     fs.Frame,
		Hop:       fs.Hop,
		Freqs:     fs.Freqs,
		DB:        fs.DB,
		CutoffHz:  fs.CutoffHz,
		Data:      base64.StdEncoding.EncodeToString(fs.Data),
	}
	if v := rec.Lossless; v != nil {
		out.Stored = codec.LosslessToMap(v)
		out.StoredLevel = v.Level
	}
	return out, nil
}

func (s *MediaService) spectroSlot() chan struct{} {
	s.spectroOnce.Do(func() { s.spectroSem = make(chan struct{}, 1) })
	return s.spectroSem
}
