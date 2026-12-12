package cue

import "testing"

// CUE 补标签/改名只认能力表里的可写格式，外加历史遗留的 wv/tta。
// 只读格式（ogg/wma 等）不能被拉进来，否则会先匹配到文件、再写标签失败。
func TestIsAudioNameExt(t *testing.T) {
	for _, ext := range []string{".flac", ".mp3", ".m4a", ".m4b", ".mp4", ".wav", ".ape", ".dsf", ".dff", ".wv", ".tta"} {
		if !isAudioNameExt(ext) {
			t.Fatalf("%s 应视为 CUE 音频", ext)
		}
	}
	for _, ext := range []string{".ogg", ".opus", ".oga", ".wma", ".asf", ".txt", ""} {
		if isAudioNameExt(ext) {
			t.Fatalf("%s 不应视为可写 CUE 音频", ext)
		}
	}
}
