package playback

import (
	"path/filepath"
	"strings"
)

// Ctype 扩展名转 MIME（与 Python _audio_ctype 一致）。
func Ctype(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp3":
		return "audio/mpeg"
	case ".flac":
		return "audio/flac"
	case ".m4a":
		return "audio/mp4"
	case ".aac":
		return "audio/aac"
	case ".ogg", ".opus", ".oga":
		return "audio/ogg"
	case ".wav":
		return "audio/wav"
	case ".ape":
		return "audio/x-ape"
	case ".wma", ".asf":
		return "audio/x-ms-wma"
	case ".dsf":
		return "audio/x-dsf"
	case ".dff":
		return "audio/x-dff"
	}
	return "application/octet-stream"
}
