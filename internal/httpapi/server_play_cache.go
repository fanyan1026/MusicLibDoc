package httpapi

// 试听兜底（等值移植 1.8.38 的 tags.probe_stream/flac_bad_picture/flac_strip_pictures +
// app.py 的 _audio / _flac_fix_cache / _play_cache）。
//
// 有些 FLAC 的封面图元数据是坏的（PICTURE 块的 MIME/图像头不规范），Chrome 解析
// metadata 就失败，整首报 DEMUXER_ERROR_COULD_NOT_OPEN。这类文件先做一次「去 PICTURE
// 块」的无损拷贝缓存再发；只有真正超规格（>192k / >24bit / 多声道）才退回 mp3 转码。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 同一缓存 key 只允许一个构建任务，并且全局最多 2 个 ffmpeg/重排并发：
// 播放器拖动进度条会并发发多个 Range 请求，之前每个请求都 stat 失败后各拉一个
// ffmpeg，CPU/IO 直接被同一个文件打满，同步阻塞的处理还会拖住整个 HTTP 栈。
var (
	playCacheLockMu    sync.Mutex
	playCacheLocks     = map[string]*playCacheLock{}
	playCacheBuildSema = make(chan struct{}, 2)
)

// playCacheLock 带引用计数：同一缓存路径的锁只在该路径仍被等待/持有者
// 引用时存在，归零后从 map 删除，避免长期运行后按听过/构建过的路径
// 无限增长。
type playCacheLock struct {
	mu   sync.Mutex
	refs int
}

// retainPlayCacheLock 取（必要时创建）并增加引用计数。
func retainPlayCacheLock(key string) *playCacheLock {
	playCacheLockMu.Lock()
	l := playCacheLocks[key]
	if l == nil {
		l = &playCacheLock{}
		playCacheLocks[key] = l
	}
	l.refs++
	playCacheLockMu.Unlock()
	return l
}

// dropPlayCacheLock 释放一次引用；锁本身必须已解锁或加锁失败。
func dropPlayCacheLock(key string, l *playCacheLock) {
	playCacheLockMu.Lock()
	l.refs--
	if l.refs == 0 && playCacheLocks[key] == l {
		delete(playCacheLocks, key)
	}
	playCacheLockMu.Unlock()
}

// playCacheFreshTTL 是「刚构建/刚命中」的缓存文件在内存里的保留期。
// 构建函数解锁后、调用方 os.Open 之前没有任何引用，仅靠 PlayCacheGCKeep
// 只能保护发起方自己那一轮 GC；另一个并发请求的 GC 仍可能刚好删掉这个文件，
// 用户就会看到偶发「音频文件不存在」。把最近可用的缓存登记 2 分钟即可跨轮保护。
const playCacheFreshTTL = 2 * time.Minute

// 外部命令等待时间：探测只读文件头，转码要处理整首；两者分开命名，
// 避免以后调一个超时误伤另一条路径。
const (
	playCacheProbeTimeout     = 15 * time.Second
	playCacheTranscodeTimeout = 600 * time.Second
	// 小于这个字节数视为转码/重排没有产出有效音频。
	playCacheMinValidBytes = 1024
)

var (
	playCacheFreshMu sync.Mutex
	playCacheFresh   = map[string]time.Time{}
)

// markPlayCacheFresh 登记一个「马上会被 os.Open」的缓存文件，期间 GC 不删它。
func markPlayCacheFresh(p string) {
	if p == "" {
		return
	}
	now := time.Now()
	playCacheFreshMu.Lock()
	playCacheFresh[filepath.Clean(p)] = now
	// 顺手清过期项，避免 GC 不跑时 map 只增不减。
	for k, t := range playCacheFresh {
		if now.Sub(t) > playCacheFreshTTL {
			delete(playCacheFresh, k)
		}
	}
	playCacheFreshMu.Unlock()
}

func playCacheRecentlyBuilt(p string) bool {
	playCacheFreshMu.Lock()
	defer playCacheFreshMu.Unlock()
	t, ok := playCacheFresh[filepath.Clean(p)]
	return ok && time.Since(t) <= playCacheFreshTTL
}

// lockPlayCachePath 只取单路径互斥锁，不占全局转码信号量；清缓存/GC 这类
// 非构建操作不能因为正在转码而被拖住。
func lockPlayCachePath(key string) func() {
	l := retainPlayCacheLock(key)
	l.mu.Lock()
	return func() {
		l.mu.Unlock()
		dropPlayCacheLock(key, l)
	}
}

// lockPlayCache 取某个缓存文件的构建锁（先键锁再进全局信号量），返回解锁函数。
func lockPlayCache(key string) func() {
	l := retainPlayCacheLock(key)
	l.mu.Lock()
	playCacheBuildSema <- struct{}{}
	return func() {
		<-playCacheBuildSema
		l.mu.Unlock()
		dropPlayCacheLock(key, l)
	}
}

// tryLockPlayCache 非阻塞取构建锁：拿不到（别的请求正在建/正在用）就返回 false。
// GC 用它避免删掉另一个请求刚 rename、还没 os.Open 的缓存文件。
func tryLockPlayCache(key string) (func(), bool) {
	l := retainPlayCacheLock(key)
	if !l.mu.TryLock() {
		dropPlayCacheLock(key, l)
		return nil, false
	}
	select {
	case playCacheBuildSema <- struct{}{}:
		return func() {
			<-playCacheBuildSema
			l.mu.Unlock()
			dropPlayCacheLock(key, l)
		}, true
	default:
		l.mu.Unlock()
		dropPlayCacheLock(key, l)
		return nil, false
	}
}

// touchCache 在缓存命中时刷新 mtime。PlayCacheGC 按 mtime 从旧到新淘汰，
// 命中不刷新就意味着「最常听的旧文件先被删、从没听的新文件反而留下」——
// 与注释宣称的 LRU 相反。这里把命中当成一次访问，写回当前时间（失败静默）。
func touchCache(path string) {
	now := time.Now()
	_ = os.Chtimes(path, now, now)
}

// playCacheKeyOf 用 identity（源文件）的身份算键。链式转码时实际要转的是
// 去封面产物，而它命中时会被 touch（刷新 mtime）；若拿它算键，每次试听都会
// 得到新键、重跑 ffmpeg。所以键必须锚定源文件。
func playCacheKeyOf(identity string) (string, error) {
	st, err := os.Stat(identity) // #nosec G703 -- identity 为 API 层已校验音乐目录后的曲目路径
	if err != nil {
		return "", err
	}
	// 纳秒级 mtime：同一秒内被替换的音频不能复用旧的去封面/转码缓存。
	raw := fmt.Sprintf("%s|%d|%d", identity, st.Size(), st.ModTime().UnixNano())
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])[:20], nil
}

func playCachePath(path, ext string) (string, bool) { return playCachePathFrom(path, path, ext) }

// playCachePathFrom 用 identity 算键、按 ext 取缓存路径；identity 缺省时等于 path。
func playCachePathFrom(identity, path, ext string) (string, bool) {
	key, err := playCacheKeyOf(identity)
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
	unlock := lockPlayCache(out)
	defer unlock()
	// 从这一刻起（构建或命中）到调用方 os.Open 完成，文件必须不被 GC 删除。
	markPlayCacheFresh(out)
	if st, err := os.Stat(out); err == nil && st.Size() > 1024 { // #nosec G703 -- dst/tmp 都在 data/playcache 下，文件名是曲目路径的哈希键，非请求可控
		touchCache(out)
		return out
	}
	_ = os.MkdirAll(filepath.Dir(out), 0o750) // #nosec G703 -- dst/tmp 都在 data/playcache 下，文件名是曲目路径的哈希键，非请求可控
	if flacStripPictures(path, out) {
		Logf("INFO", "Playback: fixing cover metadata: "+filepath.Base(path))
		PlayCacheGCKeep(out)
		return out
	}
	Logf("WARN", "Playback: failed to remove the cover: "+path)
	return ""
}

// playCacheMp3From 极端规格兜底转码：data/playcache/<hash>.mp3。
// playCacheMp3From 的 identity 用来算缓存键（源文件），path 是实际要转码的文件
// （链式场景下是修封面后的 .nopic.flac）。
func playCacheMp3From(identity, path string) string {
	exe := findFFmpeg()
	if exe == "" {
		return ""
	}
	out, ok := playCachePathFrom(identity, path, ".mp3")
	if !ok {
		return ""
	}
	unlock := lockPlayCache(out)
	defer unlock()
	markPlayCacheFresh(out)
	if st, err := os.Stat(out); err == nil && st.Size() > 0 {
		touchCache(out)
		return out
	}
	_ = os.MkdirAll(filepath.Dir(out), 0o750)
	tmpFile, tmpErr := os.CreateTemp(filepath.Dir(out), filepath.Base(out)+".*.tmp")
	if tmpErr != nil {
		return ""
	}
	tmp := tmpFile.Name()
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmp)
		return ""
	}
	defer func() { _ = os.Remove(tmp) }()
	_, err := runWithTimeout(exe, playCacheTranscodeTimeout, "-v", "error", "-y", "-i", path, "-vn",
		"-map", "0:a:0", "-ac", "2", "-ar", "48000", "-b:a", "192k", "-f", "mp3", tmp)
	if err != nil {
		Logf("WARN", "Playback: transcode failed: "+path+" "+err.Error())
		return ""
	}
	if st, err := os.Stat(tmp); err == nil && st.Size() > playCacheMinValidBytes {
		if err := os.Rename(tmp, out); err == nil {
			Logf("INFO", "Playback: transcoding: "+filepath.Base(path)+" -> "+filepath.Base(out))
			PlayCacheGCKeep(out)
			return out
		}
	}
	Logf("WARN", "Playback: transcode failed (no output): "+path)
	return ""
}

// PlayCacheStats 统计试听缓存占用的文件数与字节数，只算 playcache 这一层。
func PlayCacheStats() (int, int64) {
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

// ClearPlayCache 只清 data/playcache 里的普通文件；不碰音乐库、备份和其它目录。
// 正在构建/刚使用中的文件会被跳过并计入 skipped，由调用方明确告知用户。
func ClearPlayCache() (files int, size int64, skipped int, failed []string) {
	dir := filepath.Join(store.DataDir(), "playcache")
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0, 0, nil
		}
		return 0, 0, 0, []string{err.Error()}
	}
	failed = []string{}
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
		// 只取路径互斥锁，不占全局转码信号量；避免两个长转码把清缓存请求
		// 阻塞到转码结束。拿到锁后再确认它不是“刚构建/刚命中”的活跃文件。
		unlock := lockPlayCachePath(p)
		if playCacheRecentlyBuilt(p) {
			skipped++
		} else if err := os.Remove(p); err != nil {
			failed = append(failed, e.Name()+": "+err.Error())
		} else {
			files++
			size += info.Size()
		}
		unlock()
	}
	return files, size, skipped, failed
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

// 试听缓存容量上限：默认 500MB，LRU 自动回收至 70%（350MB）以下。
// 这些文件本质是"为了让浏览器能播而生成的临时副本"，不是原始音频；
// 丢了下次试听会按需重新生成，所以可以放心回收。
// NAS 存储差异较大，允许通过环境变量调整，非法值回退默认。
const (
	defaultPlayCacheMaxMB   = 500
	playCacheMaxMBLimit     = 10240 // 10 GB
	playCacheMinMB          = 50
	playCacheMinWatermarkMB = 10
)

func playCacheLimits() (maxBytes, watermarkBytes int64) {
	maxMB := envInt(envkeys.PlayCacheMaxMB, defaultPlayCacheMaxMB, playCacheMinMB, playCacheMaxMBLimit)
	defaultWatermark := maxMB * 7 / 10
	watermarkMB := envInt(envkeys.PlayCacheWatermarkMB, defaultWatermark, playCacheMinWatermarkMB, maxMB)
	if watermarkMB >= maxMB {
		watermarkMB = maxMB * 7 / 10
	}
	return int64(maxMB) * 1024 * 1024, int64(watermarkMB) * 1024 * 1024
}

func envInt(key string, def, min, max int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	if n < min {
		return min
	}
	if n > max {
		return max
	}
	return n
}

// PlayCacheGC 清理 data/playcache 中最旧的缓存文件，直到低于水位。
// 只清理 playcache 自己生成的三类文件，不碰其他文件。
func PlayCacheGC() (freed int, saved int64) {
	return PlayCacheGCKeep("")
}

// PlayCacheGCKeep 保留刚刚生成、马上要给当前请求使用的文件。
func PlayCacheGCKeep(keep string) (freed int, saved int64) {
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
		if !(strings.HasSuffix(name, ".nopic.flac") || strings.HasSuffix(name, ".mp3") || strings.HasSuffix(name, ".fast.m4a")) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		items = append(items, ent{filepath.Join(dir, name), info.Size(), info.ModTime()})
		total += info.Size()
	}
	maxBytes, watermarkBytes := playCacheLimits()
	if total <= maxBytes {
		return 0, 0
	}
	// 按 mtime 从旧到新排序
	sort.Slice(items, func(i, j int) bool { return items[i].mt.Before(items[j].mt) })
	for _, it := range items {
		if total <= watermarkBytes {
			break
		}
		if keep != "" && filepath.Clean(it.path) == filepath.Clean(keep) {
			continue
		}
		// 刚构建/刚命中的缓存：调用方可能还没 os.Open，2 分钟内一律不作为
		// 删除候选。keep 只覆盖发起方自己的那一轮 GC，这个登记才能跨轮生效。
		if playCacheRecentlyBuilt(it.path) {
			continue
		}
		// 只保护发起方自己的 keep 不够：另一个请求可能刚 rename 完、还没
		// os.Open。拿不到构建锁就跳过这一轮，别制造偶发 404。
		unlock, ok := tryLockPlayCache(it.path)
		if !ok {
			continue
		}
		err := os.Remove(it.path)
		unlock()
		if err != nil {
			continue
		}
		total -= it.size
		freed++
		saved += it.size
	}
	if freed > 0 {
		Logf("INFO", fmt.Sprintf("Playback cache LRU cleanup: removed %d, freed %s; remaining %s",
			freed, humanBytes(saved), humanBytes(total)))
	}
	return freed, saved
}
