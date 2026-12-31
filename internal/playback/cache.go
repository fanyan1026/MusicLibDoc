package playback

// 试听缓存：缓存键、构建锁、fsync 发布、fresh 保护和 LRU/GC。
//
// Cache 不读配置、不写 HTTP；数据目录和 ffmpeg 解析由构造方注入。这样 HTTP
// 层只持有全局实例，测试可以为每个用例造独立目录。

import (
	"context"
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

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/avio"
	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
)

const (
	freshTTL          = 2 * time.Minute
	transcodeTimeout  = 10 * time.Minute
	minValidBytes     = 1024
	defaultCacheMaxMB = 500
	cacheMaxMBLimit   = 10240
	cacheMinMB        = 50
	cacheMinWaterMB   = 10
)

type cacheLock struct {
	mu   sync.Mutex
	refs int
}

// Cache 是进程内唯一的试听缓存管理器。dataDir 返回数据根目录（其下 playcache
// 为缓存层），ffmpeg 返回可执行路径，logger 由装配层注入。
type Cache struct {
	dataDir   func() string
	ffmpeg    func() string
	logger    func(level, msg string)
	lockMu    sync.Mutex
	locks     map[string]*cacheLock
	buildSema chan struct{}
	freshMu   sync.Mutex
	fresh     map[string]time.Time
}

func NewCache(dataDir, ffmpeg func() string, logger func(level, msg string)) *Cache {
	if dataDir == nil {
		dataDir = func() string { return "" }
	}
	if ffmpeg == nil {
		ffmpeg = func() string { return "" }
	}
	if logger == nil {
		logger = func(string, string) {}
	}
	return &Cache{
		dataDir: dataDir, ffmpeg: ffmpeg, logger: logger,
		locks: map[string]*cacheLock{}, buildSema: make(chan struct{}, 2),
		fresh: map[string]time.Time{},
	}
}

func (c *Cache) cacheDir() string {
	dir := strings.TrimSpace(c.dataDir())
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "playcache")
}

func (c *Cache) log(level, msg string) {
	if c.logger != nil {
		c.logger(level, msg)
	}
}

// retainLock 取（必要时创建）并增加引用计数。
func (c *Cache) retainLock(key string) *cacheLock {
	c.lockMu.Lock()
	if c.locks == nil {
		c.locks = map[string]*cacheLock{}
	}
	l := c.locks[key]
	if l == nil {
		l = &cacheLock{}
		c.locks[key] = l
	}
	l.refs++
	c.lockMu.Unlock()
	return l
}

func (c *Cache) dropLock(key string, l *cacheLock) {
	c.lockMu.Lock()
	l.refs--
	if l.refs == 0 && c.locks[key] == l {
		delete(c.locks, key)
	}
	c.lockMu.Unlock()
}

// markFresh 登记一个「马上会被 os.Open」的缓存文件，期间 GC 不删它。
func (c *Cache) markFresh(p string) {
	if p == "" {
		return
	}
	now := time.Now()
	c.freshMu.Lock()
	if c.fresh == nil {
		c.fresh = map[string]time.Time{}
	}
	c.fresh[filepath.Clean(p)] = now
	for k, t := range c.fresh {
		if now.Sub(t) > freshTTL {
			delete(c.fresh, k)
		}
	}
	c.freshMu.Unlock()
}

func (c *Cache) recentlyBuilt(p string) bool {
	c.freshMu.Lock()
	defer c.freshMu.Unlock()
	t, ok := c.fresh[filepath.Clean(p)]
	return ok && time.Since(t) <= freshTTL
}

// lockPath 只取单路径互斥锁，不占全局转码信号量；清缓存/GC 不能被转码拖住。
func (c *Cache) lockPath(key string) func() {
	l := c.retainLock(key)
	l.mu.Lock()
	return func() {
		l.mu.Unlock()
		c.dropLock(key, l)
	}
}

// tryLockPath 非阻塞取单路径互斥锁；正在转码/构建的文件立即返回 false，
// 清缓存无需等待该文件转码结束，也不会占用全局转码槽位。
func (c *Cache) tryLockPath(key string) (func(), bool) {
	l := c.retainLock(key)
	if !l.mu.TryLock() {
		c.dropLock(key, l)
		return nil, false
	}
	return func() {
		l.mu.Unlock()
		c.dropLock(key, l)
	}, true
}

// lock 取某个缓存文件的构建锁（先键锁再进全局信号量）。
func (c *Cache) lock(key string) func() {
	unlock, _ := c.lockContext(context.Background(), key)
	return unlock
}

// lockContext 与 lock 相同，但等待键锁与全局转码槽位时都响应 ctx 取消，
// 客户端断开后不会继续排队或白占槽位。
func (c *Cache) lockContext(ctx context.Context, key string) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	l := c.retainLock(key)
	for !l.mu.TryLock() {
		select {
		case <-ctx.Done():
			c.dropLock(key, l)
			return nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	select {
	case c.buildSema <- struct{}{}:
		return func() {
			<-c.buildSema
			l.mu.Unlock()
			c.dropLock(key, l)
		}, nil
	case <-ctx.Done():
		l.mu.Unlock()
		c.dropLock(key, l)
		return nil, ctx.Err()
	}
}

// tryLock 非阻塞取构建锁；GC 用它避免删掉刚 rename、还没 os.Open 的文件。
func (c *Cache) tryLock(key string) (func(), bool) {
	l := c.retainLock(key)
	if !l.mu.TryLock() {
		c.dropLock(key, l)
		return nil, false
	}
	select {
	case c.buildSema <- struct{}{}:
		return func() {
			<-c.buildSema
			l.mu.Unlock()
			c.dropLock(key, l)
		}, true
	default:
		l.mu.Unlock()
		c.dropLock(key, l)
		return nil, false
	}
}

func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0) // #nosec G304 G703 -- path 为本次构建的缓存临时文件
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func (c *Cache) syncDir(dir string) {
	d, err := os.Open(dir) // #nosec G304 G703 -- dir 为 playcache 目录，仅用于目录 fsync
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// publish 是缓存构建的统一提交：先刷临时文件，再 rename，最后同步父目录。
func (c *Cache) publish(tmp, out string) error {
	if err := syncFile(tmp); err != nil {
		return err
	}
	if err := atomicfs.RenameRetry(tmp, out); err != nil { // #nosec G304 G703 -- tmp/out 都在 playcache 下
		return err
	}
	c.syncDir(filepath.Dir(out))
	return nil
}

func touchCache(path string) {
	now := time.Now()
	_ = os.Chtimes(path, now, now)
}

// KeyOf 用源文件身份算缓存键。链式转码时实际转的是去封面产物，但它命中时会被
// touch；键必须锚定源文件，否则每次试听都会 miss。
func (c *Cache) KeyOf(identity string) (string, error) {
	st, err := os.Stat(identity) // #nosec G703 -- identity 为已校验音乐目录后的曲目路径
	if err != nil {
		return "", err
	}
	raw := fmt.Sprintf("%s|%d|%d", identity, st.Size(), st.ModTime().UnixNano())
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])[:20], nil
}

// Path 用 identity 算键、按 ext 取缓存路径；identity 缺省时等于 path。
func (c *Cache) Path(identity, ext string) (string, bool) {
	dir := c.cacheDir()
	if dir == "" {
		return "", false
	}
	key, err := c.KeyOf(identity)
	if err != nil {
		return "", false
	}
	return filepath.Join(dir, key+ext), true
}

// FlacFix 坏封面 FLAC 的无损拷贝缓存：<cache>/<hash>.nopic.flac。
func (c *Cache) FlacFix(path string) string {
	return c.FlacFixContext(context.Background(), path)
}

// FlacFixContext 与 FlacFix 相同，但等待锁与去封面拷贝响应 ctx 取消。
func (c *Cache) FlacFixContext(ctx context.Context, path string) string {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return ""
	}
	out, ok := c.Path(path, ".nopic.flac")
	if !ok {
		return ""
	}
	unlock, err := c.lockContext(ctx, out)
	if err != nil {
		return ""
	}
	defer unlock()
	c.markFresh(out)
	if st, err := os.Stat(out); err == nil && st.Size() > minValidBytes { // #nosec G703 -- out 在 playcache 下
		// 命中不改 mtime：markFresh 已保证 GC 不会立刻删除它；刷新 mtime 会让
		// 依赖文件状态做键的探测缓存失效，导致每次 Range 都重新起 ffprobe。
		return out
	}
	_ = os.MkdirAll(filepath.Dir(out), 0o750) // #nosec G703 -- out 在 playcache 下
	if StripPicturesContext(ctx, path, out, c.syncDir) {
		c.log("INFO", "Playback: fixing cover metadata: "+filepath.Base(path))
		c.GCKeep(out)
		return out
	}
	if ctx.Err() == nil {
		c.log("WARN", "Playback: failed to remove the cover: "+path)
	}
	return ""
}

// Mp3From 极端规格兜底转码：<cache>/<hash>.mp3。
// identity 用来算缓存键（源文件），path 是实际要转码的文件
// （链式场景下是修封面后的 .nopic.flac）。
func (c *Cache) Mp3From(identity, path string) string {
	return c.Mp3FromContext(context.Background(), identity, path)
}

// Mp3FromContext 与 Mp3From 相同，但等待锁/转码进程/临时文件提交都响应 ctx 取消。
func (c *Cache) Mp3FromContext(ctx context.Context, identity, path string) string {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return ""
	}
	exe := strings.TrimSpace(c.ffmpeg())
	if exe == "" {
		return ""
	}
	out, ok := c.Path(identity, ".mp3")
	if !ok {
		return ""
	}
	unlock, err := c.lockContext(ctx, out)
	if err != nil {
		return ""
	}
	defer unlock()
	c.markFresh(out)
	if st, err := os.Stat(out); err == nil && st.Size() > 0 { // #nosec G703 -- out 在 playcache 下
		touchCache(out)
		return out
	}
	_ = os.MkdirAll(filepath.Dir(out), 0o750) // #nosec G703 -- out 在 playcache 下
	tmpFile, err := os.CreateTemp(filepath.Dir(out), filepath.Base(out)+".*.tmp")
	if err != nil {
		return ""
	}
	tmp := tmpFile.Name()
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmp)
		return ""
	}
	defer func() { _ = os.Remove(tmp) }()
	_, err = avio.RunContext(ctx, exe, transcodeTimeout, "-v", "error", "-y", "-i", path, "-vn",
		"-map", "0:a:0", "-ac", "2", "-ar", "48000", "-b:a", "192k", "-f", "mp3", tmp)
	if err != nil {
		if ctx.Err() == nil {
			c.log("WARN", "Playback: transcode failed: "+path+" "+err.Error())
		}
		return ""
	}
	if ctx.Err() != nil {
		return ""
	}
	if st, err := os.Stat(tmp); err == nil && st.Size() > minValidBytes { // #nosec G703 -- tmp 在 playcache 下
		if err := c.publish(tmp, out); err == nil {
			c.log("INFO", "Playback: transcoding: "+filepath.Base(path)+" -> "+filepath.Base(out))
			c.GCKeep(out)
			return out
		} else {
			c.log("WARN", "Playback: cache publish failed: "+tmp+" "+err.Error())
		}
	}
	c.log("WARN", "Playback: transcode failed (no output): "+path)
	return ""
}

// M4AFaststart 生成 faststart 副本缓存：<cache>/<hash>.fast.m4a。
func (c *Cache) M4AFaststart(path string) string {
	return c.M4AFaststartContext(context.Background(), path)
}

// M4AFaststartContext 与 M4AFaststart 相同，但等待锁与流式重排响应 ctx 取消。
func (c *Cache) M4AFaststartContext(ctx context.Context, path string) string {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return ""
	}
	out, ok := c.Path(path, ".fast.m4a")
	if !ok {
		return ""
	}
	unlock, err := c.lockContext(ctx, out)
	if err != nil {
		return ""
	}
	defer unlock()
	c.markFresh(out)
	if st, err := os.Stat(out); err == nil && st.Size() > minValidBytes { // #nosec G703 -- out 在 playcache 下
		touchCache(out)
		return out
	}
	_ = os.MkdirAll(filepath.Dir(out), 0o750) // #nosec G703 -- out 在 playcache 下
	tmpFile, err := os.CreateTemp(filepath.Dir(out), filepath.Base(out)+".*.tmp")
	if err != nil {
		return ""
	}
	tmp := tmpFile.Name()
	defer func() { _ = os.Remove(tmp) }() // #nosec G703 -- tmp 在 playcache 下
	src, err := os.Open(path)             // #nosec G304 G703 -- path 为已校验音乐目录后的音频源文件
	if err != nil {
		_ = tmpFile.Close()
		return ""
	}
	changed, err := StreamM4AFaststartContext(ctx, src, tmpFile)
	_ = src.Close()
	if err != nil || !changed || ctx.Err() != nil {
		_ = tmpFile.Close()
		return ""
	}
	if err := tmpFile.Close(); err != nil {
		return ""
	}
	if err := c.publish(tmp, out); err != nil {
		return ""
	}
	c.log("INFO", "Playback: faststart reorder: "+filepath.Base(path))
	c.GCKeep(out)
	return out
}

// Stats 统计试听缓存占用的文件数与字节数，只算 playcache 这一层。
func (c *Cache) Stats() (int, int64) {
	dir := c.cacheDir()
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

// Clear 只清 playcache 里的普通文件；不碰音乐库、备份和其它目录。
// 正在构建/刚使用中的文件会被跳过并计入 skipped。
func (c *Cache) Clear() (files int, size int64, skipped int, failed []string) {
	dir := c.cacheDir()
	if dir == "" {
		return 0, 0, 0, nil
	}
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
		// 只尝试路径互斥锁，不占全局转码信号量且不等待：正在转码/构建的
		// 文件直接跳过并计入 skipped，避免长转码把清缓存请求阻塞。
		unlock, ok := c.tryLockPath(p)
		if !ok {
			skipped++
			continue
		}
		if c.recentlyBuilt(p) {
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

// Limits 返回缓存上限与 LRU 水位；非法环境变量回退默认/夹到合法区间。
func Limits() (maxBytes, watermarkBytes int64) {
	maxMB := envInt(envkeys.PlayCacheMaxMB, defaultCacheMaxMB, cacheMinMB, cacheMaxMBLimit)
	defaultWatermark := maxMB * 7 / 10
	watermarkMB := envInt(envkeys.PlayCacheWatermarkMB, defaultWatermark, cacheMinWaterMB, maxMB)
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

// HumanBytes 把字节数格式化成日志/接口文案。
func HumanBytes(n int64) string {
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

// GC 清理 playcache 中最旧的缓存文件，直到低于水位。
func (c *Cache) GC() (freed int, saved int64) {
	return c.GCKeep("")
}

// cacheItem 是 GC 的一个删除候选。
type cacheItem struct {
	path string
	size int64
	mt   time.Time
}

// GCKeep 保留刚刚生成、马上要给当前请求使用的文件。
func (c *Cache) GCKeep(keep string) (freed int, saved int64) {
	items, total := c.listCacheEntries()
	maxBytes, watermarkBytes := Limits()
	if total <= maxBytes {
		return 0, 0
	}
	freed, saved, left := c.evictCache(items, total, watermarkBytes, keep)
	if freed > 0 {
		c.log("INFO", fmt.Sprintf("Playback cache LRU cleanup: removed %d, freed %s; remaining %s",
			freed, HumanBytes(saved), HumanBytes(left)))
	}
	return freed, saved
}

func (c *Cache) listCacheEntries() ([]cacheItem, int64) {
	dir := c.cacheDir()
	if dir == "" {
		return nil, 0
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0
	}
	var items []cacheItem
	var total int64
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		info, err := e.Info()
		if err != nil {
			continue
		}
		known := strings.HasSuffix(name, ".nopic.flac") || strings.HasSuffix(name, ".mp3") || strings.HasSuffix(name, ".fast.m4a")
		// 进程被杀残留的转码/重排临时文件也纳入 GC，但只回收超过单次转码上限
		// 的旧文件，避免误删仍在构建中的输出。
		if !known && orphanCacheTemp(name, info.ModTime()) {
			known = true
		}
		if !known {
			continue
		}
		items = append(items, cacheItem{filepath.Join(dir, name), info.Size(), info.ModTime()})
		total += info.Size()
	}
	return items, total
}

// orphanCacheTemp 识别 <hash>.mp3.<rand>.tmp 等构建残留，且只认足够旧的文件。
func orphanCacheTemp(name string, mtime time.Time) bool {
	if !strings.HasSuffix(name, ".tmp") {
		return false
	}
	for _, marker := range []string{".mp3.", ".nopic.flac.", ".fast.m4a."} {
		if strings.Contains(name, marker) {
			return time.Since(mtime) > transcodeTimeout
		}
	}
	return false
}

func (c *Cache) evictCache(items []cacheItem, total, watermarkBytes int64, keep string) (freed int, saved, left int64) {
	sort.Slice(items, func(i, j int) bool { return items[i].mt.Before(items[j].mt) })
	for _, it := range items {
		if total <= watermarkBytes {
			break
		}
		if keep != "" && filepath.Clean(it.path) == filepath.Clean(keep) {
			continue
		}
		// 刚构建/刚命中的缓存：调用方可能还没 os.Open，2 分钟内不作为删除候选。
		if c.recentlyBuilt(it.path) {
			continue
		}
		// 另一个请求可能刚 rename 完、还没 os.Open：拿不到构建锁就跳过这一轮。
		unlock, ok := c.tryLock(it.path)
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
	return freed, saved, total
}
