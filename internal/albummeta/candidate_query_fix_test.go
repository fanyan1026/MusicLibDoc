package albummeta

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 单曲智能匹配：库里 artist/album 是扫描时用多层目录名兜底留下的值，
// 文件真实标签才对。搜索必须用真实标签，否则 S.H.E 的《触电》会被搜成
// 别人的同名歌；用户手动改过的词仍优先。
func TestCandidatesProbeUsesFileTags(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "01 - 触电.mp3")
	// 最小可写音频：用 MP3 帧头占位，标签由 WriteAudioTags 写入。
	raw := make([]byte, 1024)
	copy(raw, []byte{0xFF, 0xFB, 0x90, 0x64})
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := media.WriteAudioTagsWithCover(path, map[string]string{
		"title": "触电", "artist": "S.H.E", "album": "Forever 新歌+精选",
	}, nil, nil, false); err != nil {
		t.Fatalf("写标签失败: %v", err)
	}

	// 让 RealAudio 能读：上面写入后确认标签确实落盘。
	a, err := media.ReadAudio(path)
	if err != nil || a.Artist != "S.H.E" {
		t.Fatalf("准备测试文件失败: artist=%q err=%v", a.Artist, err)
	}

	oldTrackByID := TrackByID
	defer func() { TrackByID = oldTrackByID }()
	TrackByID = func(id string) (model.Track, bool) {
		return model.TrackFromObj(map[string]any{
			"id": id, "path": path,
			// 库里是被目录名污染的旧值
			"title": "触电", "artist": "2006 - Forever 新歌+精选 2CD", "album": "S.H.E_Forever 新歌+精选",
		}), true
	}

	// 不传显式搜索词：probe 应被文件真实标签纠正。
	got := probeForCandidates(CandidateQuery{TrackID: "x"})
	if core.Str(got["artist"]) != "S.H.E" {
		t.Fatalf("歌手应取文件真实标签 S.H.E，实际 %q", core.Str(got["artist"]))
	}
	if core.Str(got["album"]) != "Forever 新歌+精选" {
		t.Fatalf("专辑应取文件真实标签，实际 %q", core.Str(got["album"]))
	}

	// 用户手动改名重搜：显式词优先。
	got = probeForCandidates(CandidateQuery{TrackID: "x", Title: "触电 live", Artist: "手动歌手"})
	if core.Str(got["artist"]) != "手动歌手" || core.Str(got["title"]) != "触电 live" {
		t.Fatalf("手动搜索词应优先，实际 title=%q artist=%q", core.Str(got["title"]), core.Str(got["artist"]))
	}

	// 路径不是绝对路径时不读文件，沿用库值（防相对路径乱指）。
	TrackByID = func(id string) (model.Track, bool) {
		return model.TrackFromObj(map[string]any{"id": id, "path": "relative/song.mp3",
			"artist": "2006 - Forever 新歌+精选 2CD", "album": "S.H.E_Forever 新歌+精选"}), true
	}
	got = probeForCandidates(CandidateQuery{TrackID: "x"})
	if !strings.Contains(core.Str(got["artist"]), "2CD") {
		t.Fatalf("相对路径应沿用库值，实际 %q", core.Str(got["artist"]))
	}
}
