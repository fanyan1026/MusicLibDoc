package jobs

// 由 internal/core 抽离出的文件 IO 包装，规则仍在 core 中实现。

import (
	"errors"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// FinalizeLocalLyric 对已有 .lrc 做同一套终处理，只在内容确实变化时写盘。
func FinalizeLocalLyric(track core.Obj, opt core.LyricWriteOptions, dryRun bool) (bool, error) {
	p := core.Str(track["lrc_path"])
	if p == "" {
		return false, nil
	}
	// 与 SaveLyricWithOptions 同等校验：lrc_path 可能来自历史数据/手工改库，
	// 不在 music_dirs 内就绝不能改写（否则等于允许改写库外任意文本文件）。
	dirs := core.ParseStringList(store.LoadConfig()["music_dirs"])
	if !store.SafeInside(p, dirs) || !store.SafeInside(core.Str(track["path"]), dirs) {
		return false, errors.New("歌词目标路径不在音乐目录内，已拒绝写入")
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
