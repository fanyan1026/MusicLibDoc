package scan

// 重复歌词检测：同曲判定、歌词指纹与按键去重。
import (
	"os"
	"sort"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

type DupHit struct {
	ID     string
	Others []string
}

func DuplicateLyrics(tracks []Obj) []DupHit {
	groups := map[string][]Obj{}
	for _, t := range tracks {
		if core.Str(t["lrc_path"]) == "" {
			continue
		}
		fp := core.Str(t["lrc_fp"])
		if fp == "" {
			// 老记录没有指纹（或指纹判定为空）：读一次并回写到记录上，
			// 随本次写库持久化，下次扫描不再读。
			raw, err := os.ReadFile(core.Str(t["lrc_path"]))
			if err != nil {
				continue
			}
			fp = lyricFingerprint(string(raw))
			if fp == "" {
				continue
			}
			t["lrc_fp"] = fp
		}
		groups[fp] = append(groups[fp], t)
	}
	var out []DupHit
	for _, items := range groups {
		if len(items) < 2 {
			continue
		}
		for _, t := range items {
			var others []string
			for _, x := range items {
				if core.Str(x["id"]) == core.Str(t["id"]) {
					continue
				}
				// 歌词正文相同不等于错配：同一首歌在精选集/原专辑各一份、或
				// 文件名格式不同（音轨号、歌手前缀、版本后缀、繁简体）都会命中
				// 同一份歌词。用宽松同曲判定把这些排除，只保留歌名实质不同的
				// 真错配（如「雨天」却用了「第一天」的歌词）。
				if sameSongForDup(t, x) {
					continue
				}
				others = append(others, core.Str(x["name"]))
			}
			if len(others) == 0 {
				continue
			}
			sort.Strings(others)
			out = append(out, DupHit{core.Str(t["id"]), others})
		}
	}
	return out
}

// sameSongForDup 判断两条共用歌词的曲目是否其实是同一首歌。
// 歌名（title）或文件名（name）任一维度宽松匹配即视为同曲：用 SameAudioName
// 剥掉音轨号、歌手前缀、括号内容、繁简体和标点，既消除「06. S.H.E - 绿洲」
// 与「6 - 绿洲」这类纯格式差异的误报，也兜住旧库里 title 被写坏成歌手名的情况。
func sameSongForDup(a, b Obj) bool {
	ta, tb := core.Str(a["title"]), core.Str(b["title"])
	if ta != "" && tb != "" && SameAudioName(ta, tb) {
		return true
	}
	na, nb := core.Str(a["name"]), core.Str(b["name"])
	return na != "" && nb != "" && SameAudioName(na, nb)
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
func songKey(title string) string {
	return core.NormKey(stripVersionSuffix(stripTrackPrefix(core.ToSimplified(title))))
}
