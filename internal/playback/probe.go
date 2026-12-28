// Package playback 是试听的音频判定与无损预处理：规格探测、是否需要转码、
// FLAC 坏封面剥离、M4A faststart 重排和 MIME 判定。
//
// 这里不写 HTTP 响应、不碰鉴权；缓存文件的命名/GC 仍在 HTTP 层，后续再下沉。
package playback

import (
	"container/list"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/avio"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
)

const probeTimeout = 15 * time.Second

const probeCacheLimit = 512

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
}

// Prober 按「路径 + 大小 + mtime」缓存音频规格。ffprobe 与内置解析共用
// 同一份 LRU 缓存：拖动进度条时不能每个 Range 请求都重新解析整首音频，
// 超过上限只淘汰最久未使用的条目，不能整表清空导致热门曲目全部 miss。
type Prober struct {
	mu      sync.Mutex
	cache   map[string]*list.Element
	order   *list.List
	ffprobe func() string
}

func NewProber(ffprobe func() string) *Prober {
	return &Prober{
		cache:   make(map[string]*list.Element, probeCacheLimit),
		order:   list.New(),
		ffprobe: ffprobe,
	}
}

// ResetCache 清空规格缓存；测试和配置切换后可调用。
func (p *Prober) ResetCache() {
	p.mu.Lock()
	p.cache = make(map[string]*list.Element, probeCacheLimit)
	p.order = list.New()
	p.mu.Unlock()
}

func (p *Prober) lookup(key string) (ProbeInfo, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	el, ok := p.cache[key]
	if !ok {
		return ProbeInfo{}, false
	}
	p.order.MoveToFront(el)
	return el.Value.(probeCacheEntry).info, true
}

func (p *Prober) remember(key string, r ProbeInfo) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cache == nil {
		p.cache = make(map[string]*list.Element, probeCacheLimit)
	}
	if p.order == nil {
		p.order = list.New()
	}
	if el, ok := p.cache[key]; ok {
		el.Value = probeCacheEntry{key: key, info: r}
		p.order.MoveToFront(el)
		return
	}
	el := p.order.PushFront(probeCacheEntry{key: key, info: r})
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
	return p.ProbeIdentity(path, path)
}

// ProbeIdentity 以 identity（源文件）的状态做缓存键，实际探测 path。
// path 可能是 playcache 派生的无损副本，其 mtime 会被刷新；用源文件做键
// 才能保证同一份源音频的每个 Range/试听请求都命中同一份规格缓存。
func (p *Prober) ProbeIdentity(identity, path string) ProbeInfo {
	st, err := os.Stat(path) // #nosec G703 -- path 为 API 层已校验音乐目录后的曲目/缓存路径
	if err != nil {
		return ProbeInfo{}
	}
	keyPath, keyStat := identity, st
	if identity != "" && identity != path {
		if ist, ierr := os.Stat(identity); ierr == nil { // #nosec G703 -- identity 为已校验的源音频路径
			keyStat = ist
		} else {
			// 源文件暂时 stat 不到时退回实际文件状态，至少保持当前请求可探测。
			keyPath = path
		}
	} else {
		keyPath = path
	}
	// 纳秒级 mtime：同一秒内被重新写入的音频不能命中旧规格缓存。
	ks := fmt.Sprintf("%s|%s|%d|%d", keyPath, path, keyStat.Size(), keyStat.ModTime().UnixNano())
	if v, ok := p.lookup(ks); ok {
		return v
	}

	if p.ffprobe != nil {
		if exe := strings.TrimSpace(p.ffprobe()); exe != "" {
			if r, ok := probeExecutable(path, exe); ok {
				p.remember(ks, r)
				return r
			}
		}
	}
	if r, ok := probeFallback(path); ok {
		p.remember(ks, r)
		return r
	}
	return ProbeInfo{}
}

func probeExecutable(path, exe string) (ProbeInfo, bool) {
	out, err := avio.Run(exe, probeTimeout,
		"-v", "quiet", "-print_format", "json", "-show_streams", "-select_streams", "a:0", path)
	if err != nil {
		return ProbeInfo{}, false
	}
	return parseProbeJSON(out)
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
