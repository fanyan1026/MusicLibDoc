package scan

// 扫描断点续扫：持久化已完成曲目，取消/异常后重新扫描时跳过未变更文件。
// 指纹绑定扫描模式、配置、规则版本与音乐根；任一变化旧断点都不复用。
// 曲库是否变过不靠指纹判断：resumeRecordValid 会逐条按文件 mtime/签名/规则版本
// 复核，重启后曲库被写过也不会预恢复出过期结果。

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/tracksig"
)

const (
	// v2：指纹里去掉进程内的 store.DataVersion（重启归零，跨重启不成立），
	// 升版本号顺带让 v1 的旧断点失效。
	scanCheckpointVersion = 2
	checkpointBatchSize   = 50
	checkpointFlushEvery  = 2 * time.Second
)

type resumedScanTrack struct {
	rec       model.Track
	aliasFrom string
}

type scanCheckpoint struct {
	fingerprint string
	pending     []store.ScanCheckpointTrack
	lastFlush   time.Time
	disabled    bool
}

func newScanCheckpoint(cfg Config, full bool, roots []string) *scanCheckpoint {
	rs := append([]string{}, roots...)
	sort.Strings(rs)
	payload, err := json.Marshal(struct {
		V     int      `json:"v"`
		Full  bool     `json:"full"`
		Rules string   `json:"rules"`
		Roots []string `json:"roots"`
		Cfg   Config   `json:"cfg"`
	}{scanCheckpointVersion, full, RulesVer, rs, cfg})
	if err != nil {
		// 指纹算不出来时不能猜：宁可禁用断点（这轮从头扫、不写断点），
		// 也不要拿一个错误指纹去复用上一次的解析结果。
		logFallback("WARN", "Scan checkpoint disabled: fingerprint failed: "+err.Error())
		return &scanCheckpoint{disabled: true}
	}
	return &scanCheckpoint{fingerprint: core.Md5Hex(payload)}
}

func (cp *scanCheckpoint) begin(total int) []store.ScanCheckpointTrack {
	if cp == nil || cp.disabled {
		return nil
	}
	rows, err := store.BeginScanCheckpoint(cp.fingerprint, total)
	if err != nil {
		logFallback("WARN", "Scan checkpoint unavailable; scanning from scratch: "+err.Error())
		cp.disabled = true
		return nil
	}
	cp.lastFlush = time.Now()
	return rows
}

func (cp *scanCheckpoint) record(path string, rec model.Track, aliasFrom string) {
	if cp == nil || cp.disabled || path == "" {
		return
	}
	cp.pending = append(cp.pending, store.ScanCheckpointTrack{Path: path, Rec: rec.Clone(), AliasFrom: aliasFrom})
	if len(cp.pending) >= checkpointBatchSize || time.Since(cp.lastFlush) >= checkpointFlushEvery {
		cp.flush()
	}
}

func (cp *scanCheckpoint) flush() {
	if cp == nil || cp.disabled || len(cp.pending) == 0 {
		return
	}
	items := cp.pending
	cp.pending = nil
	if err := store.AppendScanCheckpointTracks(cp.fingerprint, items); err != nil {
		logFallback("WARN", "Failed to save scan checkpoint; continuing without resume: "+err.Error())
		cp.disabled = true
		return
	}
	cp.lastFlush = time.Now()
}

func (cp *scanCheckpoint) flushNow() {
	if cp == nil {
		return
	}
	cp.flush()
}

// setupCheckpoint 初始化断点并恢复可复用曲目；恢复数量同步给进度回调。
func (c *scanCtx) setupCheckpoint(cfg Config, full bool, roots, audio []string, total int, progress ProgressFunc) {
	c.cp = newScanCheckpoint(cfg, full, roots)
	if n := c.attachResumeCheckpoint(c.cp, audio, total); n > 0 && progress != nil {
		progress(n, total, Progress{Text: fmt.Sprintf("继续上次扫描：已恢复 %d / %d 首", n, total)})
	}
}

// attachResumeCheckpoint 读取断点并校验每个已完成文件；只复用签名与封面仍有效的曲目。
// 返回有效恢复数量，并填充 ctx.resume。
func (c *scanCtx) attachResumeCheckpoint(cp *scanCheckpoint, audio []string, total int) int {
	if cp == nil || cp.disabled {
		return 0
	}
	saved := cp.begin(total)
	if len(saved) == 0 {
		return 0
	}
	byPath := make(map[string]store.ScanCheckpointTrack, len(saved))
	for _, it := range saved {
		if it.Path != "" {
			byPath[it.Path] = it
		}
	}
	resumed := map[string]resumedScanTrack{}
	for _, p := range audio {
		it, ok := byPath[p]
		if !ok {
			continue
		}
		rec := it.Rec.Clone()
		if !c.resumeRecordValid(p, rec) {
			continue
		}
		resumed[p] = resumedScanTrack{rec: rec, aliasFrom: it.AliasFrom}
	}
	if len(resumed) > 0 {
		c.resume = resumed
		logFallback("INFO", fmt.Sprintf("Resuming scan from checkpoint: %d / %d tracks reused", len(resumed), total))
	}
	return len(resumed)
}

func (c *scanCtx) resumeRecordValid(path string, rec model.Track) bool {
	if rec.Path != path || rec.Rules != RulesVer {
		return false
	}
	if _, err := os.Stat(path); err != nil {
		return false
	}
	lrcSig := lrcSigArrCachedWith(c.analyzer.pair[path], rec, true, c.analyzer.statMemo)
	if !tracksig.SameSig(rec.Sig, trackSigWith(path, lrcSig, c.analyzer.cfg, c.analyzer.statMemo)) {
		return false
	}
	if p := rec.CoverEmbeddedPath; p != "" {
		st, err := os.Stat(p)
		if err != nil || st.Size() == 0 || !c.analyzer.covers.pin(p) {
			return false
		}
	}
	return true
}
