package organize

// 地区映射：内置国家分组、别名对齐、按目录结构修正分类。
import (
	"os"
	"strings"
	"time"
)

// builtinCodeGroups 是程序内置的「国家码 → 标准类别」口径。
var builtinCodeGroups = map[string]string{}

func init() {
	west := []string{
		// 俄罗斯 / 澳洲
		"RU", "AU", "NZ",
		// 中东
		"TR", "IL", "SA", "AE", "QA", "KW", "BH", "OM", "JO", "LB", "IQ", "IR", "EG", "MA", "DZ", "TN",
		// 拉美
		"BR", "MX", "AR", "CL", "CO", "PE", "VE", "UY", "EC", "BO", "PY", "CR", "CU", "DO", "PA",
		"GT", "SV", "HN", "NI", "TT",
	}
	for _, c := range west {
		builtinCodeGroups[c] = "欧美"
	}
}

// CategoryForArtistRegion 给艺人定类。
//
// 中文名优先归华语：只要名字是汉字（日本假名 / 韩文会优先判成 kana / hangul），
// 即使 MusicBrainz 返回的国家码是海外或为空，也优先落到「华语」，
// 避免「乔浚丞&王宇佳Leto」「Vicetone & William feat. 黄霄云」这类合作名
// 或海外华人歌手被分到欧美/兜底。日韩（JP/KR/KP）仍按国家码走日韩。
// 多语种地区（新马泰等）的非汉字名继续走兜底。
// name 应当是展示用的原始艺人名，不能用归一化后的 key（会丢掉汉字）。
func CategoryForArtistRegion(name, code string, m map[string]string, def string) string {
	up := strings.ToUpper(strings.TrimSpace(code))
	if detectScript(name) == "han" && up != "JP" && up != "KR" && up != "KP" {
		return chineseCategoryDir(m)
	}
	if MultiLanguageRegion(up) {
		return def
	}
	return CategoryForCountry(up, m, def)
}

// multiLanguageRegions 是「本地也出中文歌手」的国家/地区：新加坡、马来西亚、
// 印尼、泰国、菲律宾、越南、缅甸、柬埔寨、老挝、文莱。这些地方不能按国家一刀切，
// 要按歌手名字形再判：汉字名算华语，其余按兜底。
var multiLanguageRegions = map[string]bool{
	"SG": true, "MY": true, "ID": true, "TH": true, "PH": true,
	"VN": true, "MM": true, "KH": true, "LA": true, "BN": true,
}

// MultiLanguageRegion 报告这个国家码是否属于「多语种、需按字形再判」的地区。
func MultiLanguageRegion(code string) bool {
	return multiLanguageRegions[strings.ToUpper(strings.TrimSpace(code))]
}

// chineseCategoryDir 返回「华语」这一类在库里的真实目录名。
func chineseCategoryDir(m map[string]string) string {
	if dir, ok := m["CN"]; ok && dir != "" {
		return dir
	}
	return "华语"
}
func usesCategory(m map[string]string, cat string) bool {
	for _, v := range m {
		if v == cat {
			return true
		}
	}
	return false
}

// MergeCachedRegions 把缓存里已识别的地区补进「艺人 → 分类」映射。
//
// 库里已有目录的映射优先：同一艺人在库里已经有分类目录时，不去改它。
// 这样用户手工调整过的分类不会被联网结果覆盖。
// useSplit 决定某个分类要不要细分（nil 表示细分层不可用）。
func MergeCachedRegions(regions map[string]string, cache map[string]RegionEntry, m map[string]string, def string, sp RegionSplit, useSplit func(cat string) bool) {
	for key, e := range cache {
		if _, exists := regions[key]; exists {
			continue
		}
		var cat string
		if MultiLanguageRegion(e.Code) {
			// 缓存键是归一化后的写法（英文名会变成 ericmoo），不能拿它判字形：
			// 巫启贤这类「中文主名 + 英文别名」会被误判成 latin。优先用展示名，
			// 没有展示名时才退回 key。
			name := strings.TrimSpace(e.Name)
			if name == "" {
				name = key
			}
			cat = CategoryForArtistRegion(name, e.Code, m, def)
		} else {
			cat = CategoryForCountry(e.Code, m, def)
		}
		if cat == "" {
			continue
		}
		if useSplit == nil || !useSplit(cat) {
			regions[key] = cat
			continue
		}
		regions[key] = JoinCategory(cat, SubDirForEntry(e, sp))
	}
}

// regionAliases 是「标准分类名 → 库里实际可能叫的名字」。
//
// 同一个意思各家库叫法不同：华语 / 中文歌手 / 国语，日韩 / 日本韩国，欧美 / 西方。
// 映射表里写的是标准名，落到路径时再对齐成你库里用的那个目录名。
var regionAliases = map[string][]string{
	"华语": {"华语", "中文歌手", "中文", "国语", "华语歌手", "华语音乐"},
	"日韩": {"日韩", "日韩歌手", "日韩音乐"},
	// 日本/韩国单独成条目：只服务各自的语种，不再让「日韩」在两者里
	// 按 ReadDir 顺序挑第一个，否则韩国歌手会被搬进日本目录。
	"日本": {"日本", "日本歌手"},
	"韩国": {"韩国", "韩国歌手"},
	"欧美": {"欧美", "西方", "欧美歌手", "西乐", "外文", "其他"},
}

// AlignRegionMap 把「国家码 → 分类目录」里的标准名，换成库里真正在用的目录名；
// 没配兜底目录时，用库里已有的「欧美」类目录兜底（因为剩下的是剩下的）。
//
// 例：库里只有「华语 / 欧美 / 日韩」三类，映射写 CN→华语 会原样命中；
// 库里叫「中文歌手」时，CN→华语 会被改成 CN→中文歌手，不会新建一个「华语」。
// 库里压根没有某一类（比如没有「欧美」目录）时不动它——那说明确实要新建。
func AlignRegionMap(root string, m map[string]string, def string) (map[string]string, string) {
	stdToDir := map[string]string{}
	if ents, err := os.ReadDir(root); err == nil {
		for _, e := range ents {
			if !e.IsDir() {
				continue
			}
			name := strings.TrimSpace(e.Name())
			if name == "" {
				continue
			}
			for std, aliases := range regionAliases {
				if _, done := stdToDir[std]; done {
					continue
				}
				for _, a := range aliases {
					if normArtistKey(name) == normArtistKey(a) {
						stdToDir[std] = name
						break
					}
				}
			}
		}
	}
	if len(stdToDir) == 0 {
		return m, def
	}
	jpDir, jpOK := stdToDir["日本"]
	krDir, krOK := stdToDir["韩国"]
	out := make(map[string]string, len(m))
	for k, v := range m {
		// 日韩分开建目录时按国家码选目录：JP 只认「日本」，KR/KP 只认
		// 「韩国」，两边都存在时也不会串。
		if v == "日韩" {
			switch strings.ToUpper(strings.TrimSpace(k)) {
			case "JP":
				if jpOK {
					out[k] = jpDir
					continue
				}
			case "KR", "KP":
				if krOK {
					out[k] = krDir
					continue
				}
			}
		}
		if d, ok := stdToDir[v]; ok {
			out[k] = d
		} else {
			out[k] = v
		}
	}
	if def != "" {
		if d, ok := stdToDir[def]; ok {
			def = d
		}
	} else if d, ok := stdToDir["欧美"]; ok {
		// 三类库里「其余都是欧美」，指定兜底才算真的分得进去。
		def = d
	}
	return out, def
}

// RegionStamp 是给前端看的「识别于」时间。
func RegionStamp() int64 { return time.Now().Unix() }

// ---- 地区层下面的「性别 / 组合」细分 ----
//
// 库结构常见两种：平的三层（华语 / 周杰伦 / 专辑）和细的四层
// （华语 / 男歌手 / 周杰伦 / 专辑）。这里只解决「库里没有的新艺人」该落到哪，
// 库里已有的目录一律以库里为准——用户挪过、改过的目录不该被规则拉回来。
