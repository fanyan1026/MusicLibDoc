package httpapi

// 试听管线：探测音频参数、判定是否需要转码、修 FLAC 坏封面、M4A faststart 重排，
// 最后按 Range 把缓存文件发出去。缓存文件本身的命名/记账/GC 在 playcache.go。
// app.py 的 _audio / _flac_fix_cache / _play_cache）。
//
// 有些 FLAC 的封面图元数据是坏的（PICTURE 块的 MIME/图像头不规范），Chrome 解析
// metadata 就失败，整首报 DEMUXER_ERROR_COULD_NOT_OPEN。这类文件先做一次「去 PICTURE
// 块」的无损拷贝缓存再发；只有真正超规格（>192k / >24bit / 多声道）才退回 mp3 转码。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/avio"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// ffmpeg / ffprobe 走与检测任务相同的解析顺序：设置里的路径优先，其次 PATH 与
// 内置候选。原先只查 PATH，导致「设置里填了完整路径」的部署出现检测能跑、
// 试听转码与歌词音频诊断却报找不到 ffmpeg。配置不可用时仍退回 PATH，
// 不把原本能用的部署弄坏。
func findFFmpeg() string {
	if ff, _ := jobs.ResolveFFmpegPair(); ff != "" {
		return ff
	}
	return avio.FindFFmpeg()
}

func findFFprobe() string {
	if _, fp := jobs.ResolveFFmpegPair(); fp != "" {
		return fp
	}
	return avio.FindFFprobe()
}

// probeCache 按「路径+大小+修改时间」缓存规格，拖动进度条时不再反复起 ffprobe。
var (
	probeCacheMu sync.Mutex
	probeCache   = map[string]core.Obj{}
)

func probeStream(path string) core.Obj {
	st, err := os.Stat(path) // #nosec G703 -- path 为 API 层已校验音乐目录后的曲目/缓存路径
	if err != nil {
		return core.Obj{}
	}
	// 用纳秒级 mtime：同一秒内被重新写入的音频不能命中旧规格缓存。
	ks := fmt.Sprintf("%s|%d|%d", path, st.Size(), st.ModTime().UnixNano())
	probeCacheMu.Lock()
	if v, ok := probeCache[ks]; ok {
		cp := core.Obj{}
		for k, x := range v {
			cp[k] = x
		}
		probeCacheMu.Unlock()
		return cp
	}
	probeCacheMu.Unlock()

	if exe := findFFprobe(); exe != "" {
		out, err := runWithTimeout(exe, playCacheProbeTimeout,
			"-v", "quiet", "-print_format", "json", "-show_streams", "-select_streams", "a:0", path)
		if err == nil {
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
			if json.Unmarshal(out, &data) == nil {
				for _, s := range data.Streams {
					if s.CodecType != "audio" {
						continue
					}
					r := core.Obj{}
					if n, ok := intOf(s.SampleRate); ok {
						r["sample_rate"] = n
					}
					if n, ok := intOf(s.Channels); ok {
						r["channels"] = n
					}
					r["codec"] = s.CodecName
					raw := s.BitsPerRaw
					if n, ok := intOf(raw); !ok || n <= 0 {
						raw = s.BitsPerSample
					}
					if n, ok := intOf(raw); ok && n > 0 {
						r["bits"] = n
					}
					probeCacheMu.Lock()
					if len(probeCache) > 512 {
						probeCache = map[string]core.Obj{}
					}
					probeCache[ks] = r
					probeCacheMu.Unlock()
					return r
				}
			}
		}
	}
	// ffprobe 不存在时用内置解析兜底（FLAC/MP3/M4A 都能拿到采样率/位深/声道/编码）
	if info, err := media.ReadAudio(path); err == nil && info != nil {
		r := core.Obj{"sample_rate": info.Rate, "bits": info.Bits, "channels": info.Channels}
		if info.Codec != "" {
			r["codec"] = info.Codec
		}
		return r
	}
	return core.Obj{}
}

func intOf(v interface{}) (int, bool) {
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

func runWithTimeout(exe string, timeout time.Duration, args ...string) ([]byte, error) {
	return avio.Run(exe, timeout, args...)
}

// NeedsTranscode 判断浏览器是否能直接播放，不能则转码成 mp3。
// 两类：① 超过 192k / 位深 >24 / 多声道的极端规格；② 浏览器普遍不支持的编码
// （ALAC / AC-3 / E-AC-3）。M4A 常见 alac，Chrome/Edge 根本不解码，表现就是
// 弹窗开了、进度条在但没声音——以前只看采样率/位深/声道，alac 全指标正常就漏网了。
func NeedsTranscode(info core.Obj) bool {
	if len(info) == 0 {
		return false
	}
	sr, _ := intOf(info["sample_rate"])
	bits, _ := intOf(info["bits"])
	ch, _ := intOf(info["channels"])
	if sr > 192000 || bits > 24 || ch > 2 {
		return true
	}
	// 注意：flac 不在此列——Chrome/Edge/Firefox 原生支持 FLAC，强制转码只是
	// 徒增开销和等待；FLAC 的降级转码仍由上面的超规格判断（>24bit/多声道）负责。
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

var picMagic = [][]byte{
	{0xFF, 0xD8, 0xFF}, []byte("\x89PNG\r\n\x1a\n"),
	[]byte("GIF87a"), []byte("GIF89a"), []byte("BM"),
}

type flacPicVerdict struct {
	bad   bool
	size  int64
	mtime int64
}

var (
	flacPicMu    sync.Mutex
	flacPicCache = map[string]flacPicVerdict{}
)

const flacPicCacheMax = 2048

// FlacBadPicture 带按「路径 + 大小 + mtime」的缓存：播放器一次试听会发多个
// Range 请求，每请求都整块读 16MB PICTURE 在 SMB 上会让首帧明显变慢。
func FlacBadPicture(path string) bool {
	st, err := os.Stat(path) // #nosec G703 -- path 为 API 层已校验音乐目录后的曲目/缓存路径
	if err != nil {
		return false
	}
	key := path
	flacPicMu.Lock()
	if v, ok := flacPicCache[key]; ok && v.size == st.Size() && v.mtime == st.ModTime().UnixNano() {
		flacPicMu.Unlock()
		return v.bad
	}
	flacPicMu.Unlock()
	bad := flacBadPictureUncached(path)
	flacPicMu.Lock()
	if len(flacPicCache) >= flacPicCacheMax {
		// 粗暴但足够：试听缓存不需要精确 LRU，满了整表清一次。
		flacPicCache = map[string]flacPicVerdict{}
	}
	flacPicCache[key] = flacPicVerdict{bad: bad, size: st.Size(), mtime: st.ModTime().UnixNano()}
	flacPicMu.Unlock()
	return bad
}

func flacBadPictureUncached(path string) bool {
	st, err := os.Stat(path) // #nosec G703 -- path 为 API 层已校验音乐目录后的曲目/缓存路径
	if err != nil || st.Size() < 8 {
		return false
	}
	f, err := os.Open(path) // #nosec G304 G703 -- path 为已校验音乐目录后的曲目路径，仅只读探测
	if err != nil {
		return false
	}
	defer f.Close()
	head4 := make([]byte, 4)
	if _, err := io.ReadFull(f, head4); err != nil || string(head4) != "fLaC" {
		return false
	}
	last := false
	for !last {
		if _, err := io.ReadFull(f, head4); err != nil {
			return false
		}
		last = head4[0]&0x80 != 0
		btype := head4[0] & 0x7F
		size := int(head4[1])<<16 | int(head4[2])<<8 | int(head4[3])
		if btype == 6 {
			body := make([]byte, size)
			if _, err := io.ReadFull(f, body); err != nil {
				return false
			}
			// 复用 tags.go 的 PICTURE 解析：它按 type(4)+mimeLen(4)+... 正确偏移，
			// 且对声明长度越界直接判无效，不能用截断数据冒充好封面。
			pic := media.ParsePicture(body)
			if pic == nil || len(pic.Data) == 0 {
				return true
			}
			if !strings.HasPrefix(strings.ToLower(pic.Mime), "image/") {
				return true
			}
			for _, m := range picMagic {
				if bytes.HasPrefix(pic.Data, m) {
					return false
				}
			}
			return true
		}
		if _, err := f.Seek(int64(size), io.SeekCurrent); err != nil {
			return false
		}
	}
	return false
}

// flacStripPictures 去掉 PICTURE 块、音频帧原样拷贝（无损、纯 IO）。
func flacStripPictures(src, dst string) bool {
	f, err := os.Open(src) // #nosec G304 G703 -- src 为已校验音乐目录后的音频源文件，仅无损拷贝
	if err != nil {
		return false
	}
	defer f.Close()
	head4 := make([]byte, 4)
	if _, err := io.ReadFull(f, head4); err != nil || string(head4) != "fLaC" {
		return false
	}
	type blk struct {
		typ  byte
		body []byte
	}
	var blocks []blk
	last := false
	for !last {
		if _, err := io.ReadFull(f, head4); err != nil {
			return false
		}
		last = head4[0]&0x80 != 0
		btype := head4[0] & 0x7F
		size := int(head4[1])<<16 | int(head4[2])<<8 | int(head4[3])
		if btype == 6 {
			if _, err := f.Seek(int64(size), io.SeekCurrent); err != nil {
				return false
			}
			continue
		}
		body := make([]byte, size)
		if _, err := io.ReadFull(f, body); err != nil {
			return false
		}
		blocks = append(blocks, blk{btype, body})
	}
	audioAt, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return false
	}
	o, err := os.CreateTemp(filepath.Dir(dst), filepath.Base(dst)+".*.tmp")
	if err != nil {
		return false
	}
	tmp := o.Name()
	defer func() { _ = os.Remove(tmp) }() // #nosec G703 -- dst/tmp 都在 data/playcache 下，文件名是曲目路径的哈希键，非请求可控
	if _, err := o.Write([]byte("fLaC")); err != nil {
		_ = o.Close()
		return false
	}
	for i, b := range blocks {
		flag := b.typ
		if i == len(blocks)-1 {
			flag |= 0x80
		}
		n := len(b.body)
		if n < 0 || n > 0xFFFFFF {
			_ = o.Close()
			return false
		}
		if _, err := o.Write([]byte{flag, media.ByteFromInt(n >> 16), media.ByteFromInt(n >> 8), media.ByteFromInt(n)}); err != nil {
			_ = o.Close()
			return false
		}
		if _, err := o.Write(b.body); err != nil {
			_ = o.Close()
			return false
		}
	}
	if _, err := f.Seek(audioAt, io.SeekStart); err != nil {
		_ = o.Close()
		return false
	}
	if _, err := io.Copy(o, f); err != nil {
		_ = o.Close()
		return false
	}
	if err := o.Close(); err != nil {
		return false
	}
	if st, err := os.Stat(tmp); err == nil && st.Size() > playCacheMinValidBytes { // #nosec G703 -- dst/tmp 都在 data/playcache 下，文件名是曲目路径的哈希键，非请求可控
		if err := os.Rename(tmp, dst); err == nil { // #nosec G703 -- dst/tmp 都在 data/playcache 下，文件名是曲目路径的哈希键，非请求可控
			return true
		}
	}
	return false
}

// M4AFaststart 把文件尾的 moov 移到 mdat 之前（纯 IO 重排，不转码、不改编码）。
// ffmpeg 默认产出的 M4A/MP4 把 moov 放在文件尾；浏览器 <audio preload=metadata>
// 只拉文件头，读不到 moov 就拿不到时长，进度条显示 0/0 且无法播放。
// moov 前移后 mdat 整体后移 moov 的长度，必须同步修正 stco/co64 绝对偏移。
// 本来就 faststart、或缺 moov/mdat、或结构异常时返回 nil（保持原文件）。
func M4AFaststart(data []byte) []byte {
	tops := media.M4AParseBoxes(data, 0, len(data))
	var moov, firstMdat *media.M4ABoxRef
	for i := range tops {
		if tops[i].Typ == "moov" && moov == nil {
			moov = &tops[i]
		}
		if tops[i].Typ == "mdat" && firstMdat == nil {
			firstMdat = &tops[i]
		}
	}
	if moov == nil || firstMdat == nil || moov.Start < firstMdat.Start {
		return nil // moov 已在前，或结构不支持
	}
	moovLen := moov.End - moov.Start
	newMoov := append([]byte(nil), data[moov.Start:moov.End]...)
	// 只有原来位于首个 mdat 与 moov 之间的数据会后移；moov 后面的
	// mdat 在重排前后绝对位置不变，不能统一增加所有 chunk offset。
	media.PatchM4AChunkOffsetsInRange(newMoov, 0, len(newMoov), int64(moovLen), int64(firstMdat.Start), int64(moov.Start))
	out := make([]byte, 0, len(data))
	out = append(out, data[:firstMdat.Start]...)
	out = append(out, newMoov...)
	out = append(out, data[firstMdat.Start:moov.Start]...)
	out = append(out, data[moov.End:]...)
	return out
}

// m4aFaststartCache 生成 faststart 副本缓存到 data/playcache/<hash>.fast.m4a。
func m4aFaststartCache(path string) string {
	out, ok := playCachePath(path, ".fast.m4a")
	if !ok {
		return ""
	}
	unlock := lockPlayCache(out)
	defer unlock()
	markPlayCacheFresh(out)
	if st, err := os.Stat(out); err == nil && st.Size() > 1024 { // #nosec G703 -- dst/tmp 都在 data/playcache 下，文件名是曲目路径的哈希键，非请求可控
		touchCache(out)
		return out
	}
	_ = os.MkdirAll(filepath.Dir(out), 0o750) // #nosec G703 -- dst/tmp 都在 data/playcache 下，文件名是曲目路径的哈希键，非请求可控
	tmpFile, err := os.CreateTemp(filepath.Dir(out), filepath.Base(out)+".*.tmp")
	if err != nil {
		return ""
	}
	tmp := tmpFile.Name()
	defer func() { _ = os.Remove(tmp) }() // #nosec G703 -- dst/tmp 都在 data/playcache 下，文件名是曲目路径的哈希键，非请求可控

	src, err := os.Open(path) // #nosec G304 G703 -- path 为已校验音乐目录后的音频源文件，只读转码
	if err != nil {
		_ = tmpFile.Close()
		return ""
	}
	changed, err := streamM4AFaststart(src, tmpFile)
	_ = src.Close()
	if err != nil || !changed {
		_ = tmpFile.Close()
		return ""
	}
	if err := tmpFile.Close(); err != nil {
		return ""
	}
	if err := os.Rename(tmp, out); err != nil { // #nosec G703 -- dst/tmp 都在 data/playcache 下，文件名是曲目路径的哈希键，非请求可控
		return ""
	}
	Logf("INFO", "Playback: faststart reorder: "+filepath.Base(path))
	PlayCacheGCKeep(out)
	return out
}

// maxFaststartMoovBytes 与读取侧保持一致：moov 超过 64 MiB 时放弃缓存重排，
// 避免为了试听再次把超大元数据块整块读进内存。
const maxFaststartMoovBytes = 64 << 20

// streamM4AFaststart 把文件尾的 moov 移到 mdat 之前，只把 moov 读入内存，
// 前缀与 mdat 正文用 Seek + io.CopyN 流式写入，避免额外复制整首音频。
func streamM4AFaststart(src *os.File, dst io.Writer) (bool, error) {
	st, err := src.Stat()
	if err != nil {
		return false, err
	}
	tops := media.M4ATopLevelBoxes(src, st.Size())
	var moov, firstMdat *media.M4ABoxRef
	for i := range tops {
		if tops[i].Typ == "moov" && moov == nil {
			moov = &tops[i]
		}
		if tops[i].Typ == "mdat" && firstMdat == nil {
			firstMdat = &tops[i]
		}
	}
	if moov == nil || firstMdat == nil || moov.Start < firstMdat.Start {
		return false, nil
	}
	moovLen := moov.End - moov.Start
	if moovLen <= 0 || moovLen > maxFaststartMoovBytes {
		return false, nil
	}
	newMoov := make([]byte, moovLen)
	if _, err := src.ReadAt(newMoov, int64(moov.Start)); err != nil {
		return false, err
	}
	// 只有原来位于首个 mdat 与 moov 之间的数据会后移；moov 后面的
	// mdat 在重排前后绝对位置不变，不能统一增加所有 chunk offset。
	media.PatchM4AChunkOffsetsInRange(newMoov, 0, len(newMoov), int64(moovLen), int64(firstMdat.Start), int64(moov.Start))

	copyRange := func(start, end int) error {
		if start >= end {
			return nil
		}
		if _, err := src.Seek(int64(start), io.SeekStart); err != nil {
			return err
		}
		_, err := io.CopyN(dst, src, int64(end-start))
		return err
	}
	if err := copyRange(0, firstMdat.Start); err != nil {
		return false, err
	}
	if _, err := dst.Write(newMoov); err != nil {
		return false, err
	}
	if err := copyRange(firstMdat.Start, moov.Start); err != nil {
		return false, err
	}
	if err := copyRange(moov.End, int(st.Size())); err != nil {
		return false, err
	}
	return true, nil
}

// audioCtype 扩展名 → MIME（与 Python _audio_ctype 一致）。
func audioCtype(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp3":
		return "audio/mpeg"
	case ".flac":
		return "audio/flac"
	case ".m4a":
		return "audio/mp4"
	case ".aac":
		return "audio/aac"
	case ".ogg", ".opus", ".oga":
		return "audio/ogg"
	case ".wav":
		return "audio/wav"
	case ".ape":
		return "audio/x-ape"
	case ".wma", ".asf":
		return "audio/x-ms-wma"
	case ".dsf":
		return "audio/x-dsf"
	case ".dff":
		return "audio/x-dff"
	}
	return "application/octet-stream"
}

// safeInside 判断路径是否在允许的音乐目录内（实现已下沉到 internal/store）。
// 必须解析符号链接：NAS 音乐目录里常有软链，直接比较字面路径会让
// 「音乐目录内的软链」被误拒，或让「指向目录外的软链」被误放行。
func safeInside(path string, dirs []string) bool { return store.SafeInside(path, dirs) }

// ServeAudio 带 Range 的音频流（对应 Python app.py 的 _audio）。
func ServeAudio(w http.ResponseWriter, r *http.Request, rec core.Obj, path string) {
	playPath, ctype := path, audioCtype(path)
	ext := strings.ToLower(filepath.Ext(path))
	// 坏封面和超规格是两件独立的事：先修封面，再判断修好的文件是否需要转码。
	// 原来是 if / else if，坏封面 + 超规格 FLAC 只会修封面不转码，Chrome 仍播不了。
	if ext == ".flac" && FlacBadPicture(path) {
		if fixed := flacFixCache(path); fixed != "" {
			playPath = fixed
		}
	}
	// DSF / DFF 是 1-bit DSD，浏览器没有解码器，必须一律转 mp3。
	// 不能先 probe 再判断：即使 ffprobe 探不到，也不能把原始 DSD 丢给浏览器。
	if ext == ".dsf" || ext == ".dff" {
		cached := playCacheMp3From(path, playPath)
		if cached == "" {
			WriteErrC(w, 415, "play_dsd_ffmpeg_missing", "DSD 试听需要服务器上的 ffmpeg（且包含 DSD 解码器）；请先在飞牛应用中心安装/修复 ffmpeg，或把该曲目转成 FLAC 后再试听", nil)
			return
		}
		playPath, ctype = cached, "audio/mpeg"
	} else if ext == ".wma" || ext == ".asf" {
		// 浏览器没有 WMA 解码器（Chrome/Firefox 都不支持），必须转码；
		// 不能直接把原始 WMA 交给播放器，那样只会得到一句「无法播放」。
		if cached := playCacheMp3From(path, playPath); cached != "" {
			playPath, ctype = cached, "audio/mpeg"
		} else {
			WriteErrC(w, 415, "play_wma_ffmpeg_missing", "WMA 试听需要服务器上的 ffmpeg（用于转码）；请先在飞牛应用中心安装/修复 ffmpeg，或把该曲目转成 FLAC/MP3 后再试听", nil)
			return
		}
	} else if NeedsTranscode(probeStream(playPath)) {
		// ALAC / 超规格：转码成 mp3。转码产物本身浏览器可直接播，无需 faststart。
		// 键锚定源文件：修封面产物在命中时会被 touch，用它算键会永远 miss。
		// 转码失败必须明确 415，不能把原文件直接丢给浏览器——那样只会静默无声。
		if cached := playCacheMp3From(path, playPath); cached != "" {
			playPath, ctype = cached, "audio/mpeg"
		} else {
			WriteErrC(w, 415, "play_transcode_failed", "该曲目需要 ffmpeg 转码成 MP3 才能试听（ALAC 或超出浏览器支持的规格），但服务器转码失败或未安装 ffmpeg；请安装/修复 ffmpeg，或把该曲目转成普通 FLAC/MP3 后再试听", nil)
			return
		}
	} else if ext == ".m4a" || ext == ".m4b" || ext == ".mp4" || ext == ".aac" {
		// 浏览器能解码（普通 AAC），但 moov 在文件尾时读不到时长（进度条 0/0）。
		// 纯 IO 重排把 moov 移到前面，不动音频数据。
		if fixed := m4aFaststartCache(playPath); fixed != "" {
			playPath = fixed
		}
	}
	// 先打开再写响应头：以前先 WriteHeader 再 os.Open，文件打不开时会返回
	// 一个声称有 Content-Length 的空响应，播放器只能看到“加载失败”。
	f, err := os.Open(playPath) // #nosec G304 G703 -- playPath 为目标音频或应用私有试听缓存，目标入口已校验音乐目录
	if err != nil {
		if os.IsPermission(err) {
			// 飞牛 2.3.06 起应用按 run-as=package 以 musiclibdoc 账号运行，
			// 当前用户 ACL 通过也不代表应用账号能读文件内容。这里必须区分，
			// 否则前端只会显示误导性的「音频文件不存在」。
			WriteErrC(w, http.StatusForbidden, "audio_permission_denied", "应用账号无权读取该音频文件（permission denied）："+filepath.Base(playPath)+"。请在飞牛「设置 → 应用 → 乐库医生 → 访问权限」添加该音乐目录，或修正文件/目录读取权限后重启应用", core.Obj{"name": filepath.Base(playPath)})
		} else {
			WriteErrC(w, http.StatusNotFound, "audio_not_found", "音频文件不存在："+filepath.Base(playPath), core.Obj{"name": filepath.Base(playPath)})
		}
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		if err != nil && os.IsPermission(err) {
			WriteErrC(w, http.StatusForbidden, "audio_stat_denied", "应用账号无权读取该音频文件状态（permission denied）："+filepath.Base(playPath), core.Obj{"name": filepath.Base(playPath)})
		} else {
			WriteErrC(w, http.StatusNotFound, "audio_not_found", "音频文件不存在："+filepath.Base(playPath), core.Obj{"name": filepath.Base(playPath)})
		}
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "private, max-age=600")
	http.ServeContent(w, r, filepath.Base(playPath), st.ModTime(), f)
}
