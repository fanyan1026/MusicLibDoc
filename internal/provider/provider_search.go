package provider

// 统一检索入口：跨源聚合、打分排序去重、按源取正文。
import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// SearchAll 等价 providers.search_all：返回按得分排序、按 (source,id) 去重的候选（不含正文）。
// 遍历顺序取自 sources 注册表，与界面上的「国内优先」一致。
func SearchAll(track Obj, cfg Obj, limitPer int) []Candidate {
	if limitPer <= 0 {
		limitPer = 5
	}
	var all []Candidate
	queryTracks := core.TrackSearchVariants(track)
	ctx := ctxOf(cfg)
	for _, src := range sources {
		if src.On != nil && !src.On(cfg) {
			continue
		}
		got := 0
		for _, queryTrack := range queryTracks {
			res := src.Search(cfg, queryTrack, limitPer)
			got += len(res)
			all = append(all, res...)
		}
		// 记「这个源被问到了几次、其中几次一条都没有」：任务收尾据此判断
		// 是「这个平台没这首歌」还是「这个平台整批都没响应」。
		countSearch(ctx, src.Label, got)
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
// 未知源或该平台不单独提供取正文接口（如 LRCLIB 候选自带正文）时返回空文本。
func EnsureLyricEx(cfg Obj, c *Candidate) (string, error) {
	if c.Text != "" {
		return c.Text, nil
	}
	src := sourceByLabel(c.Source)
	if src == nil {
		return c.Text, nil
	}
	if src.LyricTrans != nil {
		text, trans, err := src.LyricTrans(cfg, c.ID)
		c.Text, c.Trans = text, trans
		countLyric(ctxOf(cfg), src.Label, err == nil && text == "")
		return c.Text, err
	}
	if src.Lyric == nil {
		return c.Text, nil
	}
	text, err := src.Lyric(cfg, c.ID)
	c.Text = text
	countLyric(ctxOf(cfg), src.Label, err == nil && text == "")
	return c.Text, err
}
