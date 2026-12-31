// Package playback 是试听的音频判定与无损预处理：规格探测、是否需要转码、
// FLAC 坏封面剥离、M4A faststart 重排和 MIME 判定。
//
// 这里不写 HTTP 响应、不碰鉴权；缓存文件的命名/GC 仍在 HTTP 层，后续再下沉。
package playback

import (
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/avio"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
)

const probeTimeout = 15 * time.Second

const probeCacheLimit = 512

// 探测失败（损坏/不支持格式）短期缓存，避免同一坏文件被反复试听时每次
// 重新拉起 ffprobe；成功规格仍按文件身份长期缓存。
const probeFailureTTL = 30 * time.Second

// 同一时间最多并发多少个不同键的实际探测，防止大量坏文件请求把 NAS CPU
// 打满；同一键的并发请求会被单飞合并。
const probeMaxConcurrency = 4

// ProbeInfo 是试听所需的音频流规格；零值表示没有探到可用音频信息。
type ProbeInfo struct {
	SampleRate int
	Bits       int
	Channels   int
	Codec      string
}

type probeCacheEntry struct {
	key  string
	info ProbeInfo
	// expires 仅失败结果使用；成功结果为零值表示不过期。
	expires time.Time
}

type probeCall struct {
	done      chan struct{}
	info      ProbeInfo
	completed bool
}

// ProbeStats 是 Prober 的累计计数，供 /debug/metrics 诊断缓存命中与探测失败情况。
// 计数只增不减，ResetCache 不清零。
type ProbeStats struct {
	Requests      uint64 `json:"requests"`
	CacheHits     uint64 `json:"cache_hits"`
	CacheMisses   uint64 `json:"cache_misses"`
	Coalesced     uint64 `json:"coalesced"`
	Success       uint64 `json:"success"`
	Failure       uint64 `json:"failure"`
	UncachedFails uint64 `json:"uncached_failures"`
}

// Prober 按「路径 + 大小 + mtime」缓存音频规格。ffprobe 与内置解析共用
// 同一份 LRU 缓存：拖动进度条时不能每个 Range 请求都重新解析整首音频，
// 超过上限只淘汰最久未使用的条目，不能整表清空导致热门曲目全部 miss。
// 失败结果短期缓存；同键并发探测单飞，不同键的实际探测限制并发数。
type Prober struct {
	mu       sync.Mutex
	cache    map[string]*list.Element
	order    *list.List
	inflight map[string]*probeCall
	ffprobe  func() string
	gate     *probeGate
	stats    probeCounters
}

type probeCounters struct {
	requests      atomic.Uint64
	cacheHits     atomic.Uint64
	cacheMisses   atomic.Uint64
	coalesced     atomic.Uint64
	success       atomic.Uint64
	failure       atomic.Uint64
	uncachedFails atomic.Uint64
}

// Stats 返回探测计数快照；零值 Prober 也安全。
func (p *Prober) Stats() ProbeStats {
	return ProbeStats{
		Requests:      p.stats.requests.Load(),
		CacheHits:     p.stats.cacheHits.Load(),
		CacheMisses:   p.stats.cacheMisses.Load(),
		Coalesced:     p.stats.coalesced.Load(),
		Success:       p.stats.success.Load(),
		Failure:       p.stats.failure.Load(),
		UncachedFails: p.stats.uncachedFails.Load(),
	}
}

func NewProber(ffprobe func() string) *Prober {
	return &Prober{
		cache:    make(map[string]*list.Element, probeCacheLimit),
		order:    list.New(),
		inflight: make(map[string]*probeCall),
		gate:     newProbeGate(probeMaxConcurrency),
		ffprobe:  ffprobe,
	}
}

// ResetCache 清空规格缓存；测试和配置切换后可调用。
func (p *Prober) ResetCache() {
	p.mu.Lock()
	p.cache = make(map[string]*list.Element, probeCacheLimit)
	p.order = list.New()
	p.inflight = make(map[string]*probeCall)
	p.mu.Unlock()
}

func (p *Prober) lookup(key string) (ProbeInfo, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lookupLocked(key, time.Now())
}

func (p *Prober) lookupLocked(key string, now time.Time) (ProbeInfo, bool) {
	el, ok := p.cache[key]
	if !ok {
		return ProbeInfo{}, false
	}
	entry := el.Value.(probeCacheEntry)
	if !entry.expires.IsZero() && !now.Before(entry.expires) {
		p.order.Remove(el)
		delete(p.cache, key)
		return ProbeInfo{}, false
	}
	p.order.MoveToFront(el)
	return entry.info, true
}

func (p *Prober) remember(key string, r ProbeInfo) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rememberLocked(key, r, time.Time{})
}

func (p *Prober) rememberLocked(key string, r ProbeInfo, expires time.Time) {
	if p.cache == nil {
		p.cache = make(map[string]*list.Element, probeCacheLimit)
	}
	if p.order == nil {
		p.order = list.New()
	}
	if el, ok := p.cache[key]; ok {
		el.Value = probeCacheEntry{key: key, info: r, expires: expires}
		p.order.MoveToFront(el)
		return
	}
	el := p.order.PushFront(probeCacheEntry{key: key, info: r, expires: expires})
	p.cache[key] = el
	for p.order.Len() > probeCacheLimit {
		oldest := p.order.Back()
		if oldest == nil {
			break
		}
		p.order.Remove(oldest)
		delete(p.cache, oldest.Value.(probeCacheEntry).key)
	}
}

// Probe 返回音频规格；ffprobe 不可用时回退到内置解析。
func (p *Prober) Probe(path string) ProbeInfo {
	info, _ := p.ProbeIdentityContext(context.Background(), path, path)
	return info
}

// ProbeIdentity 以 identity（源文件）的状态做缓存键，实际探测 path。
// path 可能是 playcache 派生的无损副本，其 mtime 会被刷新；用源文件做键
// 才能保证同一份源音频的每个 Range/试听请求都命中同一份规格缓存。
func (p *Prober) ProbeIdentity(identity, path string) ProbeInfo {
	info, _ := p.ProbeIdentityContext(context.Background(), identity, path)
	return info
}

// ProbeIdentityContext 是支持取消与「探测是否完成」状态的版本。
// completed=false 表示等待槽位/执行超时或被取消，调用方不能把零值规格当成
// 「不需要转码」直接放原文件，应返回可重试错误。
func (p *Prober) ProbeIdentityContext(ctx context.Context, identity, path string) (ProbeInfo, bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return ProbeInfo{}, false
	}
	st, err := os.Stat(path) // #nosec G703 -- path 为 API 层已校验音乐目录后的曲目/缓存路径
	if err != nil || !st.Mode().IsRegular() {
		return ProbeInfo{}, true
	}
	p.stats.requests.Add(1)
	keyPath, keyStat := probeKeyIdentity(identity, path, st)
	// 纳秒级 mtime：同一秒内被重新写入的音频不能命中旧规格缓存。
	// 用 NUL 分隔字段：Unix 文件名允许 '|'，但文件名不能含 NUL，避免路径拼接歧义。
	ks := probeCacheKey(keyPath, path, keyStat.Size(), keyStat.ModTime().UnixNano())
	if v, ok := p.lookup(ks); ok {
		p.stats.cacheHits.Add(1)
		return v, true
	}
	p.stats.cacheMisses.Add(1)
	p.mu.Lock()
	if p.inflight == nil {
		p.inflight = make(map[string]*probeCall)
	}
	if call, ok := p.inflight[ks]; ok {
		p.mu.Unlock()
		p.stats.coalesced.Add(1)
		return p.waitProbeCallContext(ctx, call)
	}
	call := &probeCall{done: make(chan struct{})}
	p.inflight[ks] = call
	p.mu.Unlock()

	info, ok, completed := p.probePathContext(ctx, path)
	if ok {
		p.stats.success.Add(1)
	} else {
		p.stats.failure.Add(1)
		if !completed {
			p.stats.uncachedFails.Add(1)
		}
	}
	p.mu.Lock()
	sameCall := p.inflight[ks] == call
	if sameCall {
		delete(p.inflight, ks)
	}
	if sameCall {
		if ok {
			p.rememberLocked(ks, info, time.Time{})
		} else if completed {
			// 只有真正完成的失败（损坏/不支持）才写短期失败缓存；
			// 执行超时/取消/熔断未完成，不能缓存，否则恢复后仍空白 30 秒。
			p.rememberLocked(ks, ProbeInfo{}, time.Now().Add(probeFailureTTL))
		}
	}
	call.info = info
	call.completed = completed
	close(call.done)
	p.mu.Unlock()
	if !ok {
		return ProbeInfo{}, completed
	}
	return info, true
}

// probeKeyIdentity 计算缓存键使用的源身份：identity 可 stat 时用其状态，
// 否则退回实际探测文件的状态，至少保持当前请求可探测。
func probeKeyIdentity(identity, path string, st os.FileInfo) (string, os.FileInfo) {
	if identity == "" || identity == path {
		return path, st
	}
	if ist, err := os.Stat(identity); err == nil { // #nosec G703 -- identity 为已校验的源音频路径
		return identity, ist
	}
	return path, st
}

func probeCacheKey(identity, path string, size, mtime int64) string {
	return identity + "\x00" + path + "\x00" + strconv.FormatInt(size, 10) + "\x00" + strconv.FormatInt(mtime, 10)
}

// waitProbeCall 等待同键在途探测结果，超时或取消后放弃等待，不把请求永久挂住。
func (p *Prober) waitProbeCallContext(ctx context.Context, call *probeCall) (ProbeInfo, bool) {
	timer := time.NewTimer(p.probeWait())
	defer timer.Stop()
	select {
	case <-call.done:
		return call.info, call.completed
	case <-ctx.Done():
		return ProbeInfo{}, false
	case <-timer.C:
		return ProbeInfo{}, false
	}
}

func (p *Prober) probeWait() time.Duration {
	if p.gate != nil {
		return p.gate.wait()
	}
	return probeTimeout
}

// probeExecutableFn 供测试替换实际可执行探测；生产固定为 probeExecutable。
// 返回 (规格, 是否找到音频流, 是否完成)；超时/取消时 completed=false。
var probeExecutableFn = probeExecutable

// probePathContext 在并发槽与超时保护下执行实际探测；挂起槽位占满后的熔断逻辑
// 统一由 probeGate 负责，这里只负责把探测函数交进去。
func (p *Prober) probePathContext(ctx context.Context, path string) (ProbeInfo, bool, bool) {
	gate := p.gate
	if gate == nil {
		// 零值 Prober 也保留超时保护（旧实现 sem 为空时仍走计时等待）。
		gate = &probeGate{}
	}
	return gate.runContext(ctx, func(ctx context.Context) (ProbeInfo, bool, bool) {
		return p.probeOnce(ctx, path)
	})
}

func (p *Prober) probeOnce(ctx context.Context, path string) (info ProbeInfo, ok bool, completed bool) {
	defer func() {
		if recover() != nil {
			info, ok, completed = ProbeInfo{}, false, true
		}
	}()
	if ctx.Err() != nil {
		return ProbeInfo{}, false, false
	}
	if p.ffprobe != nil {
		if exe := strings.TrimSpace(p.ffprobe()); exe != "" {
			r, found, done := probeExecutableFn(ctx, path, exe)
			if !done {
				return ProbeInfo{}, false, false
			}
			if found {
				return r, true, true
			}
		}
	}
	if ctx.Err() != nil {
		return ProbeInfo{}, false, false
	}
	if r, found := probeFallback(path); found {
		return r, true, true
	}
	return ProbeInfo{}, false, true
}

func probeExecutable(ctx context.Context, path, exe string) (ProbeInfo, bool, bool) {
	out, err := avio.RunLimitContext(ctx, exe, probeTimeout, avio.DefaultMaxOutput,
		"-v", "quiet", "-print_format", "json", "-show_streams", "-select_streams", "a:0", path)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, avio.ErrTimeout) {
			return ProbeInfo{}, false, false
		}
		return ProbeInfo{}, false, true
	}
	info, found := parseProbeJSON(out)
	return info, found, true
}

func parseProbeJSON(out []byte) (ProbeInfo, bool) {
	var data struct {
		Streams []struct {
			CodecType     string      `json:"codec_type"`
			SampleRate    interface{} `json:"sample_rate"`
			Channels      interface{} `json:"channels"`
			BitsPerRaw    interface{} `json:"bits_per_raw_sample"`
			BitsPerSample interface{} `json:"bits_per_sample"`
			CodecName     string      `json:"codec_name"`
		} `json:"streams"`
	}
	if json.Unmarshal(out, &data) != nil {
		return ProbeInfo{}, false
	}
	for _, s := range data.Streams {
		if s.CodecType != "audio" {
			continue
		}
		r := ProbeInfo{Codec: s.CodecName}
		if n, ok := IntOf(s.SampleRate); ok {
			r.SampleRate = n
		}
		if n, ok := IntOf(s.Channels); ok {
			r.Channels = n
		}
		raw := s.BitsPerRaw
		if n, ok := IntOf(raw); !ok || n <= 0 {
			raw = s.BitsPerSample
		}
		if n, ok := IntOf(raw); ok && n > 0 {
			r.Bits = n
		}
		return r, true
	}
	return ProbeInfo{}, false
}

func probeFallback(path string) (ProbeInfo, bool) {
	// 目录/FIFO/设备节点不能被媒体解析器当普通文件打开读取，否则可能阻塞读盘。
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return ProbeInfo{}, false
	}
	// ffprobe 不存在时用内置解析兜底（FLAC/MP3/M4A 都能拿到采样率/位深/声道/编码）
	info, err := media.ReadAudio(path)
	if err != nil || info == nil {
		return ProbeInfo{}, false
	}
	return ProbeInfo{
		SampleRate: info.Rate,
		Bits:       info.Bits,
		Channels:   info.Channels,
		Codec:      info.Codec,
	}, true
}

// IntOf 把 JSON/配置里的数字归一成 int；字符串允许前后空格。
func IntOf(v interface{}) (int, bool) {
	switch x := v.(type) {
	case float64:
		return int(x), true
	case int:
		return x, true
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		if err != nil {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

// NeedsTranscode 判断浏览器是否能直接播放，不能则转码成 mp3。
// 两类：① 超过 192k / 位深 >24 / 多声道的极端规格；② 浏览器普遍不支持的编码
// （ALAC / AC-3 / E-AC-3 / DSD）。FLAC 不在强制转码之列，Chrome/Edge/Firefox
// 原生支持，只有超出规格时才走上面的判断。
func NeedsTranscode(info ProbeInfo) bool {
	if info.SampleRate > 192000 || info.Bits > 24 || info.Channels > 2 {
		return true
	}
	codec := strings.ToLower(info.Codec)
	switch codec {
	case "alac", "ac-3", "ec-3", "aac_latm":
		return true
	}
	return strings.HasPrefix(codec, "dsd") || codec == "dst"
}
