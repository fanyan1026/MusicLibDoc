package provider

// 统一检索入口：跨源聚合、打分排序去重、按源取正文。
import (
	"context"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// SearchAll 等价 providers.search_all：返回按得分排序、按 (source,id) 去重的候选（不含正文）。
// 遍历顺序取自 sources 注册表，与界面上的「国内优先」一致。
func SearchAll(track model.Track, cfg *Runtime, limitPer int) []Candidate {
	return SearchAllOnly(track, cfg, limitPer, nil)
}

// searchTrackVariants 保留原始检索参数；本地含繁体时，再补一组简体参数。
func searchTrackVariants(track model.Track) []model.Track {
	simplified := track
	changed := false
	for _, conv := range []struct {
		dst *string
		src string
	}{
		{&simplified.Title, track.Title},
		{&simplified.Name, track.Name},
		{&simplified.Artist, track.Artist},
		{&simplified.Album, track.Album},
	} {
		if conv.src == "" {
			continue
		}
		if converted := core.ToSimplified(conv.src); converted != conv.src {
			*conv.dst = converted
			changed = true
		}
	}
	if !changed {
		return []model.Track{track}
	}
	return []model.Track{track, simplified}
}

// titleVariantsFor 把 typed 曲目投影为 scoring 兼容形态后取标题变体。
func titleVariantsFor(track model.Track) []string {
	return core.TitleVariants(track.Obj())
}

// SearchAllOnly 与 SearchAll 相同，但 only 非空时只在指定平台里检索
// （单曲候选弹窗里勾选平台用）。key 是注册表里的配置代号，如 netease / qq。
func SearchAllOnly(track model.Track, cfg *Runtime, limitPer int, only map[string]bool) []Candidate {
	if limitPer <= 0 {
		limitPer = 5
	}
	var all []Candidate
	queryTracks := searchTrackVariants(track)
	ctx := cfg.Context()
	// 预算整轮检索共用一个：放在双层循环里每个源×每个变体各建一个，等于把
	// 20 秒的限额乘成 N 份，勾了三个平台、四个变体就能拖到几分钟。
	scfg, doneBudget := WithSearchBudget(cfg)
	defer doneBudget()
	for _, src := range sources {
		if src.On != nil && !src.On(cfg) {
			continue
		}
		if len(only) > 0 && !only[src.Name] {
			continue
		}
		for _, queryTrack := range queryTracks {
			res := src.Search(scfg, queryTrack, limitPer)
			all = append(all, res...)
			// 每个变体各记一次：这个源是「没这首歌」还是「整批没响应」，
			// 只有按请求粒度记才看得出来。
			countSearch(ctx, src.Label)
			if len(res) == 0 {
				countSearchEmpty(ctx, src.Label)
			}
		}
	}
	trackObj := track.Obj()
	for i := range all {
		all[i].Score = core.ScoreCandidatePy(trackObj, &all[i])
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
func EnsureLyric(cfg *Runtime, c *Candidate) string {
	text, _ := EnsureLyricEx(cfg, c)
	return text
}

// EnsureLyricEx 取歌词并把「网络/风控失败」与「平台确实没有歌词」分开：
// 只返回 error 时才是可重试的失败，空文本 + nil 表示平台没有这份歌词。
// 未知源或该平台不单独提供取正文接口（如 LRCLIB 候选自带正文）时返回空文本。
func EnsureLyricEx(cfg *Runtime, c *Candidate) (string, error) {
	if c.Text != "" {
		return c.Text, nil
	}
	src := sourceByLabel(c.Source)
	if src == nil {
		return c.Text, nil
	}
	// 与 SearchAllOnly 同一启用契约：用户关闭某个平台后，不能再借由历史
	// 候选或旧缓存向该平台发歌词正文请求。
	if src.On != nil && !src.On(cfg) {
		return "", nil
	}
	if src.LyricTrans != nil {
		text, trans, err := src.LyricTrans(cfg, c.ID)
		c.Text, c.Trans = text, trans
		countLyric(cfg.Context(), src.Label, err, text)
		return c.Text, err
	}
	if src.Lyric == nil {
		return c.Text, nil
	}
	text, err := src.Lyric(cfg, c.ID)
	c.Text = text
	countLyric(cfg.Context(), src.Label, err, text)
	return c.Text, err
}

// countLyric 按三态记一次取正文：报错记失败，成功但空正文记空正文，拿到正文什么都不记。
func countLyric(ctx context.Context, name string, err error, text string) {
	switch {
	case err != nil:
		countLyricFail(ctx, name)
	case text == "":
		countLyricEmpty(ctx, name)
	}
}
