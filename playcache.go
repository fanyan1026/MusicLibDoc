package main

// 试听兜底（等值移植 1.8.38 的 tags.probe_stream/flac_bad_picture/flac_strip_pictures +
// app.py 的 _audio / _flac_fix_cache / _play_cache）。
//
// 有些 FLAC 的封面图元数据是坏的（PICTURE 块的 MIME/图像头不规范），Chrome 解析
// metadata 就失败，整首报 DEMUXER_ERROR_COULD_NOT_OPEN。这类文件先做一次「去 PICTURE
// 块」的无损拷贝缓存再发；只有真正超规格（>192k / >24bit / 多声道）才退回 mp3 转码。

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var ffmpegCandidates = []string{
	"/usr/bin/ffmpeg",
	"/usr/local/bin/ffmpeg",
	"/vol1/@appcenter/trim.media/bin/ffmpeg",
	"/var/apps/trim.media/target/bin/ffmpeg",
}

var ffprobeCandidates = []string{
	"/usr/bin/ffprobe",
	"/usr/local/bin/ffprobe",
	"/vol1/@appcenter/trim.media/bin/ffprobe",
	"/var/apps/trim.media/target/bin/ffprobe",
}

func findExe(candidates []string, name string) string {
	if p, err := exec.LookPath(name); err == nil && p != "" {
		return p
	}
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

func findFFmpeg() string  { return findExe(ffmpegCandidates, "ffmpeg") }
func findFFprobe() string { return findExe(ffprobeCandidates, "ffprobe") }

// probeCache 按「路径+大小+修改时间」缓存规格，拖动进度条时不再反复起 ffprobe。
var (
	probeCacheMu sync.Mutex
	probeCache   = map[string]Obj{}
)

func probeStream(path string) Obj {
	st, err := os.Stat(path)
	if err != nil {
		return Obj{}
	}
	// 用纳秒级 mtime：同一秒内被重新写入的音频不能命中旧规格缓存。
	ks := fmt.Sprintf("%s|%d|%d", path, st.Size(), st.ModTime().UnixNano())
	probeCacheMu.Lock()
	if v, ok := probeCache[ks]; ok {
		cp := Obj{}
		for k, x := range v {
			cp[k] = x
		}
		probeCacheMu.Unlock()
		return cp
	}
	probeCacheMu.Unlock()

	if exe := findFFprobe(); exe != "" {
		out, err := runWithTimeout(exe, 15*time.Second,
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
					r := Obj{}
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
						probeCache = map[string]Obj{}
					}
					probeCache[ks] = r
					probeCacheMu.Unlock()
					return r
				}
			}
		}
	}
	// ffprobe 不存在时用内置解析兜底（FLAC/MP3/M4A 都能拿到采样率/位深/声道/编码）
	if info, err := readAudio(path); err == nil && info != nil {
		r := Obj{"sample_rate": info.Rate, "bits": info.Bits, "channels": info.Channels}
		if info.Codec != "" {
			r["codec"] = info.Codec
		}
		return r
	}
	return Obj{}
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
	cmd := exec.Command(exe, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		<-done
		return nil, fmt.Errorf("timeout")
	case err := <-done:
		return out.Bytes(), err
	}
}

// needsTranscode 判断浏览器是否能直接播放，不能则转码成 mp3。
// 两类：① 超过 192k / 位深 >24 / 多声道的极端规格；② 浏览器普遍不支持的编码
// （ALAC / AC-3 / E-AC-3）。M4A 常见 alac，Chrome/Edge 根本不解码，表现就是
// 弹窗开了、进度条在但没声音——以前只看采样率/位深/声道，alac 全指标正常就漏网了。
func needsTranscode(info Obj) bool {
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
	switch strings.ToLower(str(info["codec"])) {
	case "alac", "ac-3", "ec-3", "aac_latm":
		return true
	}
	return false
}

var picMagic = [][]byte{
	{0xFF, 0xD8, 0xFF}, []byte("\x89PNG\r\n\x1a\n"),
	[]byte("GIF87a"), []byte("GIF89a"), []byte("BM"),
}

// flacBadPicture 判断 FLAC 里的 PICTURE 块（type=6）是否坏（MIME 非 image/* 或图像头不认识）。
func flacBadPicture(path string) bool {
	st, err := os.Stat(path)
	if err != nil || st.Size() < 8 {
		return false
	}
	f, err := os.Open(path)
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
			pic := parsePicture(body)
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
	tmp := fmt.Sprintf("%s.%s.tmp", dst, randHex(4))
	defer func() {
		if _, err := os.Stat(tmp); err == nil {
			_ = os.Remove(tmp)
		}
	}()
	f, err := os.Open(src)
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
	o, err := os.Create(tmp)
	if err != nil {
		return false
	}
	o.Write([]byte("fLaC"))
	for i, b := range blocks {
		flag := b.typ
		if i == len(blocks)-1 {
			flag |= 0x80
		}
		n := len(b.body)
		o.Write([]byte{flag, byte(n >> 16), byte(n >> 8), byte(n)})
		o.Write(b.body)
	}
	if _, err := f.Seek(audioAt, io.SeekStart); err != nil {
		o.Close()
		return false
	}
	if _, err := io.Copy(o, f); err != nil {
		o.Close()
		return false
	}
	o.Close()
	if st, err := os.Stat(tmp); err == nil && st.Size() > 1024 {
		if err := os.Rename(tmp, dst); err == nil {
			return true
		}
	}
	return false
}

func randHex(n int) string {
	const chars = "0123456789abcdef"
	b := make([]byte, n*2)
	t := time.Now().UnixNano()
	for i := range b {
		b[i] = chars[(int(t)+i*7)%len(chars)]
	}
	return string(b)
}

// touchCache 在缓存命中时刷新 mtime。playCacheGC 按 mtime 从旧到新淘汰，
// 命中不刷新就意味着「最常听的旧文件先被删、从没听的新文件反而留下」——
// 与注释宣称的 LRU 相反。这里把命中当成一次访问，写回当前时间（失败静默）。
func touchCache(path string) {
	now := time.Now()
	_ = os.Chtimes(path, now, now)
}

// playCacheKey 按「路径+大小+修改时间」做键（与 Python _cache_key 一致，20 位）。
func playCacheKey(path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	// 纳秒级 mtime：同一秒内被替换的音频不能复用旧的去封面/转码缓存。
	raw := fmt.Sprintf("%s|%d|%d", path, st.Size(), st.ModTime().UnixNano())
	sum := sha1.Sum([]byte(raw))
	return hex.EncodeToString(sum[:])[:20], nil
}

func playCachePath(path, ext string) (string, bool) {
	key, err := playCacheKey(path)
	if err != nil {
		return "", false
	}
	return filepath.Join(store.DataDir(), "playcache", key+ext), true
}

// flacFixCache 坏封面 FLAC 的无损拷贝缓存：data/playcache/<hash>.nopic.flac。
func flacFixCache(path string) string {
	out, ok := playCachePath(path, ".nopic.flac")
	if !ok {
		return ""
	}
	if st, err := os.Stat(out); err == nil && st.Size() > 1024 {
		touchCache(out)
		return out
	}
	_ = os.MkdirAll(filepath.Dir(out), 0o755)
	if flacStripPictures(path, out) {
		logf("INFO", "试听修封面元数据："+filepath.Base(path))
		playCacheGC()
		return out
	}
	logf("WARN", "试听去封面失败："+path)
	return ""
}

// playCacheMp3 极端规格兜底转码：data/playcache/<hash>.mp3。
func playCacheMp3(path string) string {
	exe := findFFmpeg()
	if exe == "" {
		return ""
	}
	out, ok := playCachePath(path, ".mp3")
	if !ok {
		return ""
	}
	if st, err := os.Stat(out); err == nil && st.Size() > 0 {
		touchCache(out)
		return out
	}
	_ = os.MkdirAll(filepath.Dir(out), 0o755)
	tmp := fmt.Sprintf("%s.%s.tmp", out, randHex(4))
	defer func() {
		if _, err := os.Stat(tmp); err == nil {
			_ = os.Remove(tmp)
		}
	}()
	_, err := runWithTimeout(exe, 600*time.Second, "-v", "error", "-y", "-i", path, "-vn",
		"-map", "0:a:0", "-ac", "2", "-ar", "48000", "-b:a", "192k", "-f", "mp3", tmp)
	if err != nil {
		logf("WARN", "试听转码失败："+path+" "+err.Error())
		return ""
	}
	if st, err := os.Stat(tmp); err == nil && st.Size() > 1024 {
		if err := os.Rename(tmp, out); err == nil {
			logf("INFO", "试听转码："+filepath.Base(path)+" -> "+filepath.Base(out))
			playCacheGC()
			return out
		}
	}
	logf("WARN", "试听转码失败（无输出）："+path)
	return ""
}

// m4aFaststart 把文件尾的 moov 移到 mdat 之前（纯 IO 重排，不转码、不改编码）。
// ffmpeg 默认产出的 M4A/MP4 把 moov 放在文件尾；浏览器 <audio preload=metadata>
// 只拉文件头，读不到 moov 就拿不到时长，进度条显示 0/0 且无法播放。
// moov 前移后 mdat 整体后移 moov 的长度，必须同步修正 stco/co64 绝对偏移。
// 本来就 faststart、或缺 moov/mdat、或结构异常时返回 nil（保持原文件）。
func m4aFaststart(data []byte) []byte {
	tops := m4aParseBoxes(data, 0, len(data))
	var moov, firstMdat *m4aBoxRef
	for i := range tops {
		if tops[i].typ == "moov" && moov == nil {
			moov = &tops[i]
		}
		if tops[i].typ == "mdat" && firstMdat == nil {
			firstMdat = &tops[i]
		}
	}
	if moov == nil || firstMdat == nil || moov.start < firstMdat.start {
		return nil // moov 已在前，或结构不支持
	}
	moovLen := moov.end - moov.start
	newMoov := append([]byte(nil), data[moov.start:moov.end]...)
	patchM4AChunkOffsets(newMoov, 0, len(newMoov), int64(moovLen))
	out := make([]byte, 0, len(data))
	out = append(out, data[:firstMdat.start]...)
	out = append(out, newMoov...)
	out = append(out, data[firstMdat.start:moov.start]...)
	out = append(out, data[moov.end:]...)
	return out
}

// m4aFaststartCache 生成 faststart 副本缓存到 data/playcache/<hash>.fast.m4a。
func m4aFaststartCache(path string) string {
	out, ok := playCachePath(path, ".fast.m4a")
	if !ok {
		return ""
	}
	if st, err := os.Stat(out); err == nil && st.Size() > 1024 {
		touchCache(out)
		return out
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	fast := m4aFaststart(data)
	if fast == nil {
		return ""
	}
	_ = os.MkdirAll(filepath.Dir(out), 0o755)
	tmp := fmt.Sprintf("%s.%s.tmp", out, randHex(4))
	defer func() { _ = os.Remove(tmp) }()
	if err := os.WriteFile(tmp, fast, 0o644); err != nil {
		return ""
	}
	if err := os.Rename(tmp, out); err != nil {
		return ""
	}
	logf("INFO", "试听 faststart 重排："+filepath.Base(path))
	playCacheGC()
	return out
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
	case ".ogg":
		return "audio/ogg"
	case ".wav":
		return "audio/wav"
	case ".ape":
		return "audio/x-ape"
	case ".wma":
		return "audio/x-ms-wma"
	}
	return "application/octet-stream"
}

// safeInside 判断路径是否在允许的音乐目录内（对应 Python app.py 的 _safe_inside）。
// 必须解析符号链接：NAS 音乐目录里常有软链，直接比较字面路径会让
// 「音乐目录内的软链」被误拒，或让「指向目录外的软链」被误放行。
func resolveForCheck(p string) (string, bool) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", false
	}
	// 目标文件可能还不存在（比如准备新建 .lrc）：解析父目录，再拼回文件名。
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(real), true
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return "", false
	}
	return filepath.Clean(filepath.Join(parent, filepath.Base(abs))), true
}

func safeInside(path string, dirs []string) bool {
	if path == "" || len(dirs) == 0 {
		return false
	}
	pa, ok := resolveForCheck(path)
	if !ok {
		return false
	}
	for _, d := range dirs {
		if strings.TrimSpace(d) == "" {
			continue
		}
		da, ok := resolveForCheck(d)
		if !ok {
			continue
		}
		rel, err := filepath.Rel(da, pa)
		if err != nil || filepath.IsAbs(rel) {
			continue
		}
		if rel == "." {
			return true
		}
		if rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

// serveAudio 带 Range 的音频流（对应 Python app.py 的 _audio）。
func serveAudio(w http.ResponseWriter, r *http.Request, rec Obj, path string) {
	playPath, ctype := path, audioCtype(path)
	ext := strings.ToLower(filepath.Ext(path))
	// 坏封面和超规格是两件独立的事：先修封面，再判断修好的文件是否需要转码。
	// 原来是 if / else if，坏封面 + 超规格 FLAC 只会修封面不转码，Chrome 仍播不了。
	if ext == ".flac" && flacBadPicture(path) {
		if fixed := flacFixCache(path); fixed != "" {
			playPath = fixed
		}
	}
	if needsTranscode(probeStream(playPath)) {
		// ALAC / 超规格：转码成 mp3。转码产物本身浏览器可直接播，无需 faststart。
		if cached := playCacheMp3(playPath); cached != "" {
			playPath, ctype = cached, "audio/mpeg"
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
	f, err := os.Open(playPath)
	if err != nil {
		writeErr(w, 404, "音频文件不存在")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		writeErr(w, 404, "音频文件不存在")
		return
	}
	size := st.Size()
	rng := r.Header.Get("Range")
	if strings.Contains(rng, ",") {
		rng = "" // 多段 Range 不支持：按 RFC 忽略 Range 回整段 200
	}
	start, end, partial := int64(0), size-1, false
	if strings.HasPrefix(rng, "bytes=") {
		spec := strings.TrimPrefix(rng, "bytes=")
		a, b, hasDash := strings.Cut(spec, "-")
		if hasDash && (a != "" || b != "") {
			partial = true
			if a != "" {
				if n, err := strconv.ParseInt(strings.TrimSpace(a), 10, 64); err == nil {
					start = n
				}
				if b != "" {
					if n, err := strconv.ParseInt(strings.TrimSpace(b), 10, 64); err == nil && n < size {
						end = n
					}
				}
			} else if n, err := strconv.ParseInt(strings.TrimSpace(b), 10, 64); err == nil {
				start = size - n
				if start < 0 {
					start = 0
				}
			}
			if start > end || start >= size {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
				w.WriteHeader(416)
				return
			}
		}
	}
	length := end - start + 1
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	w.Header().Set("Cache-Control", "private, max-age=600")
	if partial {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
		w.WriteHeader(206)
	} else {
		w.WriteHeader(200)
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return
	}
	left := length
	for left > 0 {
		chunk := int64(256 * 1024)
		if chunk > left {
			chunk = left
		}
		b, err := io.ReadAll(io.LimitReader(f, chunk))
		if len(b) > 0 {
			if _, werr := w.Write(b); werr != nil {
				return
			}
			left -= int64(len(b))
		}
		if err != nil {
			break
		}
	}
}

// playCacheStats 统计试听缓存占用的文件数与字节数，只算 playcache 这一层。
func playCacheStats() (int, int64) {
	dir := filepath.Join(store.DataDir(), "playcache")
	ents, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0
	}
	files := 0
	var size int64
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		if info, err := e.Info(); err == nil {
			files++
			size += info.Size()
		}
	}
	return files, size
}

// clearPlayCache 只清 data/playcache 里的普通文件；不碰音乐库、备份和其它目录。
func clearPlayCache() (int, int64, []string) {
	dir := filepath.Join(store.DataDir(), "playcache")
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0, nil
		}
		return 0, 0, []string{err.Error()}
	}
	files := 0
	var size int64
	failed := []string{}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		p := filepath.Join(dir, e.Name())
		info, err := e.Info()
		if err != nil {
			failed = append(failed, e.Name()+": "+err.Error())
			continue
		}
		if err := os.Remove(p); err != nil {
			failed = append(failed, e.Name()+": "+err.Error())
			continue
		}
		files++
		size += info.Size()
	}
	return files, size, failed
}

func humanBytes(n int64) string {
	if n >= 1<<30 {
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	}
	if n >= 1<<20 {
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	if n >= 1<<10 {
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// playCache 容量上限：默认 500MB，LRU 自动回收至 70%（350MB）以下。
// 这些文件本质是"为了让浏览器能播而生成的临时副本"，不是原始音频；
// 丢了下次试听会按需重新生成，所以可以放心回收。
const (
	playCacheMaxBytes       = 500 * 1024 * 1024 // 500 MB
	playCacheWatermarkBytes = 350 * 1024 * 1024 // 70%，删到这个水位
)

// playCacheGC 清理 data/playcache 中最旧的缓存文件，直到低于水位。
// 只清理 .nopic.flac 和 .mp3（playcache 自己生成的），不碰其他文件。
// 目录不存在或空时直接返回，不报错。
func playCacheGC() (freed int, saved int64) {
	dir := filepath.Join(store.DataDir(), "playcache")
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0
		}
		return 0, 0
	}
	type ent struct {
		path string
		size int64
		mt   time.Time
	}
	var items []ent
	var total int64
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		// 只认 playcache 自己生成的两类文件
		if !(strings.HasSuffix(name, ".nopic.flac") || strings.HasSuffix(name, ".mp3")) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		items = append(items, ent{filepath.Join(dir, name), info.Size(), info.ModTime()})
		total += info.Size()
	}
	if total <= playCacheMaxBytes {
		return 0, 0
	}
	// 按 mtime 从旧到新排序
	sort.Slice(items, func(i, j int) bool { return items[i].mt.Before(items[j].mt) })
	for _, it := range items {
		if total <= playCacheWatermarkBytes {
			break
		}
		if err := os.Remove(it.path); err != nil {
			continue
		}
		total -= it.size
		freed++
		saved += it.size
	}
	if freed > 0 {
		logf("INFO", fmt.Sprintf("试听缓存 LRU 清理：删 %d 个，省 %s；剩余 %s",
			freed, humanBytes(saved), humanBytes(total)))
	}
	return freed, saved
}
