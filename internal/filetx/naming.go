package filetx

import (
	"os"
	"strings"
)

// 临时名预算：保留 "." + base + 固定后缀 + 随机串，整体不超过常见 255 字节限制。
const maxStageBaseBytes = 230

// stageBaseName 把目标文件名裁到临时名预算内；正常短名保持原样。
func stageBaseName(base string) string {
	if len(base) <= maxStageBaseBytes {
		return base
	}
	ext := extOf(base)
	budget := maxStageBaseBytes - len(ext)
	if len(ext) == 0 || budget < 1 {
		return truncateUTF8(base, maxStageBaseBytes)
	}
	stem := strings.TrimSuffix(base, ext)
	stem = truncateUTF8(stem, budget)
	if stem == "" {
		return truncateUTF8(base, maxStageBaseBytes)
	}
	return stem + ext
}

func extOf(base string) string {
	for i := len(base) - 1; i >= 0; i-- {
		if base[i] == '.' {
			return base[i:]
		}
	}
	return ""
}

func truncateUTF8(s string, max int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		rl := len(string(r))
		if n+rl > max {
			break
		}
		b.WriteRune(r)
		n += rl
	}
	out := strings.TrimRight(b.String(), " .")
	if out == "" {
		return "f"
	}
	return out
}

func syncDirQuiet(path string) {
	d, err := os.Open(path) // #nosec G304 -- path 为内部调用方传入的待同步目录
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// SyncDirQuiet 发布后 best-effort 同步父目录；不支持目录 fsync 的文件系统静默忽略。
func SyncDirQuiet(path string) { syncDirQuiet(path) }

func sameExistingFile(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(ai, bi)
}
