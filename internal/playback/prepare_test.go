package playback

import "testing"

func TestPrepareBranches(t *testing.T) {
	const src = "/music/a.flac"
	cases := []struct {
		name string
		path string
		deps PrepareDeps
		want Prepared
	}{
		{
			name: "普通 flac 直接播",
			path: src,
			deps: PrepareDeps{},
			want: Prepared{Path: src, Ctype: "audio/flac"},
		},
		{
			name: "坏封面先修",
			path: src,
			deps: PrepareDeps{
				BadPicture: func(string) bool { return true },
				FlacFix:    func(string) string { return "/cache/a.nopic.flac" },
			},
			want: Prepared{Path: "/cache/a.nopic.flac", Ctype: "audio/flac"},
		},
		{
			name: "DSD 缺 ffmpeg",
			path: "/music/a.dsf",
			deps: PrepareDeps{},
			want: Prepared{ErrorCode: "play_dsd_ffmpeg_missing"},
		},
		{
			name: "WMA 转码",
			path: "/music/a.wma",
			deps: PrepareDeps{Mp3From: func(string, string) string { return "/cache/a.mp3" }},
			want: Prepared{Path: "/cache/a.mp3", Ctype: "audio/mpeg"},
		},
		{
			name: "ALAC 转码",
			path: "/music/a.m4a",
			deps: PrepareDeps{
				Probe:          func(string, string) ProbeInfo { return ProbeInfo{Codec: "alac"} },
				NeedsTranscode: func(ProbeInfo) bool { return true },
				Mp3From:        func(string, string) string { return "/cache/a.mp3" },
			},
			want: Prepared{Path: "/cache/a.mp3", Ctype: "audio/mpeg"},
		},
		{
			name: "转码失败",
			path: "/music/a.m4a",
			deps: PrepareDeps{
				Probe:          func(string, string) ProbeInfo { return ProbeInfo{Codec: "alac"} },
				NeedsTranscode: func(ProbeInfo) bool { return true },
			},
			want: Prepared{ErrorCode: "play_transcode_failed"},
		},
		{
			name: "M4A faststart",
			path: "/music/a.m4a",
			deps: PrepareDeps{
				Probe:          func(string, string) ProbeInfo { return ProbeInfo{Codec: "aac"} },
				NeedsTranscode: func(ProbeInfo) bool { return false },
				M4A:            func(string) string { return "/cache/a.fast.m4a" },
			},
			want: Prepared{Path: "/cache/a.fast.m4a", Ctype: "audio/mp4"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Prepare(c.path, c.deps); got != c.want {
				t.Fatalf("Prepare=%+v，应为 %+v", got, c.want)
			}
		})
	}
}

func TestPrepareBadCoverThenTranscodeKeepsSourceKey(t *testing.T) {
	const src = "/music/a.flac"
	var probeID, probePath, identity, transcodePath string
	got := Prepare(src, PrepareDeps{
		BadPicture: func(string) bool { return true },
		FlacFix:    func(string) string { return "/cache/a.nopic.flac" },
		Probe: func(id, p string) ProbeInfo {
			probeID, probePath = id, p
			return ProbeInfo{SampleRate: 384000}
		},
		Mp3From: func(id, path string) string {
			identity, transcodePath = id, path
			return "/cache/a.mp3"
		},
	})
	if got.Path != "/cache/a.mp3" || got.Ctype != "audio/mpeg" {
		t.Fatalf("坏封面 + 超规格应转码：%+v", got)
	}
	if probeID != src || probePath != "/cache/a.nopic.flac" {
		t.Fatalf("探测缓存键必须锚定源文件、实际探测去封面副本：id=%q path=%q", probeID, probePath)
	}
	if identity != src || transcodePath != "/cache/a.nopic.flac" {
		t.Fatalf("缓存键必须锚定源文件、转码输入用去封面副本：id=%q path=%q", identity, transcodePath)
	}
}
