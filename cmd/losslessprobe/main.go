// losslessprobe 是真假无损判据的验证工具：对目录/单文件跑一遍
// internal/lossless.Probe，把结论逐条打出来。
//
// 它不是产品功能的一部分：产品里已经有「真假无损检测」任务与频谱弹窗。
// 这个入口的价值在批量跑真实曲库、出 JSON 对着 LosslessChecker 的报告逐首
// 比对——调阈值、回归判据时比点界面快，也方便脚本化。
//
// 用法：
//
//	losslessprobe -root "Y:\音乐\某专辑"
//	losslessprobe -root "Y:\音乐" -limit 50 -json > out.json
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/avio"
	"github.com/fanyan1026/MusicLibDoc/internal/lossless"
)

var audioExts = map[string]bool{
	".flac": true, ".wav": true, ".ape": true, ".aif": true, ".aiff": true,
	".m4a": true, ".mp3": true, ".ogg": true, ".opus": true, ".wma": true,
	".dsf": true, ".dff": true,
}

type row struct {
	File      string    `json:"file"`
	Level     string    `json:"level"`
	CutoffHz  float64   `json:"cutoff_hz"`
	CliffDB   float64   `json:"cliff_db"`
	HFDB      float64   `json:"hf_attenuation_db"`
	EffBits   int       `json:"effective_bits,omitempty"`
	Reasons   []string  `json:"reasons,omitempty"`
	Bands     []float64 `json:"bands,omitempty"`
	Err       string    `json:"error,omitempty"`
	ElapsedMS int64     `json:"elapsed_ms"`
}

// options 是命令行开关解析后的结果。
type options struct {
	root    string
	ffmpeg  string
	ffprobe string
	asJSON  bool
	limit   int
	conc    int
	bands   bool
}

func parseOptions() options {
	root := flag.String("root", "", "目录或单个文件")
	ffmpegPath := flag.String("ffmpeg", "", "ffmpeg 路径（默认自动探测）")
	ffprobePath := flag.String("ffprobe", "", "ffprobe 路径（默认自动探测）")
	asJSON := flag.Bool("json", false, "输出 JSON")
	limit := flag.Int("limit", 0, "最多分析多少个文件（0=不限）")
	conc := flag.Int("conc", 2, "并发数")
	bands := flag.Bool("bands", false, "额外打印 17-26kHz 各 500Hz 频段的平均电平（调阈值用）")
	flag.Parse()

	opt := options{root: strings.TrimSpace(*root), asJSON: *asJSON, limit: *limit, conc: *conc, bands: *bands}
	if opt.root == "" {
		fmt.Fprintln(os.Stderr, "缺少 -root（目录或音频文件）")
		os.Exit(2)
	}
	opt.ffmpeg = strings.TrimSpace(*ffmpegPath)
	if opt.ffmpeg == "" {
		opt.ffmpeg = avio.FindFFmpeg()
	}
	opt.ffprobe = strings.TrimSpace(*ffprobePath)
	if opt.ffprobe == "" {
		opt.ffprobe = avio.FindFFprobe()
	}
	if opt.ffmpeg == "" || opt.ffprobe == "" {
		fmt.Fprintln(os.Stderr, "找不到 ffmpeg/ffprobe，请用 -ffmpeg/-ffprobe 指定")
		os.Exit(2)
	}
	if opt.conc < 1 {
		opt.conc = 1
	}
	return opt
}

func main() {
	opt := parseOptions()
	files, err := collect(opt.root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if len(files) == 0 {
		fmt.Fprintln(os.Stderr, "没有找到音频文件")
		os.Exit(1)
	}
	if opt.limit > 0 && len(files) > opt.limit {
		files = files[:opt.limit]
	}

	start := time.Now()
	rows := probeAll(opt, files)
	if opt.asJSON {
		printJSON(rows, time.Since(start))
		return
	}
	printTable(rows)
	c := counts(rows)
	fmt.Printf("\n合计 %d：ok %d / suspect %d / upsampled %d / fake %d / unknown %d，耗时 %s\n",
		len(rows), c["ok"], c["suspect"], c["upsampled"], c["fake"], c["unknown"],
		time.Since(start).Round(time.Millisecond))
}

// probeAll 按并发上限跑一遍，结果按输入顺序回填，便于逐个对照。
func probeAll(opt options, files []string) []row {
	rows := make([]row, len(files))
	sem := make(chan struct{}, opt.conc)
	var wg sync.WaitGroup
	for i, f := range files {
		// 先占并发槽再起 goroutine：大目录下不会一次创建海量 goroutine 再排队等槽。
		sem <- struct{}{}
		wg.Add(1)
		go func(i int, f string) {
			defer wg.Done()
			defer func() { <-sem }()
			rows[i] = probeOne(opt, f)
		}(i, f)
	}
	wg.Wait()
	return rows
}

func probeOne(opt options, f string) row {
	t0 := time.Now()
	v, err := lossless.Probe(opt.ffmpeg, opt.ffprobe, f)
	r := row{
		File: f, Level: v.Level, CutoffHz: v.CutoffHz, CliffDB: v.CliffDB,
		HFDB: v.HFAttenuationDB, EffBits: v.EffectiveBits, Reasons: v.Reasons,
		ElapsedMS: time.Since(t0).Milliseconds(),
	}
	if opt.bands {
		r.Bands, _ = lossless.BandTable(opt.ffmpeg, opt.ffprobe, f)
	}
	if err != nil {
		r.Err = err.Error()
	}
	return r
}

func printJSON(rows []row, elapsed time.Duration) {
	out := map[string]interface{}{
		"files":      rows,
		"elapsed_ms": elapsed.Milliseconds(),
		"counts":     counts(rows),
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(out)
}

func printTable(rows []row) {
	fmt.Printf("%-10s %10s %8s %7s %6s  %s\n", "结论", "截止Hz", "落差dB", "高频dB", "位深", "文件")
	for _, r := range rows {
		cut := "-"
		if r.CutoffHz > 0 {
			cut = fmt.Sprintf("%.0f", r.CutoffHz)
		}
		bits := "-"
		if r.EffBits > 0 {
			bits = fmt.Sprintf("%d", r.EffBits)
		}
		note := strings.Join(r.Reasons, ",")
		if r.Err != "" {
			note = "ERROR: " + r.Err
		}
		fmt.Printf("%-10s %10s %8.1f %7.1f %6s  %s  [%s]\n",
			r.Level, cut, r.CliffDB, r.HFDB, bits, filepath.Base(r.File), note)
		if len(r.Bands) > 0 {
			fmt.Printf("           17k起每500Hz: %s\n", joinBands(r.Bands))
		}
	}
}

func joinBands(v []float64) string {
	parts := make([]string, 0, len(v))
	for _, b := range v {
		parts = append(parts, fmt.Sprintf("%.0f", b))
	}
	return strings.Join(parts, " ")
}

func counts(rows []row) map[string]int {
	c := map[string]int{"ok": 0, "suspect": 0, "upsampled": 0, "fake": 0, "unknown": 0}
	for _, r := range rows {
		c[r.Level]++
	}
	return c
}

func collect(root string) ([]string, error) {
	st, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		if audioExts[strings.ToLower(filepath.Ext(root))] {
			return []string{root}, nil
		}
		return nil, fmt.Errorf("%s 不是音频文件", root)
	}
	var files []string
	err = filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return nil // 单个目录读不了就跳过，不中断整轮
		}
		if d.IsDir() {
			return nil
		}
		if audioExts[strings.ToLower(filepath.Ext(p))] {
			files = append(files, p)
		}
		return nil
	})
	sort.Strings(files)
	return files, err
}
