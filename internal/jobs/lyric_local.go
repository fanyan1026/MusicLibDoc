package jobs

// 由 internal/core 抽离出的文件 IO 包装，规则仍在 core 中实现。

import (
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
)

// FinalizeLocalLyric 对已有 .lrc 做同一套终处理，只在内容确实变化时写盘。
func FinalizeLocalLyric(track core.Obj, opt core.LyricWriteOptions, dryRun bool) (bool, error) {
	p := core.Str(track["lrc_path"])
	if p == "" {
		return false, nil
	}
	text, _, err := fix.ReadLrcText(p)
	if err != nil {
		return false, err
	}
	out := core.FinalizeLyricText(track, text, opt)
	if strings.TrimSpace(out) == strings.TrimSpace(core.NormalizeText(text)) {
		return false, nil
	}
	if dryRun {
		return true, nil
	}
	if err := fix.WriteTextLocked(p, out); err != nil {
		return false, err
	}
	return true, nil
}
