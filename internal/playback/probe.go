// Package playback 是试听的音频判定与无损预处理：规格探测、是否需要转码、
// FLAC 坏封面剥离、M4A faststart 重排和 MIME 判定。
//
// 这里不写 HTTP 响应、不碰鉴权；缓存文件的命名/GC 仍在 HTTP 层，后续再下沉。
package playback

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/avio"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
)

const probeTimeout = 15 * time.Second

// Prober 按「路径 + 大小 + mtime」缓存音频规格。ffprobe 与内置解析共用
// 同一份缓存：拖动进度条时不能每个 Range 请求都重新解析整首音频。
type Prober struct {
	mu      sync.Mutex
	cache   map[string]core.Obj
	ffprobe func() string
}

func NewProber(ffprobe func() string) *Prober {
	return &Prober{cache: map[string]core.Obj{}, ffprobe: ffprobe}
}

// ResetCache 清空规格缓存；测试和配置切换后可调用。
func (p *Prober) ResetCache() {
	p.mu.Lock()
	p.cache = map[string]core.Obj{}
	p.mu.Unlock()
}

func (p *Prober) remember(key string, r core.Obj) {
	p.mu.Lock()
	if p.cache == nil {
		p.cache = map[string]core.Obj{}
	}
	if len(p.cache) > 512 {
		p.cache = map[string]core.Obj{}
	}
	p.cache[key] = r
	p.mu.Unlock()
}

// Probe 返回音频规格；ffprobe 不可用时回退到内置解析。
func (p *Prober) Probe(path string) core.Obj {
	st, err := os.Stat(path) // #nosec G703 -- path 为 API 层已校验音乐目录后的曲目/缓存路径
	if err != nil {
		return core.Obj{}
	}
	// 纳秒级 mtime：同一秒内被重新写入的音频不能命中旧规格缓存。
	ks := fmt.Sprintf("%s|%d|%d", path, st.Size(), st.ModTime().UnixNano())
	p.mu.Lock()
	if v, ok := p.cache[ks]; ok {
		cp := core.Obj{}
		for k, x := range v {
			cp[k] = x
		}
		p.mu.Unlock()
		return cp
	}
	p.mu.Unlock()

	if p.ffprobe != nil {
		if exe := strings.TrimSpace(p.ffprobe()); exe != "" {
			if r := probeExecutable(path, exe); len(r) > 0 {
				p.remember(ks, r)
				return r
			}
		}
	}
	if r := probeFallback(path); len(r) > 0 {
		p.remember(ks, r)
		return r
	}
	return core.Obj{}
}

func probeExecutable(path, exe string) core.Obj {
	out, err := avio.Run(exe, probeTimeout,
		"-v", "quiet", "-print_format", "json", "-show_streams", "-select_streams", "a:0", path)
	if err != nil {
		return nil
	}
	return parseProbeJSON(out)
}

func parseProbeJSON(out []byte) core.Obj {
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
		return nil
	}
	for _, s := range data.Streams {
		if s.CodecType != "audio" {
			continue
		}
		r := core.Obj{}
		if n, ok := IntOf(s.SampleRate); ok {
			r["sample_rate"] = n
		}
		if n, ok := IntOf(s.Channels); ok {
			r["channels"] = n
		}
		r["codec"] = s.CodecName
		raw := s.BitsPerRaw
		if n, ok := IntOf(raw); !ok || n <= 0 {
			raw = s.BitsPerSample
		}
		if n, ok := IntOf(raw); ok && n > 0 {
			r["bits"] = n
		}
		return r
	}
	return nil
}

func probeFallback(path string) core.Obj {
	// ffprobe 不存在时用内置解析兜底（FLAC/MP3/M4A 都能拿到采样率/位深/声道/编码）
	info, err := media.ReadAudio(path)
	if err != nil || info == nil {
		return nil
	}
	r := core.Obj{"sample_rate": info.Rate, "bits": info.Bits, "channels": info.Channels}
	if info.Codec != "" {
		r["codec"] = info.Codec
	}
	return r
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
func NeedsTranscode(info core.Obj) bool {
	if len(info) == 0 {
		return false
	}
	sr, _ := IntOf(info["sample_rate"])
	bits, _ := IntOf(info["bits"])
	ch, _ := IntOf(info["channels"])
	if sr > 192000 || bits > 24 || ch > 2 {
		return true
	}
	switch strings.ToLower(core.Str(info["codec"])) {
	case "alac", "ac-3", "ec-3", "aac_latm":
		return true
	}
	if strings.HasPrefix(strings.ToLower(core.Str(info["codec"])), "dsd") ||
		strings.EqualFold(core.Str(info["codec"]), "dst") {
		return true
	}
	return false
}
