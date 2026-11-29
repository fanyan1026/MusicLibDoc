package main

// 由 internal/core 抽离出的文件 IO 包装，规则仍在 core 中实现。

import "strings"

// finalizeLocalLyric 对已有 .lrc 做同一套终处理，只在内容确实变化时写盘。
func finalizeLocalLyric(track Obj, opt LyricWriteOptions, dryRun bool, backupDir string) (bool, error) {
	p := str(track["lrc_path"])
	if p == "" {
		return false, nil
	}
	text, _, err := readLrcText(p)
	if err != nil {
		return false, err
	}
	out := finalizeLyricText(track, text, opt)
	if strings.TrimSpace(out) == strings.TrimSpace(normalizeText(text)) {
		return false, nil
	}
	if dryRun {
		return true, nil
	}
	if err := writeTextWithBackup(p, out, backupDir); err != nil {
		return false, err
	}
	return true, nil
}
