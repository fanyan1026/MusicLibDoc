package provider

// 统一检索入口：跨源聚合、打分排序去重、按源取正文。
import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// searchAll 等价 providers.search_all：返回按得分排序、按 (source,id) 去重的候选（不含正文）。
func SearchAll(track Obj, cfg Obj, limitPer int) []Candidate {
	if limitPer <= 0 {
		limitPer = 5
	}
	var all []Candidate
	queryTracks := core.TrackSearchVariants(track)
	for _, name := range []string{"netease", "qq", "lrclib"} {
		for _, queryTrack := range queryTracks {
			var part []Candidate
			switch name {
			case "netease":
				part = SearchNetease(cfg, queryTrack, limitPer)
			case "qq":
				part = SearchQQ(cfg, queryTrack, limitPer)
			case "lrclib":
				if ProviderOn(cfg, "lrclib") {
					part = searchLRCLIB(cfg, queryTrack, limitPer)
				}
			}
			all = append(all, part...)
		}
	}
	for i := range all {
		all[i].Score = core.ScoreCandidatePy(track, &all[i])
	}
	SortCandidates(all)
	seen := map[string]bool{}
	uniq := make([]Candidate, 0, len(all))
	for _, c := range all {
		k := c.Source + "\x00" + c.ID
		if seen[k] {
			continue
		}
		seen[k] = true
		uniq = append(uniq, c)
	}
	return uniq
}
func SortCandidates(list []Candidate) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j].Score > list[j-1].Score; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

// ensureLyric 等价 providers.fetch_lyric：候选没有正文时按源取一次。
func EnsureLyric(cfg Obj, c *Candidate) string {
	text, _ := EnsureLyricEx(cfg, c)
	return text
}

// EnsureLyricEx 取歌词并把「网络/风控失败」与「平台确实没有歌词」分开：
// 只返回 error 时才是可重试的失败，空文本 + nil 表示平台没有这份歌词。
func EnsureLyricEx(cfg Obj, c *Candidate) (string, error) {
	if c.Text != "" {
		return c.Text, nil
	}
	var err error
	switch c.Source {
	case "网易云":
		c.Text, err = neteaseLyricEx(cfg, c.ID)
	case "QQ音乐":
		var text string
		text, err = QqLyricEx(cfg, c.ID)
		c.Text = htmlTagRe.ReplaceAllString(text, "")
	}
	return c.Text, err
}
