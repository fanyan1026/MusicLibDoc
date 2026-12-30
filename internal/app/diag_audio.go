package app

// 诊断类兼容用例：音频试听管线逐段自检（/api/diag/audio）。
// 响应字段随 step 动态变化，刻意保留 map[string]any 兼容形状，不参与导出 API 的 typed map 收口。

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/playback"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/sysids"
)

// DiagAudioProbeView 是诊断结果里的 ffprobe 摘要。
type DiagAudioProbeView struct {
	SampleRate int    `json:"sample_rate"`
	Bits       int    `json:"bits"`
	Channels   int    `json:"channels"`
	Codec      string `json:"codec,omitempty"`
}

// DiagAudioDeps 是音频诊断依赖的窄能力：目录 ACL、探测与 FLAC 修复缓存
// 由请求层/播放单例提供，应用层不持有 HTTP 请求或进程级单例。
type DiagAudioDeps struct {
	ACLAllows func(path string) bool
	Probe     func(path string) playback.ProbeInfo
	FlacFix   func(path string) string
}

// DiagAudio 还原旧兼容入口 /api/diag/audio 的诊断结果。
func (s *DiagService) DiagAudio(id string, deps DiagAudioDeps) map[string]any {
	out := diagAudioBasics(id, s.repo(), deps.ACLAllows)
	if out["step"] == "track_missing" {
		return out
	}
	// 库记录被历史脏数据指到音乐目录外时只说明越界，不再 stat/open/ffprobe 该文件；
	// acl_allows 仍只作展示，权限失败要靠后续 open 结果定位。
	if inside, _ := out["safe_inside"].(bool); !inside {
		out["step"] = "outside_music_dirs"
		out["diagnosis"] = "曲目路径不在已配置的音乐目录内，已跳过文件探测"
		return out
	}
	path := core.Str(out["path"])
	if !diagAudioStat(out, path) {
		return out
	}
	diagAudioProbe(out, path, deps.Probe)
	playPath, ok := diagAudioPlayPath(out, path, deps.FlacFix)
	if !ok {
		return out
	}
	f, err := os.Open(playPath) // #nosec G304 G703 -- 诊断只读，路径来自库记录
	if err != nil {
		out["step"] = "open_failed"
		out["open_path"] = playPath
		out["open_error"] = err.Error()
		return out
	}
	_ = f.Close()
	out["step"] = "ok"
	out["open_path"] = playPath
	return out
}

// diagAudioBasics 汇总曲目路径、目录配置与权限判定；曲目不存在时 step=track_missing。
func diagAudioBasics(id string, repo library.TrackRepository, aclAllows func(string) bool) map[string]any {
	out := map[string]any{"track_id": id}
	rec, ok := repo.GetTrack(id)
	if !ok {
		out["step"] = "track_missing"
		return out
	}
	path := rec.Path
	out["name"] = rec.Name
	out["path"] = path
	out["lrc_path"] = rec.LrcPath
	snap := store.LoadConfigSnapshot()
	dirs := append([]string(nil), snap.MusicDirs...)
	out["music_dirs"] = dirs
	out["safe_inside"] = store.LoadRootPolicy().CheckLoose(path).Allow
	out["acl_allows"] = aclAllows != nil && aclAllows(path)
	return out
}

// diagAudioStat 落 stat 结果与 uid/gid/权限位；失败时写入 diagnosis 并返回 false。
// stat 成功但 open 失败时，最常见根因是「飞牛应用账号」与「文件属主」不是同一个
// Unix 用户：stat 只需要目录 x 权限，open 读内容需要文件 r 权限。
func diagAudioStat(out map[string]any, path string) bool {
	fi, err := os.Stat(path) // #nosec G703 -- path 来自曲库记录，非请求可控
	if err != nil {
		out["step"] = "stat_failed"
		out["stat_error"] = err.Error()
		out["diagnosis"] = diagnoseStatFailure(path)
		return false
	}
	out["stat_ok"] = true
	out["size"] = fi.Size()
	out["is_dir"] = fi.IsDir()
	puid, pgid := sysids.ProcessIDs()
	fuid, fgid := sysids.FileIDs(fi)
	out["process_uid"] = puid
	out["process_gid"] = pgid
	out["file_uid"] = fuid
	out["file_gid"] = fgid
	out["file_mode"] = fi.Mode().String()
	return true
}

// diagAudioProbe 补 ffprobe 结果、是否需要转码、以及 FLAC 坏封面判定。
func diagAudioProbe(out map[string]any, path string, probe func(string) playback.ProbeInfo) {
	out["ext"] = strings.ToLower(filepath.Ext(path))
	var info playback.ProbeInfo
	if probe != nil {
		info = probe(path)
	}
	out["probe"] = DiagAudioProbeView{
		SampleRate: info.SampleRate, Bits: info.Bits, Channels: info.Channels, Codec: info.Codec,
	}
	out["needs_transcode"] = playback.NeedsTranscode(info)
	if isFlacBadPicture(path) {
		out["flac_bad_picture"] = true
	}
}

// diagAudioPlayPath 选择实际播放路径：FLAC 封面损坏时改用修复缓存。
func diagAudioPlayPath(out map[string]any, path string, flacFix func(string) string) (string, bool) {
	if !isFlac(path) || !playback.BadPicture(path) {
		return path, true
	}
	fixed := ""
	if flacFix != nil {
		fixed = flacFix(path)
	}
	if fixed != "" {
		out["flac_fix_cache"] = fixed
		return fixed, true
	}
	out["step"] = "flac_fix_failed"
	return "", false
}

func isFlac(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".flac")
}

func isFlacBadPicture(path string) bool {
	return isFlac(path) && playback.BadPicture(path)
}

// DiagnoseStatFailure 在 os.Stat(文件) 失败时区分两种原因：
//   - 文件真的不在（父目录可列、但无此文件）
//   - 应用账号对路径上某层目录无权限（Unix 下父目录无 x 权限时，stat 子进程
//     会返回 ENOENT 伪装成"不存在"，os.IsPermission 为 false，容易被误判为 404）
//
// 做法：从父目录向上找第一个 stat 成功的目录，尝试 os.Open + Readdirnames(1)。
// 列得出 → 目录可读，文件确实不存在；列不出（EACCES）→ 权限问题。
func (s *DiagService) DiagnoseStatFailure(path string) string { return diagnoseStatFailure(path) }

func diagnoseStatFailure(path string) string {
	dir := filepath.Dir(path)
	for i := 0; i < 32; i++ {
		st, err := os.Stat(dir) // #nosec G703 -- dir 来自曲库索引记录的父目录，非请求可控
		if err == nil && st.IsDir() {
			f, err := os.Open(dir) // #nosec G304 G703 -- 只读探测库内路径的父目录权限，非请求可控
			if err != nil {
				return "应用账号对该目录无读取权限：" + dir
			}
			_, err = f.Readdirnames(1)
			_ = f.Close()
			if err != nil && err != io.EOF {
				return "应用账号对该目录无读取权限：" + dir
			}
			// 父目录可读但仍 stat 不到目标文件 → 文件确实不存在
			return "文件在磁盘上不存在：" + filepath.Base(path) + "（所在目录可正常读取）"
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "路径的上级目录都无法访问，极可能是权限问题：" + path
}
