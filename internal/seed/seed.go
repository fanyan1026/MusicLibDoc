// Package seed 提供内置歌手清单与初始化种子数据。
package seed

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

	"github.com/fanyan1026/MusicLibDoc/internal/naming"
)

//go:embed seed_artists.json seed_aliases.json seed_zh.tsv seed_jpkr.tsv seed_west.tsv
var seedArtistFS embed.FS

// areaNames 把国家码换成界面上的地区名（清单文件只写码，省体积）。
var areaNames = map[string]string{
	"CN": "中国", "TW": "台湾", "HK": "香港", "MO": "澳门", "SG": "新加坡", "MY": "马来西亚",
	"JP": "日本", "KR": "韩国", "KP": "朝鲜",
	"US": "美国", "GB": "英国", "CA": "加拿大", "AU": "澳大利亚", "NZ": "新西兰", "IE": "爱尔兰",
	"FR": "法国", "DE": "德国", "IT": "意大利", "ES": "西班牙", "PT": "葡萄牙", "NL": "荷兰",
	"BE": "比利时", "CH": "瑞士", "AT": "奥地利", "SE": "瑞典", "NO": "挪威", "DK": "丹麦",
	"FI": "芬兰", "PL": "波兰", "RU": "俄罗斯", "GR": "希腊", "CZ": "捷克", "IS": "冰岛",
	"TR": "土耳其", "IL": "以色列", "SA": "沙特", "AE": "阿联酋", "EG": "埃及", "LB": "黎巴嫩",
	"BR": "巴西", "MX": "墨西哥", "AR": "阿根廷", "CL": "智利", "CO": "哥伦比亚", "PE": "秘鲁",
	"UY": "乌拉圭", "VE": "委内瑞拉", "PR": "波多黎各",
}

// RegionEntry 是一个艺人的地区识别结果。放在 seed 包，供整理、地区识别和
// 扫描共用；organize 通过类型别名保持旧调用点不变。
type RegionEntry struct {
	Name   string `json:"name,omitempty"`
	Code   string `json:"code"`
	Area   string `json:"area"`
	Gender string `json:"gender,omitempty"`
	Type   string `json:"type,omitempty"`
	At     int64  `json:"at"`
	Source string `json:"source"`
}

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
	// seedAliasRaw 是「清单里的写法 → 它可能指向的主名」的原始对照。
	// 同一写法可能被多个艺人声明（如 Jeff 既是张信哲的别名，也是黄立成的别名），
	// 这里保留全部候选，交给调用方判断歧义；不能先到先得。
	seedAliasRaw map[string][]string
)

// SeedAliasCandidates 返回内置清单的原始对照（写法 → 可能指向的主名列表）。返回副本，
// 调用方可按自己的归一化规则建索引，不影响地区识别用的 seedMap。
func SeedAliasCandidates() map[string][]string {
	seedOnce.Do(loadSeedArtists)
	out := make(map[string][]string, len(seedAliasRaw))
	for k, v := range seedAliasRaw {
		out[k] = append([]string(nil), v...)
	}
	return out
}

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
	seedAliasRaw = map[string][]string{}
	if !loadSeedArtistJSON() {
		return
	}
	loadSeedAliasJSON()
	loadSeedTSVs()
}

func loadSeedArtistJSON() bool {
	b, err := seedArtistFS.ReadFile("seed_artists.json")
	if err != nil {
		return false
	}
	var list []seedArtist
	if err := json.Unmarshal(b, &list); err != nil {
		return false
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
		if len(a.Names) > 0 {
			e.Name = strings.TrimSpace(a.Names[0])
		}
		for _, n := range a.Names {
			// 别名可能带「·」「.」这类分隔符，归一化后再进索引。
			if k := naming.NormArtistKey(n); k != "" {
				if _, exists := seedMap[k]; !exists {
					seedMap[k] = e
				}
			}
			addSeedAliasRaw(n, e.Name)
		}
	}
	return true
}

func loadSeedAliasJSON() {
	// 别名表：拼音、英文名、中文译名、俗称 → 主名。主名必须在上面的人名单里，
	// 找不到对应艺人就跳过，避免别名表写错人。
	b, err := seedArtistFS.ReadFile("seed_aliases.json")
	if err != nil {
		return
	}
	var aliases map[string]string
	if json.Unmarshal(b, &aliases) != nil {
		return
	}
	for alias, primary := range aliases {
		e, ok := seedMap[naming.NormArtistKey(primary)]
		if !ok {
			continue
		}
		k := naming.NormArtistKey(alias)
		if k == "" {
			continue
		}
		if _, exists := seedMap[k]; !exists {
			seedMap[k] = e
		}
		addSeedAliasRaw(alias, e.Name)
	}
}

func loadSeedTSVs() {
	// 分地区的清单（每行：主名|国家码|male/female/Group|别名;别名）。
	// 数量多，放在纯文本里便于扩充，不占用 JSON 的引号与缩进。
	for _, f := range []string{"seed_zh.tsv", "seed_jpkr.tsv", "seed_west.tsv"} {
		if b, err := seedArtistFS.ReadFile(f); err == nil {
			loadSeedTSV(b)
		}
	}
}

func loadSeedTSV(b []byte) {
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) < 3 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		code := strings.ToUpper(strings.TrimSpace(parts[1]))
		kind := strings.TrimSpace(parts[2])
		if name == "" || code == "" {
			continue
		}
		e := RegionEntry{
			Code: code, Area: areaNames[code],
			Source: "local", At: time.Now().Unix(), Name: name,
		}
		if strings.EqualFold(kind, "group") {
			e.Type = "Group"
		} else if kind != "" {
			e.Gender = strings.ToLower(kind)
		}
		names := []string{name}
		if len(parts) > 3 && strings.TrimSpace(parts[3]) != "" {
			names = append(names, strings.Split(parts[3], ";")...)
		}
		for _, n := range names {
			if k := naming.NormArtistKey(n); k != "" {
				if _, exists := seedMap[k]; !exists {
					seedMap[k] = e
				}
			}
			addSeedAliasRaw(n, name)
		}
	}
}

// addSeedAliasRaw 记一条原始对照。同一写法被多个艺人声明时全部保留，
// 让调用方识别歧义；如果先到先得，后面的候选会被悄悄吞掉，最终随机归并。
func addSeedAliasRaw(alias, primary string) {
	alias = strings.TrimSpace(alias)
	primary = strings.TrimSpace(primary)
	if alias == "" || primary == "" {
		return
	}
	for _, old := range seedAliasRaw[alias] {
		if old == primary {
			return
		}
	}
	seedAliasRaw[alias] = append(seedAliasRaw[alias], primary)
}
