package organize

// 本地常见歌手清单：艺人名 / 别名 / 国家地区，编译进二进制。
//
// 作用：常见的华语、日韩、欧美歌手不用联网就能定类；「识别歌手地区」任务
// 也会把这份清单当已知结果跳过，只查清单里没有的人。清单查不到的再走
// MusicBrainz；网络也查不到时由任务记一条空国家码，整理时落「其它」。

import (
	"embed"
	"encoding/json"
	"strings"
	"sync"
	"time"
)

//go:embed seed_artists.json seed_aliases.json
var seedArtistFS embed.FS

// seedArtist 是清单里的一条。n 是各种写法（中文名、英文名、别名），
// 命中任意一个都算同一个人。
type seedArtist struct {
	Names  []string `json:"n"`
	Code   string   `json:"code"`
	Area   string   `json:"area"`
	Gender string   `json:"gender"`
	Type   string   `json:"type"`
}

var (
	seedOnce sync.Once
	seedMap  map[string]RegionEntry
)

// SeedArtists 返回内置清单（按归一化艺人名索引）。返回值是副本，调用方可随意改。
func SeedArtists() map[string]RegionEntry {
	seedOnce.Do(loadSeedArtists)
	out := make(map[string]RegionEntry, len(seedMap))
	for k, v := range seedMap {
		out[k] = v
	}
	return out
}

func loadSeedArtists() {
	seedMap = map[string]RegionEntry{}
	b, err := seedArtistFS.ReadFile("seed_artists.json")
	if err != nil {
		return
	}
	var list []seedArtist
	if err := json.Unmarshal(b, &list); err != nil {
		return
	}
	for _, a := range list {
		code := strings.ToUpper(strings.TrimSpace(a.Code))
		if code == "" && len(a.Names) == 0 {
			continue
		}
		e := RegionEntry{
			Code: code, Area: strings.TrimSpace(a.Area),
			Gender: a.Gender, Type: a.Type, Source: "local",
			// 清单条目没有「识别时间」，用进程启动时间占位，避免界面上出现 1970 年。
			At: time.Now().Unix(),
		}
		for _, n := range a.Names {
			// 别名可能带「·」「.」这类分隔符，归一化后再进索引。
			if k := normArtistKey(n); k != "" {
				if _, exists := seedMap[k]; !exists {
					seedMap[k] = e
				}
			}
		}
	}
	// 别名表：拼音、英文名、中文译名、俗称 → 主名。主名必须在上面的人名单里，
	// 找不到对应艺人就跳过，避免别名表写错人。
	if b, err := seedArtistFS.ReadFile("seed_aliases.json"); err == nil {
		var aliases map[string]string
		if json.Unmarshal(b, &aliases) == nil {
			for alias, primary := range aliases {
				e, ok := seedMap[normArtistKey(primary)]
				if !ok {
					continue
				}
				k := normArtistKey(alias)
				if k == "" {
					continue
				}
				if _, exists := seedMap[k]; !exists {
					seedMap[k] = e
				}
			}
		}
	}
}

// seedLookup 在清单里找一位艺人：名字整体匹配，或去掉括号补充说明后匹配
// （「Adele (阿黛尔)」这类标签写法也能命中）。
func seedLookup(name string) (RegionEntry, bool) {
	if name = strings.TrimSpace(name); name == "" {
		return RegionEntry{}, false
	}
	if e, ok := SeedArtists()[normArtistKey(name)]; ok {
		return e, true
	}
	// 去掉末尾括号里的中文注释 / 英文注释再试一次。
	if i := strings.IndexFunc(name, func(r rune) bool { return r == '(' || r == '（' }); i > 0 {
		base := name[:i]
		if e, ok := SeedArtists()[normArtistKey(base)]; ok {
			return e, true
		}
	}
	return RegionEntry{}, false
}
