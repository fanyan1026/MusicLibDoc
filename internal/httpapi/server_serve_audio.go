package httpapi

// 试听管线：探测音频参数、判定是否需要转码、修 FLAC 坏封面、M4A faststart 重排，
// 最后按 Range 把缓存文件发出去。缓存文件本身的命名/记账/GC 在 playcache.go。
// app.py 的 _audio / _flac_fix_cache / _play_cache）。
//
// 有些 FLAC 的封面图元数据是坏的（PICTURE 块的 MIME/图像头不规范），Chrome 解析
// metadata 就失败，整首报 DEMUXER_ERROR_COULD_NOT_OPEN。这类文件先做一次「去 PICTURE
// 块」的无损拷贝缓存再发；只有真正超规格（>192k / >24bit / 多声道）才退回 mp3 转码。

import (
	"net/http"
	"os"
	"path/filepath"

	"github.com/fanyan1026/MusicLibDoc/internal/avio"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/playback"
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

// audioProber 是试听/诊断共用的规格探测单例：缓存必须和实际播放走同一实例，
// 否则测试重置缓存后，另一份 Prober 仍会拿到旧结果。
var audioProber = playback.NewProber(findFFprobe)

// playCache 是试听预处理的进程级缓存：数据目录、ffmpeg 解析和日志都在运行时注入，
// 避免在包初始化阶段抓住日志实现。
var playCache = playback.NewCache(
	func() string { return store.DataDir() },
	findFFmpeg,
	playbackLogf,
)

func playbackLogf(level, msg string) { store.Logf(level, msg) }

// PlayCacheGC 清理试听缓存中的旧文件；启动后台 GC 调用。
func PlayCacheGC() (int, int64) { return playCache.GC() }

// PlayCacheGCKeep 清理试听缓存但保留指定路径；端到端测试与维护动作使用。
func PlayCacheGCKeep(keep string) (int, int64) { return playCache.GCKeep(keep) }

// ServeAudio 提供带 Range 的音频流。
func ServeAudio(w http.ResponseWriter, r *http.Request, path string) {
	prepared := playback.PrepareContext(r.Context(), path, playback.PrepareDeps{
		BadPicture:     playback.BadPicture,
		FlacFixCtx:     playCache.FlacFixContext,
		ProbeCtx:       audioProber.ProbeIdentityContext,
		NeedsTranscode: playback.NeedsTranscode,
		Mp3FromCtx:     playCache.Mp3FromContext,
		M4ACtx:         playCache.M4AFaststartContext,
	})
	if r.Context().Err() != nil {
		// 客户端断开/切歌取消了试听准备：不再写响应，也避免占着转码槽位回写错误。
		return
	}
	switch prepared.ErrorCode {
	case "play_probe_unavailable":
		WriteErrC(w, http.StatusServiceUnavailable, prepared.ErrorCode, "试听参数探测超时，请稍后重试", nil)
		return
	case "play_request_canceled":
		WriteErrC(w, http.StatusServiceUnavailable, prepared.ErrorCode, "试听准备已取消，请重试", nil)
		return
	case "play_dsd_ffmpeg_missing":
		WriteErrC(w, 415, prepared.ErrorCode, "DSD 试听需要服务器上的 ffmpeg（且包含 DSD 解码器）；请先在飞牛应用中心安装/修复 ffmpeg，或把该曲目转成 FLAC 后再试听", nil)
		return
	case "play_wma_ffmpeg_missing":
		WriteErrC(w, 415, prepared.ErrorCode, "WMA 试听需要服务器上的 ffmpeg（用于转码）；请先在飞牛应用中心安装/修复 ffmpeg，或把该曲目转成 FLAC/MP3 后再试听", nil)
		return
	case "play_transcode_failed":
		WriteErrC(w, 415, prepared.ErrorCode, "该曲目需要 ffmpeg 转码成 MP3 才能试听（ALAC 或超出浏览器支持的规格），但服务器转码失败或未安装 ffmpeg；请安装/修复 ffmpeg，或把该曲目转成普通 FLAC/MP3 后再试听", nil)
		return
	}
	playPath, ctype := prepared.Path, prepared.Ctype
	// 先打开再写响应头：以前先 WriteHeader 再 os.Open，文件打不开时会返回
	// 一个声称有 Content-Length 的空响应，播放器只能看到“加载失败”。
	f, err := os.Open(playPath) // #nosec G304 G703 -- playPath 为目标音频或应用私有试听缓存，目标入口已校验音乐目录
	if err != nil {
		if os.IsPermission(err) {
			// 飞牛 2.3.06 起应用按 run-as=package 以 musiclibdoc 账号运行，
			// 当前用户 ACL 通过也不代表应用账号能读文件内容。这里必须区分，
			// 否则前端只会显示误导性的「音频文件不存在」。
			WriteErrC(w, http.StatusForbidden, "audio_permission_denied", "应用账号无权读取该音频文件（permission denied）："+filepath.Base(playPath)+"。请在飞牛「设置 → 应用 → 乐库医生 → 访问权限」添加该音乐目录，或修正文件/目录读取权限后重启应用", model.NoteParams{"name": filepath.Base(playPath)})
		} else {
			WriteErrC(w, http.StatusNotFound, "audio_not_found", "音频文件不存在："+filepath.Base(playPath), model.NoteParams{"name": filepath.Base(playPath)})
		}
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		if err != nil && os.IsPermission(err) {
			WriteErrC(w, http.StatusForbidden, "audio_stat_denied", "应用账号无权读取该音频文件状态（permission denied）："+filepath.Base(playPath), model.NoteParams{"name": filepath.Base(playPath)})
		} else {
			WriteErrC(w, http.StatusNotFound, "audio_not_found", "音频文件不存在："+filepath.Base(playPath), model.NoteParams{"name": filepath.Base(playPath)})
		}
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "private, max-age=600")
	http.ServeContent(w, r, filepath.Base(playPath), st.ModTime(), f)
}
