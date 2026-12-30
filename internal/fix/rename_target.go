package fix

// 音频改名目标：只按音频标签/记录元数据计算文件名，不写盘、不改曲目。
// 归属修复规划，避免扫描流程为修复侧的单向调用暴露跨包辅助。

import (
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/naming"
)

// trackTagText 优先取音频标签原值（类型化 tag_* 字段）；记录里保存过标签探测值
// 时，即使标签为空也不再回落到文件名/目录推导出来的显示值。
func trackTagText(track model.Track, rawKey, legacyKey string) string {
	switch rawKey {
	case "tag_title":
		if track.HasTagTitle() {
			return strings.TrimSpace(track.TagTitle)
		}
	case "tag_track":
		if track.HasTagTrack() {
			return strings.TrimSpace(track.TagTrack)
		}
	case "tag_artist":
		if track.HasTagArtist() {
			return strings.TrimSpace(track.TagArtist)
		}
	}
	switch legacyKey {
	case "title":
		return strings.TrimSpace(track.Title)
	case "track_no":
		return strings.TrimSpace(track.TrackNo)
	case "artist":
		return strings.TrimSpace(track.Artist)
	}
	return ""
}

// AudioRenameTarget 按音频元数据生成目标文件名：
// 音轨号 - 歌名 - 歌手，缺少音轨号时退化为 歌名 - 歌手。
func AudioRenameTarget(track model.Track) string {
	path := track.Path
	if path == "" {
		return ""
	}
	title := trackTagText(track, "tag_title", "title")
	if title == "" {
		return ""
	}
	parts := []string{}
	if trackNo := naming.NormTrackNo(trackTagText(track, "tag_track", "track_no")); trackNo != "" {
		parts = append(parts, trackNo)
	}
	parts = append(parts, title)
	if artist := trackTagText(track, "tag_artist", "artist"); artist != "" {
		parts = append(parts, artist)
	}
	ext := filepath.Ext(path)
	base := core.SafeFilename(strings.Join(parts, " - "))
	// NAS 上常见的 ext4/Btrfs 文件名上限是 255 字节；元数据里的歌名/歌手
	// 可能很长，先按 UTF-8 安全截断，避免 rename 直接 ENAMETOOLONG。
	if max := 255 - len(ext); max > 0 && len([]byte(base)) > max {
		runes := []rune(base)
		for len(runes) > 0 && len([]byte(string(runes))) > max {
			runes = runes[:len(runes)-1]
		}
		base = string(runes)
	}
	return base + ext
}
