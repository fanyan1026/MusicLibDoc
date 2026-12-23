package scan

// 歌词配对阶段：只根据文件名把 .lrc 配给音频，不读文件内容、不碰曲库。
// 目录内匹配顺序固定，保证同一份文件清单两次扫描得到同样的 lrc_path。

import (
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// pairing 是一次歌词配对的结果。
type pairing struct {
	LrcByAudio map[string]string
	UsedLrc    map[string]bool
}

// pairer 是歌词配对器，无状态，可复用。
type pairer struct{}

// Pair 把目录里的 .lrc 配给音频。
func (pairer) Pair(audio, lrcs []string) pairing {
	perDirLrc, dirLrcKeys := lrcIndexByDir(lrcs)
	audioByDir := map[string][]string{}
	for _, a := range audio {
		d := filepath.Dir(a)
		audioByDir[d] = append(audioByDir[d], a)
	}
	out := pairing{LrcByAudio: map[string]string{}, UsedLrc: map[string]bool{}}
	for _, a := range audio {
		pairOneLrc(a, perDirLrc, dirLrcKeys, out.LrcByAudio, out.UsedLrc)
	}
	// 兜底：目录里只有一首歌、只剩一份没人认领的 lrc
	for _, a := range audio {
		pairSingleAudioDirLrc(a, audioByDir, perDirLrc, dirLrcKeys, out.LrcByAudio, out.UsedLrc)
	}
	return out
}

// lrcIndexByDir 按目录索引歌词，同时把每个目录的 key 排好序。
func lrcIndexByDir(lrcs []string) (map[string]map[string]string, map[string][]string) {
	perDirLrc := map[string]map[string]string{}
	for _, p := range lrcs {
		d := filepath.Dir(p)
		if perDirLrc[d] == nil {
			perDirLrc[d] = map[string]string{}
		}
		perDirLrc[d][norm.NFC.String(strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)))] = p
	}
	// 目录内 lrc 按键排序后再匹配：同一目录有多份同 key 的 .lrc 时，
	// 遍历 map 的随机顺序会让两次扫描选中不同的文件，lrc_path 抖动还会
	// 触发重新检测。
	dirLrcKeys := map[string][]string{}
	for d, lm := range perDirLrc {
		keys := make([]string, 0, len(lm))
		for k := range lm {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		dirLrcKeys[d] = keys
	}
	return perDirLrc, dirLrcKeys
}

// pairOneLrc 给单首音频找歌词：同名 → 去序号同名 → 去版本名同名。
func pairOneLrc(a string, perDirLrc map[string]map[string]string, dirLrcKeys map[string][]string, pair map[string]string, usedLrc map[string]bool) {
	d := filepath.Dir(a)
	stem := strings.TrimSuffix(filepath.Base(a), filepath.Ext(a))
	lm := perDirLrc[d]
	stemNFC := norm.NFC.String(stem)
	if cand, ok := lm[stemNFC]; ok && !usedLrc[cand] {
		pair[a] = cand
		usedLrc[cand] = true
		return
	}
	clean := core.StripTrackPrefix(stem)
	for _, s := range dirLrcKeys[d] {
		p := lm[s]
		if usedLrc[p] {
			continue
		}
		if core.NormKey(s) == core.NormKey(stem) || (clean != "" && core.NormKey(s) == core.NormKey(clean)) {
			pair[a] = p
			usedLrc[p] = true
			return
		}
	}
	base := core.NormKey(stripVersionSuffix(core.OrDefault(clean, stem)))
	for _, s := range dirLrcKeys[d] {
		p := lm[s]
		if usedLrc[p] {
			continue
		}
		if base != "" && base == core.NormKey(stripVersionSuffix(s)) {
			pair[a] = p
			usedLrc[p] = true
			return
		}
	}
}

// pairSingleAudioDirLrc 是兜底规则：目录里只有一首歌、只剩一份没人认领的 lrc。
func pairSingleAudioDirLrc(a string, audioByDir map[string][]string, perDirLrc map[string]map[string]string, dirLrcKeys map[string][]string, pair map[string]string, usedLrc map[string]bool) {
	if _, ok := pair[a]; ok {
		return
	}
	d := filepath.Dir(a)
	if len(audioByDir[d]) != 1 {
		return
	}
	var left []string
	for _, s := range dirLrcKeys[d] {
		if p := perDirLrc[d][s]; !usedLrc[p] {
			left = append(left, p)
		}
	}
	if len(left) == 1 {
		pair[a] = left[0]
		usedLrc[left[0]] = true
	}
}
