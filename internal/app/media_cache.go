package app

// 试听/封面缓存统计与试听缓存清空用例。

import (
	"fmt"

	"github.com/fanyan1026/MusicLibDoc/internal/coverlib"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/playback"
)

// MediaCacheResponse 是缓存统计响应，字段与旧 JSON 协议一致。
type MediaCacheResponse struct {
	Files            int    `json:"files"`
	Bytes            int64  `json:"bytes"`
	Dir              string `json:"dir"`
	CoverFiles       int    `json:"cover_files"`
	CoverBytes       int64  `json:"cover_bytes"`
	CoverLegacyFiles int    `json:"cover_legacy_files"`
	CoverLegacyBytes int64  `json:"cover_legacy_bytes"`
	CoverReadable    bool   `json:"cover_readable"`
	CoverFileErrors  int    `json:"cover_file_errors"`
	CoverStatsError  string `json:"cover_stats_error"`
	CoverLimitBytes  int64  `json:"cover_limit_bytes"`
	CoverLimitIsSoft bool   `json:"cover_limit_is_soft"`
	JobBusy          bool   `json:"job_busy"`
}

// CacheClearResponse 是试听缓存清空响应，字段与旧 JSON 协议一致。
type CacheClearResponse struct {
	OK            bool             `json:"ok"`
	Files         int              `json:"files"`
	Bytes         int64            `json:"bytes"`
	Skipped       int              `json:"skipped"`
	Failed        []string         `json:"failed"`
	Message       string           `json:"message"`
	MessageCode   string           `json:"message_code"`
	MessageParams model.NoteParams `json:"message_params"`
}

// MediaCacheDeps 是缓存维护用例所需的运行期依赖。
type MediaCacheDeps struct {
	PlayCache *playback.Cache
	SlotHeld  func() bool
}

// MediaCache 汇总试听缓存与封面缓存占用、可读性和互斥状态。
func (s *MediaService) MediaCache(deps MediaCacheDeps) MediaCacheResponse {
	var files int
	var size int64
	if deps.PlayCache != nil {
		files, size = deps.PlayCache.Stats()
	}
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
	busy := false
	if deps.SlotHeld != nil {
		busy = deps.SlotHeld()
	}
	return MediaCacheResponse{
		Files: files, Bytes: size, Dir: "playcache",
		CoverFiles: nf, CoverBytes: nb,
		// 旧版嵌入封面 + 专辑目录派生缩略图（均可重建，不是音乐文件）。
		CoverLegacyFiles: lf, CoverLegacyBytes: lb,
		// 目录读不了时计数为 0 不代表空缓存：前端要显示错误并保留清理按钮。
		CoverReadable:    coverDirErr == nil,
		CoverFileErrors:  coverFileErrs,
		CoverStatsError:  coverErrText,
		CoverLimitBytes:  coverlib.CacheLimitBytes(),
		CoverLimitIsSoft: true, // 软上限：只回收无引用旧图，被引用的封面不会删
		// job_busy 与 /api/cover/gc 的互斥标志完全一致：前端据此禁用
		// 「清理封面缓存」按钮，不需要自己维护一份任务类型清单。
		JobBusy: busy,
	}
}

// ClearPlayCache 清空试听预处理缓存并生成用户可读结果文案。
func (s *MediaService) ClearPlayCache(deps MediaCacheDeps) CacheClearResponse {
	var files, skipped int
	var size int64
	var failed []string
	if deps.PlayCache != nil {
		files, size, skipped, failed = deps.PlayCache.Clear()
	}
	msg := fmt.Sprintf("已清理 %d 个试听缓存文件，释放 %s", files, playback.HumanBytes(size))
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
	return CacheClearResponse{OK: true, Files: files, Bytes: size, Skipped: skipped, Failed: failed, Message: msg,
		MessageCode:   code,
		MessageParams: model.NoteParams{"files": files, "size": playback.HumanBytes(size), "skipped": skipped, "failed": len(failed)}}
}
