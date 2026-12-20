package httpapi

// 本文件承接 server.go 里原本内联注册的登录/凭据类 handler。
// 抽出后 Handler 只剩路由表，单函数体量与单文件都可控。

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
	"sync"
)

func (s *Server) handleAudio(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("track")
	rec := jobs.TrackByID(id)
	if rec == nil {
		WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
		return
	}
	path := core.Str(rec["path"])
	conf := store.LoadConfig()
	dirs := core.ParseStringList(conf["music_dirs"])
	if !safeInside(path, dirs) {
		WriteErrC(w, 403, "track_path_outside_library", "曲目路径不在音乐目录内", nil)
		return
	}
	// 按当前使用用户的 uid 校验路径权限（官方要求，失败时降级放行）。
	if !aclAllows(r, path) {
		WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
		return
	}
	fi, err := os.Stat(path) // #nosec G703 -- 上面 safeInside(path, music_dirs) 已校验授权音乐目录
	if err != nil && !os.IsPermission(err) {
		// 库里旧路径失效：按文件名在音乐目录内重新定位同名文件，用专辑目录消歧。
		if moved := relocateAudioPath(core.Str(rec["name"]), core.Str(rec["album_dir"]), dirs); moved != "" && moved != path {
			// 自愈后的新路径必须按当前用户复查 ACL：旧路径通过校验不代表
			// 同名文件的新位置也有权限，直接播放会越权访问别的目录。
			if !relocateAllowed(r, moved) {
				WriteErrC(w, 403, "track_access_denied", "当前用户无权访问重新定位后的曲目", nil)
				return
			}
			Logf("INFO", "Playback path self-heal: "+path+" -> "+moved)
			path = moved
			fi, err = os.Stat(path) // #nosec G703 -- moved 来自音乐目录内遍历结果
		}
	}
	if err != nil {
		writeAudioStatError(w, r, path, err)
		return
	}
	if fi.IsDir() {
		WriteErrC(w, 404, "audio_is_directory", "音频文件不存在（库内路径指向目录）："+filepath.Base(path), core.Obj{"name": filepath.Base(path)})
		return
	}
	ServeAudio(w, r, rec, path)
}

// writeAudioStatError 处理试听文件缺失/权限错误。管理员响应保留诊断路径与
// 目录说明便于排障；只读访客只给通用提示，避免从错误响应反推库内绝对路径。
func writeAudioStatError(w http.ResponseWriter, r *http.Request, path string, err error) {
	diag := diagnoseStatFailure(path)
	denied := os.IsPermission(err) || strings.Contains(diag, "权限")
	if GatewayViewer(r) {
		if denied {
			WriteErrC(w, 403, "audio_read_denied", "应用账号无权读取该音频文件，请联系管理员检查应用目录权限", nil)
		} else {
			WriteErrC(w, 404, "audio_path_stale", "音频文件不存在或库内路径已失效，请重新扫描音乐库以更新路径", nil)
		}
		return
	}
	if denied {
		WriteErrC(w, 403, "audio_read_denied", "应用账号无权读取该音频文件："+diag+"。请在飞牛「设置 → 应用 → 乐库医生 → 访问权限」添加该音乐目录，然后重启应用", core.Obj{"path": path})
	} else {
		WriteErrC(w, 404, "audio_path_stale", "音频文件不存在（库内路径已失效）："+diag+"。若文件仍在音乐目录，请重新扫描一次以更新路径", core.Obj{"path": path})
	}
}

func (s *Server) handleTrackCover(w http.ResponseWriter, r *http.Request) {
	trackID := r.URL.Query().Get("track_id")
	if trackID == "" {
		http.NotFound(w, r)
		return
	}
	albumID, served, denied := serveTrackOwnCover(w, r, trackID)
	if denied {
		return
	}
	if served {
		return
	}
	if albumID == "" {
		http.NotFound(w, r)
		return
	}
	serveAlbumCover(w, r, albumID)
}

// pathInside 判断 p 是否落在 dir 里（任一侧为空、或不是绝对路径，都算不可判定）。
// 走 store.SafeInside 是因为它解析软链后再比：只看字面 Rel 的话，专辑目录里一个
// 指向库外的软链就能把 /etc/shadow 当成「专辑目录里的封面」发出去（r23 P2-05）。
func pathInside(p, dir string) bool {
	if p == "" || dir == "" || !filepath.IsAbs(p) || !filepath.IsAbs(dir) {
		return false
	}
	return store.SafeInside(p, []string{dir})
}

// coverPathAllowed 限制封面源只能是两类位置：内容寻址缓存目录里的文件，
// 或该曲目所在专辑目录下的文件。
//
// aclAllows 校验的是「音频路径 / 专辑目录」，不是「最终要下发的封面路径」：
// 库里 cover_embedded_path 若被历史数据或手改指到库外（比如 /etc/shadow、
// 另一块盘的门户页面），ACL 会照常放行，ServeCover 就会把那个文件当图片发出去。
func coverPathAllowed(p, albumDir string) bool {
	if p == "" {
		return false
	}
	return pathInside(p, media.CoverRoot()) || pathInside(p, albumDir)
}

// serveTrackOwnCover 先用内容寻址封面、再用曲目自己的内嵌封面。
// 返回所属 album_id 与是否已经写出响应（served）或已写 403（denied）。
func serveTrackOwnCover(w http.ResponseWriter, r *http.Request, trackID string) (albumID string, served, denied bool) {
	t := jobs.TrackByID(trackID)
	if t == nil {
		return "", false, false
	}
	albumID = core.Str(t["album_id"])
	trackPath := core.Str(t["path"])
	// 内容寻址封面优先：直接按哈希读缓存，不重建视图、不逐首查目录。
	if h := scan.CoverHashOfTrack(t); h != "" {
		if !aclAllows(r, trackPath) {
			WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
			return albumID, false, true
		}
		if media.ServeCoverHash(w, r, h) {
			return albumID, true, false
		}
		// 缓存文件丢了（GC 竞态/误删/恢复备份缺 data/covers）：不能直接 404，
		// 继续尝试这首曲目自己的 cover_embedded_path，再走专辑封面兜底。
		// 旧库字段不一致时只有 hash 失效、路径仍可用的情形只能在这里兜住。
	}
	if p := core.Str(t["cover_embedded_path"]); p != "" {
		// 官方要求：返回预览内容前按当前使用用户校验路径权限。
		// 列表缩略图走的就是这个接口，漏掉这里等于整条 ACL 被绕过。
		if !aclAllows(r, trackPath) {
			WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
			return albumID, false, true
		}
		// 下发的是 p 而不是 trackPath：还要确认 p 本身在缓存目录或本专辑目录里。
		if coverPathAllowed(p, filepath.Dir(trackPath)) && media.ServeCover(w, r, p) {
			return albumID, true, false
		}
		// 文件在查库之后被删/读不出：继续往下走专辑封面兜底。
	}
	return albumID, false, false
}

// serveAlbumCover 曲目没有自己的封面时回落到所属专辑：目录文件 → 内嵌封面。
// 用 DB 索引而不是 LibraryCache：扫描刚结束、缓存被 Reset 时也能兜底。
func serveAlbumCover(w http.ResponseWriter, r *http.Request, albumID string) {
	dir, single, ok := scan.AlbumCoverLocator(albumID)
	// album_dir 为空说明这条记录本身不完整（正常扫描一定写入专辑目录），
	// 此时既没法扫目录、也没法做 ACL 校验：直接 404，不能拿空路径绕过目录权限。
	if !ok || dir == "" {
		http.NotFound(w, r)
		return
	}
	if !aclAllows(r, dir) {
		WriteErrC(w, 403, "album_access_denied", "当前用户无权访问该专辑", nil)
		return
	}
	// FindCover 只保证「目录里挑到了一个文件」：它在 Windows 上按扩展名匹配，
	// 目录里若有一个指向库外的封面软链，不过 coverPathAllowed 就会把目标发出去。
	if cover := scan.FindCover(dir, !single); cover != "" &&
		coverPathAllowed(cover, dir) && media.ServeCover(w, r, cover) {
		return
	}
	if cover := scan.CoverEmbeddedForAlbumID(albumID); cover != "" &&
		coverPathAllowed(cover, dir) && media.ServeCover(w, r, cover) {
		return
	}
	http.NotFound(w, r)
}

func (s *Server) handleCover(w http.ResponseWriter, r *http.Request) {
	albumID := r.URL.Query().Get("album")
	// 只按 album id 查 tracks 索引取目录，不再为一张封面构建整份曲库视图：
	// 缓存 Reset 后浏览器并发拉几十张封面，以前每个请求都会全量重建一次视图。
	dir, single, ok := scan.AlbumCoverLocator(albumID)
	if !ok {
		http.NotFound(w, r)
		return
	}
	// album_dir 为空属于脏数据：不能拿空串跳过 ACL 去发缓存封面。
	if dir == "" {
		http.NotFound(w, r)
		return
	}
	if !aclAllows(r, dir) {
		WriteErrC(w, 403, "album_access_denied", "当前用户无权访问该专辑", nil)
		return
	}
	if cover := scan.FindCover(dir, !single); cover != "" &&
		coverPathAllowed(cover, dir) && media.ServeCover(w, r, cover) {
		return
	}
	// 目录里没有封面文件，或 FindCover 之后文件刚好被删/读不出：继续走
	// album → cover_hash → 内嵌封面，不能把一次 404 当成最终结果。
	if hash := scan.AlbumCoverHash(albumID); hash != "" {
		if media.ServeCoverHash(w, r, hash) {
			return
		}
	}
	// 老库没有 cover_hash：兜底从音频文件内嵌封面读取并补写缓存。
	if cover := scan.CoverEmbeddedForAlbumID(albumID); cover != "" &&
		coverPathAllowed(cover, dir) && media.ServeCover(w, r, cover) {
		return
	}
	http.NotFound(w, r)
}

func (s *Server) handleCoverGC(w http.ResponseWriter, r *http.Request) {
	if GatewayViewer(r) {
		WriteErrC(w, http.StatusForbidden, "cover_gc_viewer_denied", "只读访客不能清理封面缓存", nil)
		return
	}
	if r.Method != http.MethodPost {
		WriteErrC(w, 405, "method_post_only", "请用 POST", nil)
		return
	}
	if !jobs.ScanJobBusy.CompareAndSwap(false, true) {
		WriteErrC(w, http.StatusConflict, "cover_gc_busy", "扫描、修复或整理任务进行中，请等任务结束后再清理封面缓存", nil)
		return
	}
	defer jobs.ScanJobBusy.Store(false)
	// 曲库损坏时底层 GC 会直接返回 0（宁可不清也不能删空缓存）。必须在接口层
	// 说清楚是「跳过」而不是「没有可清理的文件」，否则用户只会看到清 0 个。
	if store.DBCorrupt() {
		WriteErrC(w, http.StatusConflict, "cover_gc_db_corrupt", "曲库文件损坏，已跳过清理：请先修复曲库或恢复备份，否则无法判断哪些封面仍被引用", nil)
		return
	}
	freed, removed, failed, statFailed := scan.CoverStoreGC(true)
	msg := fmt.Sprintf("已清理 %d 个未引用的封面缓存，释放 %s", removed, humanBytes(freed))
	if failed > 0 {
		msg += fmt.Sprintf("；另有 %d 个删除失败（文件被占用或缓存目录不可写），详见日志", failed)
	}
	if statFailed > 0 {
		msg += fmt.Sprintf("；另有 %d 个文件或目录无法检查（权限或 IO 异常），详见日志", statFailed)
	}
	code := "cover_gc_done"
	if failed > 0 || statFailed > 0 {
		code = "cover_gc_done_warn"
	}
	WriteJSON(w, 200, core.Obj{"ok": true, "removed": removed, "failed": failed,
		"stat_failed": statFailed, "bytes": freed, "message": msg,
		"message_code": code,
		"message_params": core.Obj{"removed": removed, "size": humanBytes(freed),
			"failed": failed, "stat_failed": statFailed}})
}

func (s *Server) handleCoverGCStatus(w http.ResponseWriter, r *http.Request) {
	if GatewayViewer(r) {
		WriteErrC(w, http.StatusForbidden, "viewer_cover_status_denied", "只读访客不能查看缓存维护状态", nil)
		return
	}
	if r.Method != http.MethodGet {
		WriteErrC(w, 405, "method_get_only", "请用 GET", nil)
		return
	}
	// ?wait=1 长轮询：任务结束立即返回（最多挂 20 秒），
	// 前端不用按固定间隔反复问，按钮恢复也从「最多 5 秒」变成「最多 200ms」。
	if r.URL.Query().Get("wait") == "1" {
		deadline := time.Now().Add(coverGCStatusWait)
		for jobs.ScanJobBusy.Load() && time.Now().Before(deadline) {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(coverGCStatusPoll):
			}
		}
	}
	WriteJSON(w, 200, core.Obj{"job_busy": jobs.ScanJobBusy.Load()})
}

func (s *Server) handleCache(w http.ResponseWriter, r *http.Request) {
	files, size := PlayCacheStats()
	nf, nb, lf, lb, coverFileErrs, coverDirErr := media.CoverStoreStats()
	coverErrText := ""
	switch {
	case coverDirErr != nil:
		// 不把原始错误串下发（会带 data/covers 等本地路径），详情只进日志。
		coverErrText = "封面缓存目录不可读，详见服务端日志"
	case coverFileErrs > 0:
		// 目录本身可读，只是个别缓存文件 Info() 失败：不能误报成“目录不可读”。
		coverErrText = "部分缓存文件读取失败，详见服务端日志"
	}
	WriteJSON(w, 200, core.Obj{
		"files": files, "bytes": size, "dir": "playcache",
		"cover_files": nf, "cover_bytes": nb,
		// 旧版嵌入封面 + 专辑目录派生缩略图（均可重建，不是音乐文件）。
		"cover_legacy_files": lf, "cover_legacy_bytes": lb,
		// 目录读不了时计数为 0 不代表空缓存：前端要显示错误并保留清理按钮。
		"cover_readable":      coverDirErr == nil,
		"cover_file_errors":   coverFileErrs,
		"cover_stats_error":   coverErrText,
		"cover_limit_bytes":   scan.CoverCacheLimitBytes(),
		"cover_limit_is_soft": true, // 软上限：只回收无引用旧图，被引用的封面不会删
		// job_busy 与 /api/cover/gc 的互斥标志完全一致：前端据此禁用
		// 「清理封面缓存」按钮，不需要自己维护一份任务类型清单。
		"job_busy": jobs.ScanJobBusy.Load(),
	})
}

func (s *Server) handleCacheClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		WriteErrC(w, 405, "method_post_only", "只支持 POST", nil)
		return
	}
	files, size, skipped, failed := ClearPlayCache()
	msg := fmt.Sprintf("已清理 %d 个试听缓存文件，释放 %s", files, humanBytes(size))
	if skipped > 0 {
		msg += fmt.Sprintf("；跳过 %d 个刚使用中的缓存文件", skipped)
	}
	if len(failed) > 0 {
		msg += fmt.Sprintf("；%d 个文件删除失败", len(failed))
	}
	code := "play_cache_clear_done"
	if len(failed) > 0 {
		code = "play_cache_clear_done_warn"
	}
	WriteJSON(w, 200, core.Obj{"ok": true, "files": files, "bytes": size, "skipped": skipped, "failed": failed, "message": msg,
		"message_code":   code,
		"message_params": core.Obj{"files": files, "size": humanBytes(size), "skipped": skipped, "failed": len(failed)}})
}

// 库内 path 失效时按文件名重新定位同名文件。多份同名（同一首歌在多张专辑）
// 时用库里的 album_dir 消歧，优先选父目录匹配的那个；都不匹配返回空避免播错歌。

// 库内 path 失效时的按文件名重新定位：文件被移动/重命名后，库里的旧 path
// stat 会失败（试听 404）。按文件名（繁简归一）在音乐目录内找唯一同名音频，
// 找到就用它播放，省去用户整库重扫。索引 5 分钟缓存，只在首次 404 时构建。
var audioRelocate struct {
	sync.Mutex
	at     time.Time
	dirKey string
	byName map[string][]string
}

// audioIndexBuild 让并发构建排队，只做一次整库遍历。它不能和 audioRelocate
// 合成一把锁：遍历要走 SMB/NFS 上的整个音乐目录，卡住时若持有 audioRelocate，
// 所有路径失效的试听请求都会一起挂死。
var audioIndexBuild sync.Mutex

// 建/刷新音频文件名索引（5 分钟缓存，只在首次路径失效时才真正遍历）。
// 遍历在锁外进行，只在发布结果时短暂持 audioRelocate。
func ensureAudioIndex(dirs []string) {
	key := strings.Join(dirs, "\x00")
	if audioIndexFresh(key) {
		return
	}
	audioIndexBuild.Lock()
	defer audioIndexBuild.Unlock()
	if audioIndexFresh(key) {
		return // 排在后面的那一路：前一个已经建好了
	}
	idx := buildAudioIndex(dirs)
	audioRelocate.Lock()
	audioRelocate.byName, audioRelocate.dirKey, audioRelocate.at = idx, key, time.Now()
	audioRelocate.Unlock()
}

// audioIndexFresh 判断缓存是否可直接用（按目录键 + 5 分钟有效期）。
func audioIndexFresh(key string) bool {
	audioRelocate.Lock()
	defer audioRelocate.Unlock()
	return audioRelocate.byName != nil && audioRelocate.dirKey == key &&
		time.Since(audioRelocate.at) <= audioRelocateIndexTTL
}

// buildAudioIndex 遍历音乐目录，按「小写繁简归一的文件名」收集音频路径。
func buildAudioIndex(dirs []string) map[string][]string {
	idx := map[string][]string{}
	for _, d := range dirs {
		if strings.TrimSpace(d) == "" {
			continue
		}
		walkRoot, werr := store.ResolveWalkRoot(d)
		if werr != nil {
			continue
		}
		logicalRoot := filepath.Clean(d)
		_ = filepath.Walk(walkRoot, func(p string, info os.FileInfo, walkErr error) error {
			if walkErr != nil || info == nil || info.IsDir() {
				return nil
			}
			// 跳过软链文件：库内软链可能指向配置根之外的文件，把它收进自愈索引后，
			// 旧路径失效时会被 relocate 选中并越过音乐根边界发送。
			if info.Mode()&os.ModeSymlink != 0 {
				return nil
			}
			lp := p
			if walkRoot != logicalRoot && strings.HasPrefix(p, walkRoot+string(os.PathSeparator)) {
				lp = logicalRoot + p[len(walkRoot):]
			}
			ext := strings.ToLower(filepath.Ext(lp))
			// 主名单统一从能力表派生；.aac 只在重命名索引里作为历史格式保留。
			if store.IsAudioExt(ext) || tagio.CapsFor(ext).Read || ext == ".aac" {
				k := strings.ToLower(core.ToSimplified(info.Name()))
				idx[k] = append(idx[k], lp)
			}
			return nil
		})
	}
	return idx
}

// 库内 path 失效时按文件名重新定位同名文件。多份同名（同一首歌在多张专辑）
// 时用库里的 album_dir 消歧，优先选父目录匹配的那个；都不匹配返回空避免播错歌。
func relocateAudioPath(name, albumDir string, dirs []string) string {
	name = strings.ToLower(core.ToSimplified(strings.TrimSpace(name)))
	if name == "" || len(dirs) == 0 {
		return ""
	}
	ensureAudioIndex(dirs)
	audioRelocate.Lock()
	hits := append([]string(nil), audioRelocate.byName[name]...)
	audioRelocate.Unlock()
	if len(hits) == 0 {
		return ""
	}
	if len(hits) == 1 {
		return hits[0]
	}
	return pickRelocated(hits, albumDir)
}

// registerMediaRoutes routes: 音频流、封面、播放缓存与封面 GC。
func (s *Server) registerMediaRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/audio", RequireAuth(s.handleAudio))
	mux.HandleFunc("/api/track/cover", RequireAuth(s.handleTrackCover))
	mux.HandleFunc("/api/cover", RequireAuth(s.handleCover))
	mux.HandleFunc("/api/cache", RequireAuth(s.handleCache))
	// 手动清理封面缓存：删曲库无引用的缓存。专辑目录里的 cover.jpg 原图不碰；
	// 根目录 64 位 hex 是专辑封面的派生缩略图，属于可重建缓存，会被清掉。
	// force 也只保留 2 分钟「刚写入」保护，因此必须持有扫描槽位：否则扫描已落盘、
	// 尚未 replace 的新封面会被当成无引用文件删掉，曲库提交后便指向 404。
	mux.HandleFunc("/api/cover/gc", RequireAuth(s.handleCoverGC))
	// 【兼容 / 排查接口】轻量互斥状态：旧版设置页清理封面缓存时轮询它何时恢复按钮。
	// 新版界面改读 /api/cache 的 job_busy 字段，本接口不再有前端调用方，仅保留兼容旧页面与外部脚本。
	// 单独路径而不是复用 /api/cover/gc：后者在 postOnlyAPIs 清单里，只允许 POST。
	mux.HandleFunc("/api/cover/gc/status", RequireAuth(s.handleCoverGCStatus))
	mux.HandleFunc("/api/cache/clear", RequireAuth(s.handleCacheClear))
}
