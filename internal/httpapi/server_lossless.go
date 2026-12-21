package httpapi

// 真假无损检测的入口与频谱接口。
//
// 检测本身是任务（jobs.StartLossless），这里是启动按钮；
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

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/lossless"
)

func (s *Server) handleLosslessStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteErrC(w, http.StatusMethodNotAllowed, "method_post_only", "该接口只支持 POST", nil)
		return
	}
	if !RequireWrite(w, r) {
		return
	}
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	if jobs.LosslessJobBusy() {
		WriteErrC(w, 409, "lossless_busy", "已有无损检测在运行，等它结束再试", nil)
		return
	}
	force, _ := body["force"].(bool)
	limit := 0
	if v, ok := body["limit"]; ok {
		limit = int(core.NumOr(v, 0))
	}
	j := s.manager().StartLossless(force, limit)
	if j == nil {
		WriteErrC(w, 409, "lossless_busy", "已有无损检测、扫描或写入任务在运行，等它结束再试", nil)
		return
	}
	auditDetail(r, "启动真假无损检测", "lossless_start", j.ID, j.Title)
	WriteJSON(w, 200, j.Snapshot())
}

// spectrumCache 是按「曲目 id + 文件签名 + 段号」缓存的谱面，只服务 /api/track/spectrum。
// 单条 JSON 约 6KB（512 点 × 2 个数组），200 条约 1.2MB，上限放在这里刚好。
// 前端「无损体检 → 单帧」页签会调这个接口（components/spectrum.tsx），同一首拖动
// 段号时会重复请求，缓存命中是真实存在的；不要按“界面不用”把它删掉。
const spectrumCacheMax = 200

var (
	spectrumMu    sync.Mutex
	spectrumCache = map[string]core.Obj{}
	spectrumOrder []string
)

func spectrumCacheGet(key string) (core.Obj, bool) {
	spectrumMu.Lock()
	defer spectrumMu.Unlock()
	v, ok := spectrumCache[key]
	return v, ok
}

func spectrumCachePut(key string, val core.Obj) {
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

// handleTrackSpectrum 返回单曲某一段的频谱曲线与判定。
// ?track=<id> 与歌词接口同口径（曲库内 + ACL 校验），?seg=0..2 选采样段。
// 前端弹窗只用 /api/track/fullspectrum（全曲谱面），这条接口目前没有界面调用，
// 保留给外部脚本/API 消费者：单段只需算 8 秒，比全曲谱面轻得多。
// 如果确认外部也没人用，可以整条删掉（本文件 handler、spectrumServe、spectrumCache、
// trackAudioSig，连同 lossless.SpectrumAt 及其测试）。
func (s *Server) handleTrackSpectrum(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		WriteErrC(w, http.StatusMethodNotAllowed, "method_get_only", "只支持 GET", nil)
		return
	}
	rec, ok := s.lyricsTrack(w, r)
	if !ok {
		return
	}
	path := core.Str(rec["path"])
	if path == "" {
		WriteErrC(w, 400, "track_no_path", "曲目没有音频路径", nil)
		return
	}
	// 与试听/时频谱共用同一套解析：设置优先，设置项不可用时退回 PATH。
	ffmpegPath, ffprobePath := findFFmpeg(), findFFprobe()
	if ffmpegPath == "" || ffprobePath == "" {
		WriteErrC(w, 503, "lossless_no_ffmpeg", "服务器上找不到 ffmpeg/ffprobe，无法做频谱分析", nil)
		return
	}
	out, err := spectrumServe(rec, path, ffmpegPath, ffprobePath, spectrumSeg(r))
	if err != nil {
		WriteErrC(w, 422, "spectrum_failed", "频谱分析失败："+err.Error(), core.Obj{"detail": err.Error()})
		return
	}
	WriteJSON(w, 200, out)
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
func spectrumServe(rec core.Obj, path, ffmpegPath, ffprobePath string, seg int) (core.Obj, error) {
	key := fmt.Sprintf("%s|%s|%d", core.Str(rec["id"]), trackAudioSig(rec), seg)
	if v, hit := spectrumCacheGet(key); hit {
		out := core.Obj{}
		for k, x := range v {
			out[k] = x
		}
		out["cached"] = true
		return out, nil
	}
	sp, err := lossless.SpectrumAt(ffmpegPath, ffprobePath, path, seg)
	if err != nil {
		return nil, err
	}
	out := spectrumPayload(sp, rec)
	spectrumCachePut(key, out)
	return out, nil
}

// spectrumPayload 把判定结果和谱面压成前端直接用的结构。
// 已入库的判定优先展示（避免每次开窗都因采样段不同而换结论），
// 曲线本身仍是这次现算的。
func spectrumPayload(sp lossless.Spectrum, rec core.Obj) core.Obj {
	out := core.Obj{
		"rate":       sp.Rate,
		"nyquist_hz": sp.NyquistHz,
		"freqs":      sp.Freqs,
		"db":         sp.DB,
		"cutoff_hz":  sp.CutoffHz,
		"level":      sp.Level,
		"channel":    sp.Channel,
		"reasons":    sp.Reasons,
		"segment":    sp.Segment,
		"segments":   sp.Segments,
		"start_s":    sp.StartS,
		"cached":     false,
	}
	if v, ok := rec["lossless"].(core.Obj); ok {
		attachStored(out, v)
	}
	return out
}

// attachStored 把曲库里已有的判定挂到现算结果上：开窗看到的结论与列表一致，
// 不会因为这次抽到别的段落而换一个说法。
func attachStored(out core.Obj, stored core.Obj) {
	out["stored"] = stored
	if lv := core.Str(stored["level"]); lv != "" {
		out["stored_level"] = lv
	}
}

// trackAudioSig 与 jobs.audioSig 同构：大小 + mtime。放在 httpapi 侧是为了
// 缓存键与任务写入的 sig 对齐，文件被替换后缓存自动失效。
func trackAudioSig(rec core.Obj) string {
	path := core.Str(rec["path"])
	if path == "" {
		return ""
	}
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d-%d", st.Size(), st.ModTime().Unix())
}

func (s *Server) registerLosslessRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/lossless", RequireAuth(s.handleLosslessStart))
	mux.HandleFunc("/api/track/spectrum", RequireAuth(s.handleTrackSpectrum))
	mux.HandleFunc("/api/track/fullspectrum", RequireAuth(s.handleTrackFullSpectrum))
}
