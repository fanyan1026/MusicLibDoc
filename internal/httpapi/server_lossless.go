package httpapi

// 真假无损检测的入口与频谱接口。
//
// 检测本身是任务（(*jobs.Manager).StartLossless），这里是启动按钮；
// 频谱是「只在需要时看」的现算接口：单曲一段解码 + FFT 约 0.2-0.5s，
// 结果按「曲目 id + 文件签名 + 段号」缓存在内存里，同一首反复开窗不再重算。
// 谱面不落库：曲线是展示数据，文件一换就作废，存下来只会把曲库和备份变厚；
// 重启后重算一遍（0.2-0.5 秒）比维护一份会过期的副本更省心。

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/auditmeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/lossless"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func (s *Server) losslessStart(r *http.Request) (httpkit.Response, error) {
	if r.Method != http.MethodPost {
		return httpkit.Response{}, httpkit.NewHandlerError(http.StatusMethodNotAllowed, "method_post_only", "该接口只支持 POST", nil)
	}
	if err := requireWriteError(r); err != nil {
		return httpkit.Response{}, err
	}
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	if err := boolFieldsError(body, "force"); err != nil {
		return httpkit.Response{}, err
	}
	if jobs.LosslessJobBusy() {
		return httpkit.Response{}, httpkit.NewHandlerError(409, "lossless_busy", "已有无损检测在运行，等它结束再试", nil)
	}
	force, _ := body["force"].(bool)
	limit := 0
	if v, ok := body["limit"]; ok {
		limit = int(core.NumOr(v, 0))
	}
	albumIDs := core.ParseStringList(body["album_ids"])
	j := s.manager().StartLosslessAlbums(force, limit, albumIDs)
	if j == nil {
		return httpkit.Response{}, httpkit.NewHandlerError(409, "lossless_busy", "已有无损检测、扫描或写入任务在运行，等它结束再试", nil)
	}
	// 动作码与统一审计登记表共用同一项，避免同一次操作出现两个码。
	a := auditmeta.ForPath("/api/lossless")
	auditDetail(r, a.Label, a.Code, j.ID, j.Title)
	return httpkit.Response{Body: j.Snapshot()}, nil
}

// spectrumCache 是按「曲目 id + 文件签名 + 段号」缓存的谱面，只服务 /api/track/spectrum。
// 单条 JSON 约 6KB（512 点 × 2 个数组），200 条约 1.2MB，上限放在这里刚好。
// 前端「无损体检 → 单帧」页签会调这个接口（components/spectrum.tsx），同一首拖动
// 段号时会重复请求，缓存命中是真实存在的；不要按“界面不用”把它删掉。
const spectrumCacheMax = 200

// spectrumResponse 是单段频谱接口的响应，同时作为缓存值；JSON 字段保持旧协议。
type spectrumResponse struct {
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

var (
	spectrumMu    sync.Mutex
	spectrumCache = map[string]spectrumResponse{}
	spectrumOrder []string
)

func spectrumCacheGet(key string) (spectrumResponse, bool) {
	spectrumMu.Lock()
	defer spectrumMu.Unlock()
	v, ok := spectrumCache[key]
	return v, ok
}

func spectrumCachePut(key string, val spectrumResponse) {
	spectrumMu.Lock()
	defer spectrumMu.Unlock()
	if _, ok := spectrumCache[key]; !ok {
		spectrumOrder = append(spectrumOrder, key)
	}
	spectrumCache[key] = val
	for len(spectrumOrder) > spectrumCacheMax {
		old := spectrumOrder[0]
		spectrumOrder = spectrumOrder[1:]
		delete(spectrumCache, old)
	}
}

// trackSpectrum 返回单曲某一段的频谱曲线与判定。
// ?track=<id> 与歌词接口同口径（曲库内 + ACL 校验），?seg=0..2 选采样段。
// 前端频谱弹窗的「单帧」页签会主动请求这条接口（见 webapp/src/components/spectrum.tsx）。
func (s *Server) trackSpectrum(r *http.Request) (httpkit.Response, error) {
	rec, err := s.trackByIDError(r, r.URL.Query().Get("track"), lyricsPathOutsideMsg)
	if err != nil {
		return httpkit.Response{}, err
	}
	path := rec.Path
	if path == "" {
		return httpkit.Response{}, httpkit.NewHandlerError(400, "track_no_path", "曲目没有音频路径", nil)
	}
	// 与试听/时频谱共用同一套解析：设置优先，设置项不可用时退回 PATH。
	ffmpegPath, ffprobePath := findFFmpeg(), findFFprobe()
	if ffmpegPath == "" || ffprobePath == "" {
		return httpkit.Response{}, httpkit.NewHandlerError(503, "lossless_no_ffmpeg", "服务器上找不到 ffmpeg/ffprobe，无法做频谱分析", nil)
	}
	out, err := spectrumServe(rec, path, ffmpegPath, ffprobePath, spectrumSeg(r))
	if err != nil {
		return httpkit.Response{}, httpkit.NewHandlerError(422, "spectrum_failed", "频谱分析失败："+err.Error(), model.NoteParams{"detail": err.Error()})
	}
	return httpkit.Response{Body: out}, nil
}

// spectrumSeg 解析 ?seg：不传就是 99（中间段），由 lossless 内部夹到有效段号。
func spectrumSeg(r *http.Request) int {
	v := strings.TrimSpace(r.URL.Query().Get("seg"))
	if v == "" {
		return 99
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 99
	}
	return n
}

// spectrumServe 先查内存缓存，没有就现算；命中缓存时打 cached 标记。
func spectrumServe(rec model.Track, path, ffmpegPath, ffprobePath string, seg int) (spectrumResponse, error) {
	key := fmt.Sprintf("%s|%s|%d", rec.ID, trackAudioSig(rec), seg)
	if v, hit := spectrumCacheGet(key); hit {
		v.Cached = true
		return v, nil
	}
	sp, err := lossless.SpectrumAt(ffmpegPath, ffprobePath, path, seg)
	if err != nil {
		return spectrumResponse{}, err
	}
	out := spectrumPayload(sp, rec)
	spectrumCachePut(key, out)
	return out, nil
}

// spectrumPayload 把判定结果和谱面压成前端直接用的结构。
// 已入库的判定优先展示（避免每次开窗都因采样段不同而换结论），
// 曲线本身仍是这次现算的。
func spectrumPayload(sp lossless.Spectrum, rec model.Track) spectrumResponse {
	out := spectrumResponse{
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

func (s *Server) registerLosslessRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/lossless", RequireAuth(httpkit.Handle(s.losslessStart)))
	mux.HandleFunc("/api/track/spectrum", RequireAuth(httpkit.Handle(s.trackSpectrum)))
	mux.HandleFunc("/api/track/fullspectrum", RequireAuth(httpkit.Handle(s.trackFullSpectrum)))
}
