package httpapi

// 真假无损检测的入口与频谱接口。
//
// 检测本身是任务（jobs.StartLossless），这里是启动按钮；
// 频谱是「只在需要时看」的现算接口：单曲一段解码 + FFT 约 0.2-0.5s。
// 结果分两层缓存：内存 LRU 顶热点，data/spectra.sqlite 存盘兜底——
// 重启后、隔几周再看同一首，都不用重新解码。

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/lossless"
	"github.com/fanyan1026/MusicLibDoc/internal/spectra"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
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
	j := jobs.StartLossless(force, limit)
	if j == nil {
		WriteErrC(w, 409, "lossless_busy", "已有无损检测在运行，等它结束再试", nil)
		return
	}
	auditDetail(r, "启动真假无损检测", "lossless_start", j.ID, j.Title)
	WriteJSON(w, 200, j.Snapshot())
}

// spectrumCache 是按「曲目 id + 文件签名 + 段号」缓存的热点谱面。
// 单条 JSON 约 6KB，200 条约 1.2MB；冷数据交给下面的 spectra.sqlite。
const spectrumCacheMax = 200

var (
	spectrumMu    sync.Mutex
	spectrumCache = map[string]core.Obj{}
	spectrumOrder []string
	spectrumDBMu  sync.Mutex
	spectrumDB    *spectra.Store
	spectrumDBDir string
)

// spectrumStore 返回谱面持久库，第一次用到时才建库。
// 数据目录变了（测试换临时目录、--data-dir 重启）就换一个新库句柄，
// 避免把上一个目录的库一直挂在进程上。打不开也只是退化成现算，不影响功能。
func spectrumStore() *spectra.Store {
	dir := store.DataDir()
	spectrumDBMu.Lock()
	defer spectrumDBMu.Unlock()
	if spectrumDB != nil && spectrumDBDir == dir {
		return spectrumDB
	}
	if spectrumDB != nil {
		_ = spectrumDB.Close()
	}
	spectrumDB = spectra.Open(filepath.Join(dir, "spectra.sqlite"))
	spectrumDBDir = dir
	return spectrumDB
}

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
func (s *Server) handleTrackSpectrum(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		WriteErrC(w, http.StatusMethodNotAllowed, "method_get_only", "只支持 GET", nil)
		return
	}
	rec, ok := lyricsTrack(w, r)
	if !ok {
		return
	}
	path := core.Str(rec["path"])
	if path == "" {
		WriteErrC(w, 400, "track_no_path", "曲目没有音频路径", nil)
		return
	}
	ffmpegPath := findFFmpeg()
	ffprobePath := findFFprobe()
	if ffmpegPath == "" || ffprobePath == "" {
		WriteErrC(w, 503, "lossless_no_ffmpeg", "服务器上找不到 ffmpeg/ffprobe，无法做频谱分析", nil)
		return
	}
	out, code, err := spectrumServe(rec, path, ffmpegPath, ffprobePath, spectrumSeg(r))
	if err != nil {
		WriteErrC(w, 422, code, "频谱分析失败："+err.Error(), core.Obj{"detail": err.Error()})
		return
	}
	WriteJSON(w, 200, out)
}

// spectrumSeg 解析 ?seg：不传就是 99（中间段），由后面的夹取逻辑决定实际段号。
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

// spectrumServe 走「内存缓存 → 盘上谱面 → 现算」三层，命中缓存时打 cached 标记。
func spectrumServe(rec core.Obj, path, ffmpegPath, ffprobePath string, seg int) (core.Obj, string, error) {
	id, sig := core.Str(rec["id"]), trackAudioSig(rec)
	key := fmt.Sprintf("%s|%s|%d", id, sig, seg)
	if v, hit := spectrumCacheGet(key); hit {
		out := core.Obj{}
		for k, x := range v {
			out[k] = x
		}
		out["cached"] = true
		return out, "", nil
	}
	// 内存没命中就查盘：seg 不传时只有读到已存的段数才知道「中间段」是哪一段。
	if row, ok := spectrumFromDisk(id, sig, seg); ok {
		out := rowPayload(row, rec)
		out["cached"] = true
		spectrumCachePut(key, out)
		return out, "", nil
	}
	sp, err := lossless.SpectrumAt(ffmpegPath, ffprobePath, path, seg)
	if err != nil {
		return nil, "spectrum_failed", err
	}
	row := spectra.Row{
		Rate: sp.Rate, NyquistHz: sp.NyquistHz, CutoffHz: sp.CutoffHz,
		Level: sp.Level, Reasons: sp.Reasons, Segment: sp.Segment,
		Segments: sp.Segments, StartS: sp.StartS, Freqs: sp.Freqs, DB: sp.DB,
	}
	// 写盘失败不影响这次展示，下次再看多算一遍而已。
	_ = spectrumStore().Put(id, sig, row)
	out := rowPayload(row, rec)
	spectrumCachePut(key, out)
	return out, "", nil
}

// spectrumFromDisk 从持久层取谱面。seg=99 表示前端要「中间段」，
// 这时先读出这首歌已存的所有段，再按 segments/2 挑，和现算时的夹取规则一致。
func spectrumFromDisk(id, sig string, seg int) (spectra.Row, bool) {
	st := spectrumStore()
	if st == nil || id == "" || sig == "" {
		return spectra.Row{}, false
	}
	if seg != 99 {
		return st.Get(id, sig, seg)
	}
	var mid spectra.Row
	found := false
	for _, row := range st.GetAll(id, sig) {
		if row.Segment == row.Segments/2 {
			return row, true
		}
		if !found {
			mid, found = row, true
		}
	}
	return mid, found
}

// rowPayload 把判定结果和谱面压成前端直接用的结构。
// 已入库的判定优先展示（避免每次开窗都因采样段不同而换结论），
// 曲线本身来自这次现算或盘上缓存。
func rowPayload(row spectra.Row, rec core.Obj) core.Obj {
	out := core.Obj{
		"rate":       row.Rate,
		"nyquist_hz": row.NyquistHz,
		"freqs":      row.Freqs,
		"db":         row.DB,
		"cutoff_hz":  row.CutoffHz,
		"level":      row.Level,
		"reasons":    row.Reasons,
		"segment":    row.Segment,
		"segments":   row.Segments,
		"start_s":    row.StartS,
		"cached":     false,
	}
	if v, ok := rec["lossless"].(core.Obj); ok {
		out["stored"] = v
		if lv := core.Str(v["level"]); lv != "" {
			out["stored_level"] = lv
		}
	}
	return out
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
}

// 保留 store 引用：曲目判定字段直接来自曲库记录，后续若要按结论筛选会用到。
var _ = store.DbTracks
