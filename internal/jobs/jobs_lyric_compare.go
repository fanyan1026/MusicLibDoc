package jobs

// 歌词比对：相似度、逐行归一化、脚本（中日英）判定。
import (
	"errors"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func mathRound(v float64, n int) float64 { return core.MathRound(v, n) }

func LyricSimilarity(a, b string) float64 {
	la := LyricCompareLines(a)
	lb := LyricCompareLines(b)
	if len(la) == 0 {
		return 0
	}
	lb = MatchScript(la, lb)
	set := map[string]bool{}
	for _, e := range lb {
		set[e] = true
	}
	same := 0
	for _, e := range la {
		if set[e] {
			same++
		}
	}
	return mathMin(1, float64(same)/float64(len(la)))
}

// LyricCompareLines 取可比对歌词行。
// 有 [mm:ss] 时间轴就按时间轴条目取正文；没有时间轴的纯文本歌词按行取。
// 本地是纯文本时，原来的 parseText 会返回 0 条，导致相似度恒为 0。
func LyricCompareLines(text string) []string {
	text = core.NormalizeText(text)
	var out []string
	if p := core.ParseText(text); len(p.Entries) > 0 {
		for _, e := range p.Entries {
			if l := NormCompareLine(e.Text); l != "" {
				out = append(out, l)
			}
		}
		return out
	}
	for _, ln := range strings.Split(text, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "[") || core.MetaTagRe.MatchString(ln) {
			continue
		}
		if l := NormCompareLine(ln); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// NormCompareLine 去掉括号里的和声/注释，再走 normLine。
// 例如 "It's been so long (long)" 与 "It's been so long" 视为同一行。
func NormCompareLine(text string) string {
	var b strings.Builder
	depth := 0
	for _, r := range text {
		switch r {
		case '(', '（':
			depth++
			continue
		case ')', '）':
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth == 0 {
			b.WriteRune(r)
		}
	}
	return core.NormLine(b.String())
}

// MatchScript 只保留与本地歌词同一书写系统的候选行。
// 平台给中英双语时，本地是英文就丢掉中文翻译行，避免行数差和相似度被翻译行带偏。
func MatchScript(local, cand []string) []string {
	localCJKLine, localLatinLine := false, false
	for _, s := range local {
		cjk, latin := scriptCount(s)
		localCJKLine = localCJKLine || cjk > 0
		localLatinLine = localLatinLine || latin > 0
	}
	// 本地本身是中英双语时，两种文字都属于正文；过滤其中一种会让
	// 完全相同的双语歌词也只有约一半相似度。
	if localCJKLine && localLatinLine {
		return cand
	}
	var lc, ll int
	for _, s := range local {
		cjk, latin := scriptCount(s)
		lc += cjk
		ll += latin
	}
	if lc == 0 && ll == 0 {
		return cand
	}
	out := make([]string, 0, len(cand))
	if ll > lc {
		for _, s := range cand {
			if cjk, _ := scriptCount(s); cjk == 0 {
				out = append(out, s)
			}
		}
	} else if lc > ll {
		for _, s := range cand {
			if cjk, _ := scriptCount(s); cjk > 0 {
				out = append(out, s)
			}
		}
	} else {
		return cand
	}
	return out
}

func scriptCount(s string) (cjk, latin int) {
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			latin++
		case r >= 0x3400 && r <= 0x4DBF, r >= 0x4E00 && r <= 0x9FFF:
			cjk++
		}
	}
	return
}

func LyricLineCount(text string) int {
	return len(LyricCompareLines(text))
}

func mathMin(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// finalizeLocalLyric 对已有 .lrc 做同一套终处理，只在内容确实变化时写盘。
func finalizeLocalLyric(track model.Track, opt core.LyricWriteOptions, dryRun bool, logf ...fix.LogFunc) (bool, error) {
	p := track.LrcPath
	if p == "" {
		return false, nil
	}
	// 与 SaveLyricWithOptions 同等校验：lrc_path 可能来自历史数据/手工改库，
	// 不在 music_dirs 内就绝不能改写（否则等于允许改写库外任意文本文件）。
	dirs := core.ParseStringList(store.LoadConfig()["music_dirs"])
	if !store.SafeInsideLoose(p, dirs) || !store.SafeInsideLoose(track.Path, dirs) {
		return false, errors.New("歌词目标路径不在音乐目录内，已拒绝写入")
	}
	text, _, err := fix.ReadLrcText(p)
	if err != nil {
		return false, err
	}
	out := core.FinalizeLyricText(track.Obj(), text, opt)
	if strings.TrimSpace(out) == strings.TrimSpace(core.NormalizeText(text)) {
		return false, nil
	}
	if dryRun {
		return true, nil
	}
	if err := fix.WriteTextLocked(p, out, logf...); err != nil {
		return false, err
	}
	return true, nil
}
