// Package scan 实现曲库扫描、元数据检查与封面缓存。
package scan

// 封面缓存的引用与容量回收。
//
// 内嵌封面按内容哈希命名（media.CoverStore*），同一张图全库只存一份。
// 引用以曲库里的 cover_hash 为准（album 内每首曲目指向同一哈希即等于专辑引用）；
// 旧库只有 cover_embedded_path 时从内容寻址文件名反推。
//
// GC 只在「启动延迟 / 超限 / 手动」时执行，删除无引用且最久未访问的图，
// 不会在整理完立即清空缓存。

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// CoverHashOfPath 从内容寻址路径（<hash>.jpg / <hash>_w500.jpg）反推哈希；
// 旧版 embedded-<64hex>.jpg 命名返回空串。
func CoverHashOfPath(p string) string {
	if p == "" {
		return ""
	}
	stem := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	// 缩略图 <hash>_w500.jpg 的 stem 不是合法哈希，先按 media 的命名规则去掉后缀。
	stem = strings.TrimSuffix(stem, media.CoverThumbSuffix)
	if media.IsCoverHash(stem) {
		return stem
	}
	return ""
}

// CoverHashOfTrack 取曲目记录里的封面哈希，兼容只有 cover_embedded_path 的旧库。
func CoverHashOfTrack(t map[string]any) string {
	if h := core.Str(t["cover_hash"]); media.IsCoverHash(h) {
		return h
	}
	return CoverHashOfPath(core.Str(t["cover_embedded_path"]))
}

// coverHashOfModelTrack 直接读类型化曲目的 Extra，避免为拿一个哈希把整条
// 曲目 Obj() 复制成 map；十万首建封面索引时这能让 GC 压力小一个量级。
func coverHashOfModelTrack(t model.Track) string {
	if h := core.Str(t.Extra["cover_hash"]); media.IsCoverHash(h) {
		return h
	}
	return CoverHashOfPath(core.Str(t.Extra["cover_embedded_path"]))
}

var (
	albumHashMu  sync.Mutex
	albumHashIdx map[string]string
	albumHashVer uint64
)

// coverIndexDBRead 供并发测试阻塞并统计索引重建；生产环境就是 store.DbRead。
var coverIndexDBRead = store.DbRead

// AlbumCoverHash 按 album_id 返回内嵌封面哈希，不构建整份曲库视图。
// 索引按 DataVersion 缓存：曲库没变时只查一次全表。互斥锁同时覆盖重建，
// 缓存失效后的并发请求只会有一个全表扫描，其余请求直接复用首个结果。
func AlbumCoverHash(albumID string) string {
	if albumID == "" {
		return ""
	}
	albumHashMu.Lock()
	defer albumHashMu.Unlock()
	ver := store.DataVersion()
	if albumHashIdx != nil && albumHashVer == ver {
		return albumHashIdx[albumID]
	}
	idx := map[string]string{}
	// 同一专辑里可能有多首带不同内嵌图（合辑、只手工换过其中一首、部分歌
	// 没图）。map 遍历顺序随机，取「先遇到的那首」会让封面在两次重建之间
	// 换图；这里固定取曲目键最小且带哈希的那首，保证每次结果一致。
	chosenKey := map[string]string{}
	coverIndexDBRead(func(lib *model.Library) {
		for key, tr := range lib.Tracks {
			aid := tr.AlbumID
			if aid == "" {
				continue
			}
			h := coverHashOfModelTrack(tr)
			if h == "" {
				continue
			}
			if prev, has := chosenKey[aid]; has && prev < key {
				continue
			}
			chosenKey[aid] = key
			idx[aid] = h
		}
	})
	// 构建期间曲库又发生变化时，本次快照仍可服务当前请求，但不能冒充
	// 最新版本长期留在缓存里；下一次访问会基于新版本重新构建。
	if store.DataVersion() == ver {
		albumHashIdx = idx
		albumHashVer = ver
	}
	return idx[albumID]
}

// CoverStoreRefs 返回曲库里仍在使用的封面引用。
// refs = 内容寻址哈希集合（cover_hash / 新 cover_embedded_path 反推）
// legacyRefs = 旧版 embedded-*.jpg 文件名集合（从旧 cover_embedded_path 提取 basename）
// 同时兼容新旧命名：新命名 hash/jpg 放 refs，旧命名 embedded-xxx.jpg 文件名放 legacyRefs。
func CoverStoreRefs() (refs map[string]bool, legacyRefs map[string]bool) {
	refs = map[string]bool{}
	legacyRefs = map[string]bool{}
	store.DbRead(func(lib *model.Library) {
		for _, tr := range lib.Tracks {
			if h := coverHashOfModelTrack(tr); h != "" {
				refs[h] = true
			}
			// 旧版曲库可能只存 cover_embedded_path，文件名是 embedded-<64hex>.jpg
			if p := core.Str(tr.Extra["cover_embedded_path"]); p != "" {
				base := filepath.Base(p)
				if strings.HasPrefix(base, "embedded-") {
					legacyRefs[base] = true
				}
			}
		}
	})
	return refs, legacyRefs
}

// CoverCacheLimitBytes 读配置 cover_cache_max_mb，默认 2 GiB。
func CoverCacheLimitBytes() int64 {
	mb := store.LoadConfigSnapshot().CoverCacheMaxMB
	if mb <= 0 {
		mb = int(media.DefaultCoverCacheBytes >> 20)
	}
	return int64(mb) << 20
}

// CoverStoreGC 清理无引用封面。
// force=true 时忽略容量上限、只保留 2 分钟「刚写入」保护，清掉所有无引用旧图。
// force=false 时只在容量超限后按访问时间回收（自动定时用）。
// DBCorrupt 时一律跳过——宁可不清，也不能把还没建立引用的缓存删空。
// abort 可选：每个删除动作前询问，返回 true 立即收手（自动 GC 用它给任务让路）。
func CoverStoreGC(force bool, abort ...func() bool) (freed int64, removed, failed, statFailed int) {
	if store.DBCorrupt() {
		return 0, 0, 0, 0
	}
	refs, legacyRefs := CoverStoreRefs()
	limit := CoverCacheLimitBytes()
	if force {
		// 手动清理：传 0 让底层忽略容量门槛，只保留 2 分钟刚写入保护，
		// refs/legacyRefs 为空时仍能清掉所有无引用文件（空曲库或没内嵌封面时）。
		limit = 0
	}
	freed, removed, failed, statFailed = media.CoverStoreGC(refs, legacyRefs, limit, abort...)
	if removed > 0 {
		CoverExistsClear()
	}
	return freed, removed, failed, statFailed
}

var (
	coverGCMu      sync.Mutex
	coverGCLast    time.Time
	coverGCRunning bool
)

// coverGCInterval 是自动封面缓存清理的最小间隔，避免每次扫描都统计。
const coverGCInterval = 10 * time.Minute

// MaybeCoverStoreGC 按需清理；10 分钟内最多执行一次，避免每次扫描都统计。
// 自动模式有两个触发来源，日志不假定一定是「超限」：
//  1. obj/ 总量超过 cover_cache_max_mb；
//  2. 根目录里存在曲库无引用的旧版 embedded-*.jpg（容量再小也会清）。
//
// 32/64 位旧缩略图只在手动 force 时清，因此这里不会涉及。
// abort 可选：任务已开始时直接放弃本轮，不占任务槽位、也不和落盘抢删。
func MaybeCoverStoreGC(abort ...func() bool) {
	if len(abort) > 0 && abort[0] != nil && abort[0]() {
		return
	}
	coverGCMu.Lock()
	if coverGCRunning || time.Since(coverGCLast) < coverGCInterval {
		coverGCMu.Unlock()
		return
	}
	coverGCRunning = true
	coverGCMu.Unlock()
	defer func() {
		coverGCMu.Lock()
		coverGCRunning = false
		coverGCMu.Unlock()
	}()

	// 包装 abort：记录本轮是否被扫描打断。被打断时不推进节流，否则扫描
	// 完成后的那次 MaybeCoverStoreGC 会被 10 分钟节流挡住，缓存一直超限
	// 到下次扫描或手动清理（启动后的自动 GC 若恰好在扫描开始时 abort，
	// 原来会先把 coverGCLast 推到现在，把后续调用全部挡掉）。
	var aborted bool
	var gcArgs []func() bool
	if len(abort) > 0 && abort[0] != nil {
		f := abort[0]
		gcArgs = []func() bool{func() bool {
			if f() {
				aborted = true
				return true
			}
			return false
		}}
	}
	freed, removed, _, _ := CoverStoreGC(false, gcArgs...)
	if !aborted {
		coverGCMu.Lock()
		coverGCLast = time.Now()
		coverGCMu.Unlock()
	}
	if removed > 0 {
		store.Logf("INFO", fmt.Sprintf("Cover cache auto-GC: removed %d unreferenced old images, freed %s",
			removed, strconv.FormatInt(freed>>20, 10)+" MiB"))
	}
}
