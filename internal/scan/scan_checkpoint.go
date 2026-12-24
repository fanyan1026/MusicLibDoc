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
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

const (
	// v2：指纹里去掉进程内的 store.DataVersion（重启归零，跨重启不成立），
	// 升版本号顺带让 v1 的旧断点失效。
	scanCheckpointVersion = 2
	checkpointBatchSize   = 50
	checkpointFlushEvery  = 2 * time.Second
)

type resumedScanTrack struct {
	rec       Obj
	aliasFrom string
}

type scanCheckpoint struct {
	fingerprint string
	pending     []store.ScanCheckpointTrack
	lastFlush   time.Time
	disabled    bool
}

// stableConfig 去掉运行时注入键后返回一份浅拷贝。
// jobConfig 会通过 provider.WithCtx 往 cfg 里塞每次任务唯一的 __mld_request_ctx，
// 这类键若参与指纹，同一份配置每跑一次任务指纹都变，BeginScanCheckpoint 就会
// 清表重扫，续扫功能等于不存在。约定：以 __ 开头的键都是
// 运行时注入的，不参与指纹。
func stableConfig(cfg Obj) Obj {
	out := make(Obj, len(cfg))
	for k, v := range cfg {
		if strings.HasPrefix(k, "__") {
			continue
		}
		out[k] = v
	}
	return out
}

func newScanCheckpoint(cfg Obj, full bool, roots []string) *scanCheckpoint {
	rs := append([]string{}, roots...)
	sort.Strings(rs)
	payload, err := json.Marshal(Obj{
		"v":     scanCheckpointVersion,
		"full":  full,
		"rules": RulesVer,
		"roots": rs,
		"cfg":   stableConfig(cfg),
	})
	if err != nil {
		// 指纹算不出来时不能猜：宁可禁用断点（这轮从头扫、不写断点），
		// 也不要拿一个错误指纹去复用上一次的解析结果。
		Logf("WARN", "Scan checkpoint disabled: fingerprint failed: "+err.Error())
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
		Logf("WARN", "Scan checkpoint unavailable; scanning from scratch: "+err.Error())
		cp.disabled = true
		return nil
	}
	cp.lastFlush = time.Now()
	return rows
}

func (cp *scanCheckpoint) record(path string, rec Obj, aliasFrom string) {
	if cp == nil || cp.disabled || rec == nil || path == "" {
		return
	}
	cp.pending = append(cp.pending, store.ScanCheckpointTrack{Path: path, Rec: model.TrackFromObj(rec), AliasFrom: aliasFrom})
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
		Logf("WARN", "Failed to save scan checkpoint; continuing without resume: "+err.Error())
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
func (c *scanCtx) setupCheckpoint(cfg Obj, full bool, roots, audio []string, total int, progress ProgressFunc) {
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
		rec := it.Rec.Obj()
		if !c.resumeRecordValid(p, rec) {
			continue
		}
		resumed[p] = resumedScanTrack{rec: rec, aliasFrom: it.AliasFrom}
	}
	if len(resumed) > 0 {
		c.resume = resumed
		Logf("INFO", fmt.Sprintf("Resuming scan from checkpoint: %d / %d tracks reused", len(resumed), total))
	}
	return len(resumed)
}

func (c *scanCtx) resumeRecordValid(path string, rec Obj) bool {
	if rec == nil || core.Str(rec["path"]) != path || core.Str(rec["rules"]) != RulesVer {
		return false
	}
	if _, err := os.Stat(path); err != nil {
		return false
	}
	lrcSig := lrcSigArrCachedWith(c.analyzer.pair[path], rec, c.analyzer.statMemo)
	if !SameSig(rec["sig"], trackSigWith(path, lrcSig, c.analyzer.cfg, c.analyzer.statMemo)) {
		return false
	}
	if p := core.Str(rec["cover_embedded_path"]); p != "" {
		st, err := os.Stat(p)
		if err != nil || st.Size() == 0 || !c.analyzer.covers.pin(p) {
			return false
		}
	}
	return true
}
