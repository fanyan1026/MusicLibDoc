package scan

// 重复歌词检测：同曲判定、歌词指纹与按键去重。
import (
	"errors"
	"os"
	"sort"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

type DupHit struct {
	ID     string
	Others []string
}

// duplicateLyrics 对整库按歌词指纹分组、再逐组判定是否共用同一份歌词。
func duplicateLyrics(tracks []model.Track) []DupHit {
	groups := map[string][]*model.Track{}
	for i := range tracks {
		t := &tracks[i]
		if t.LrcPath == "" {
			continue
		}
		fp := t.LrcFP
		if fp == "" {
			// 老记录没有指纹（或指纹判定为空）：读一次并回写到记录上，
			// 随本次写库持久化，下次扫描不再读。
			raw, err := core.ReadRaw(t.LrcPath)
			if err != nil {
				if errors.Is(err, core.ErrFileTooLarge) {
					// 与 LrcSigArr 的超限降级口径保持一致：不读正文、不用内容指纹判重；
					// 超限文件的大小/mtime 变化仍由签名负责发现，这里只避免多余读盘告警。
					continue
				}
				if !errors.Is(err, os.ErrNotExist) {
					logFallback("WARN", "Duplicate lyric check skipped unreadable lyrics: "+t.LrcPath+"："+err.Error())
				}
				continue
			}
			fp = lyricFingerprint(string(raw))
			if fp == "" {
				continue
			}
			t.LrcFP = fp
		}
		groups[fp] = append(groups[fp], t)
	}
	var out []DupHit
	for _, items := range groups {
		if len(items) < 2 {
			continue
		}
		out = append(out, dupHitsForGroup(items)...)
	}
	return out
}

// dupItem 是分组内一首曲目的判重输入：歌名/文件名只规范化一次。
type dupItem struct {
	t     *model.Track
	id    string
	title audioName
	name  audioName
}

// dupHitsForGroup 判定「共用同一份歌词」的一个分组。
func dupHitsForGroup(items []*model.Track) []DupHit {
	its := make([]dupItem, len(items))
	seenID := make(map[string]bool, len(items))
	duplicateID := false
	for i, t := range items {
		its[i] = dupItemOf(t)
		if seenID[its[i].id] {
			duplicateID = true
		}
		seenID[its[i].id] = true
	}
	if duplicateID {
		// 脏库里同 ID 出现多次时，逐曲过滤同 ID 的语义无法按分组共享，退回原算法。
		return dupHitsForGroupNaive(its)
	}

	// 同曲判定只依赖规范化后的歌名/文件名。先把完全相同且自反同曲的输入
	// 合并成一组，大分组里重复版本很多时不再做 O(n²) 重复比较。
	type bucket struct {
		first dupItem
		items []dupItem
	}
	type pairKey struct {
		title audioName
		name  audioName
	}
	buckets := make([]bucket, 0, len(its))
	byKey := make(map[pairKey]int, len(its))
	for _, it := range its {
		if sameSongItem(it, it) {
			k := pairKey{title: it.title, name: it.name}
			if idx, ok := byKey[k]; ok {
				buckets[idx].items = append(buckets[idx].items, it)
				continue
			}
			byKey[k] = len(buckets)
			buckets = append(buckets, bucket{first: it, items: []dupItem{it}})
			continue
		}
		// 规范化为空的名称不具备自反同曲性（空名之间仍算不同曲目），逐条独立比较。
		buckets = append(buckets, bucket{first: it, items: []dupItem{it}})
	}

	out := make([]DupHit, 0, len(its))
	for i := range buckets {
		var others []string
		for j := range buckets {
			if i == j {
				continue
			}
			if sameSongItem(buckets[i].first, buckets[j].first) {
				continue
			}
			for _, x := range buckets[j].items {
				others = append(others, x.t.Name)
			}
		}
		if len(others) == 0 {
			continue
		}
		sort.Strings(others)
		// 同一规范化组内各曲目的 Others 完全相同；切片只读共享，调用方不得原地修改。
		for _, it := range buckets[i].items {
			out = append(out, DupHit{ID: it.id, Others: others})
		}
	}
	return out
}

func dupHitsForGroupNaive(its []dupItem) []DupHit {
	var out []DupHit
	for _, t := range its {
		var others []string
		for _, x := range its {
			if x.id == t.id {
				continue
			}
			// 歌词正文相同不等于错配：同一首歌在精选集/原专辑各一份、或
			// 文件名格式不同（音轨号、歌手前缀、版本后缀、繁简体）都会命中
			// 同一份歌词。用宽松同曲判定把这些排除，只保留歌名实质不同的
			// 真错配（如「雨天」却用了「第一天」的歌词）。
			if sameSongItem(t, x) {
				continue
			}
			others = append(others, x.t.Name)
		}
		if len(others) == 0 {
			continue
		}
		sort.Strings(others)
		out = append(out, DupHit{t.id, others})
	}
	return out
}

// sameSongItem 判断两条共用歌词的曲目是否其实是同一首歌。
func sameSongItem(a, b dupItem) bool {
	return a.title.Same(b.title) || a.name.Same(b.name)
}

// dupItemOf 把一条曲目记录转成判重输入：歌名/文件名只规范化一次。
// 热路径（dupHitsForGroup）与测试都走这里，避免每对比较重新规范化。
func dupItemOf(t *model.Track) dupItem {
	return dupItem{
		t: t, id: t.ID,
		title: audioNameOf(t.Title),
		name:  audioNameOf(t.Name),
	}
}

func lyricFingerprint(text string) string {
	p := core.ParseText(core.NormalizeText(text))
	if len(p.Entries) < 3 {
		return ""
	}
	var lines []string
	for _, e := range p.Entries {
		l := core.NormLine(e.Text)
		if l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) < 3 {
		return ""
	}
	return core.Md5Hex([]byte(strings.Join(lines, "\n")))
}
