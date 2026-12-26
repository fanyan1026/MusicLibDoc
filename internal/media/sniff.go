package media

// 音频容器嗅探：读取文件头魔数判断真实容器，用于识别扩展名与实际格式不符。
// 只做识别，不替代各格式的完整解析。

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
)

// SniffContainer 返回文件头对应的容器标识（flac/mp4/wav/ogg/ape/dsf/dff/mp3/aac/asf/aiff），
// 无法识别时返回空字符串。
func SniffContainer(path string) string {
	f, err := os.Open(path) // #nosec G304 -- path 为已入库或待整理的音频路径，调用方已做目录边界校验
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		return ""
	}
	return sniffContainerFile(f, st.Size())
}

// sniffContainerFile 读取文件头识别容器；部分 MP3/FLAC 会在音频数据前带
// 一到两层 ID3v2 标签（含大封面），不能只看前 16 字节就一律判成 mp3。
// 最多跳过 2 层 ID3v2 标签；头部非法、越界或超过标签体上限时保留旧口径。
func sniffContainerFile(f *os.File, size int64) string {
	if size <= 0 {
		return ""
	}
	head := make([]byte, 16)
	off := int64(0)
	skipID3 := false
	for depth := 0; depth < 2; depth++ {
		n, err := f.ReadAt(head, off)
		if err != nil && n == 0 {
			break
		}
		head = head[:n]
		if len(head) < 3 || string(head[:3]) != "ID3" {
			break
		}
		if off+10 > size {
			break
		}
		h := make([]byte, 10)
		if n, err := f.ReadAt(h, off); err != nil || n != len(h) {
			break
		}
		need, ok := trailingID3HeaderNeed(h)
		if !ok || need <= 0 || need-10 > maxID3TagBody {
			break
		}
		next := off + need
		if next <= off || next >= size {
			break
		}
		off = next
		skipID3 = true
	}
	if skipID3 {
		rest := make([]byte, 16)
		n, err := f.ReadAt(rest, off)
		if err != nil && n == 0 {
			return "mp3"
		}
		if container := sniffContainerBytes(rest[:n]); container != "" {
			return container
		}
		return "mp3"
	}
	n, _ := f.ReadAt(head, 0)
	return sniffContainerBytes(head[:n])
}

func sniffContainerBytes(h []byte) string {
	switch {
	case len(h) >= 4 && string(h[:4]) == "fLaC":
		return "flac"
	case len(h) >= 8 && string(h[4:8]) == "ftyp":
		return "mp4"
	case len(h) >= 12 && string(h[:4]) == "RIFF" && string(h[8:12]) == "WAVE":
		return "wav"
	case len(h) >= 12 && string(h[:4]) == "FORM" && (string(h[8:12]) == "AIFF" || string(h[8:12]) == "AIFC"):
		return "aiff"
	case len(h) >= 4 && string(h[:4]) == "OggS":
		return "ogg"
	case len(h) >= 4 && string(h[:4]) == "MAC ":
		return "ape"
	case len(h) >= 4 && string(h[:4]) == "DSD ":
		return "dsf"
	case len(h) >= 4 && string(h[:4]) == "FRM8":
		return "dff"
	case len(h) >= 4 && string(h[:3]) == "ID3":
		return "mp3"
	case len(h) >= 2 && h[0] == 0xFF && h[1]&0xE0 == 0xE0:
		if h[1]&0x06 == 0 {
			return "aac"
		}
		return "mp3"
	case len(h) >= 16 && bytes.Equal(h[:16], asfGUID):
		return "asf"
	default:
		return ""
	}
}

var asfGUID = []byte{0x30, 0x26, 0xB2, 0x75, 0x8E, 0x66, 0xCF, 0x11, 0xA6, 0xD9, 0x00, 0xAA, 0x00, 0x62, 0xCE, 0x6C}

var containerExts = map[string][]string{
	"flac": {"flac"},
	"mp4":  {"m4a", "m4b", "mp4"},
	"wav":  {"wav"},
	"aiff": {"aiff", "aif"},
	"ogg":  {"ogg", "oga", "opus"},
	"ape":  {"ape"},
	"dsf":  {"dsf"},
	"dff":  {"dff"},
	"mp3":  {"mp3"},
	"aac":  {"aac"},
	"asf":  {"wma", "asf"},
}

// ContainerLabel 返回容器标识对应的用户可读名称。
func ContainerLabel(container string) string {
	switch container {
	case "mp4":
		return "M4A/MP4"
	case "asf":
		return "WMA"
	default:
		return strings.ToUpper(container)
	}
}

func extAcceptsContainer(ext, container string) bool {
	ext = strings.ToLower(strings.TrimPrefix(filepath.Ext(ext), "."))
	allowed, known := containerExts[container]
	if !known || ext == "" {
		return true
	}
	for _, e := range allowed {
		if ext == e {
			return true
		}
	}
	return false
}

// FormatMismatch 检查文件扩展名与文件头实际容器是否冲突。返回实际容器标识
// 与是否冲突；文件无法嗅探时视为不冲突（由读取错误另行处理）。
func FormatMismatch(path string) (string, bool) {
	actual := SniffContainer(path)
	if actual == "" || extAcceptsContainer(path, actual) {
		return actual, false
	}
	return actual, true
}
