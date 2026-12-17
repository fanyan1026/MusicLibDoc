package provider

// MusicBrainz 歌手地区查询。
//
// 只用于判定「分类层」（华语 / 欧美 / 日韩 …），不参与歌词、专辑匹配，
// 也不参与决定文件路径——路径永远只由标签 + 模板决定。
//
// MusicBrainz 公共接口要求提供能联系到使用者的 User-Agent，并限制约 1 次/秒。
// 请求节流由 HttpGetCtx 的 throttleHost 统一处理，这里只负责拼查询与校验结果。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// MBArtistHit 是搜索结果里的一条艺人记录。
type MBArtistHit struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Country string `json:"country"`
	Gender  string `json:"gender"` // male / female / non-binary / agender …
	Type    string `json:"type"`   // Person / Group / Orchestra …
	Area    struct {
		Name string `json:"name"`
	} `json:"area"`
	// 搜索接口会带别名；例如中文名、英文名或艺人常用马甲，只按主名匹配会漏掉。
	Aliases []struct {
		Name string `json:"name"`
	} `json:"aliases"`
	Score int `json:"score"`
}

// MBArtistInfo 是一个艺人的识别结果。地区与性别/类型来自同一次查询，
// 分开查会把 MusicBrainz 的限速（约 1 次/秒）白白多花一倍。
type MBArtistInfo struct {
	Country string // ISO 3166-1 国家码，可能为空
	Area    string // 地区名，如 United Kingdom
	Gender  string // male / female / 其他
	Type    string // Person / Group
}

type mbSearch struct {
	Artists []MBArtistHit `json:"artists"`
}

// MusicBrainzArtistCtx 查一个艺人的国家与地区（兼容旧调用）。
func MusicBrainzArtistCtx(ctx context.Context, cfg Obj, name string) (string, string, error) {
	info, err := MusicBrainzArtistInfoCtx(ctx, cfg, name)
	return info.Country, info.Area, err
}

// luceneEscape 转义 Lucene 查询语法里的保留字符。艺人名里出现 & | ( ) : " 等
// 符号时（如 "AC/DC"、"Simon & Garfunkel"），不转义会被解析成布尔/字段语法，
// 轻则查不到，重则整条查询报错被当成「查询失败」。
func luceneEscape(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 8)
	for _, r := range s {
		switch r {
		case '\\', '"', '+', '-', '!', '(', ')', '{', '}', '[', ']', '^', '~', '*', '?', ':', '/', '&', '|':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// MusicBrainzArtistInfoCtx 查一个艺人的国家、地区、性别与类型。
//
// 返回国家码（ISO 3166-1 alpha-2，可能为空）、地区名（如 United Kingdom）、
// gender（male / female / …）与 type（Person / Group）。
// 采信顺序：主名或别名归一后完全一致；都找不到时，才接受高分结果
// （score ≥ 95，且必须带国家码），避免搜索接口因中文括号、大小写等写法差异
// 返回了同名艺人却被直接丢弃。
func MusicBrainzArtistInfoCtx(ctx context.Context, cfg Obj, name string) (MBArtistInfo, error) {
	var res MBArtistInfo
	name = strings.TrimSpace(name)
	if name == "" {
		return res, errors.New("艺人名为空")
	}
	q := url.QueryEscape(`artist:"` + luceneEscape(name) + `"`)
	href := MusicBrainzWSBase + "/artist/?query=" + q + "&fmt=json&limit=5"
	ua := fmt.Sprintf("MusicLibDoc/%s (%s)", core.Version, ProjectURL)
	body, err := HttpGetCtx(ctx, cfg, href, map[string]string{"User-Agent": ua}, "")
	if err != nil {
		return res, err
	}
	var search mbSearch
	if err := json.Unmarshal(body, &search); err != nil {
		return res, err
	}
	target := ArtistNormKeySafe(name)
	if target == "" {
		return res, nil
	}
	return pickMBArtist(search.Artists, target), nil
}

// pickMBArtist 按「主名精确 → 别名精确 → 高分且带国家码」的优先级选结果。
func pickMBArtist(artists []MBArtistHit, target string) MBArtistInfo {
	fill := func(a MBArtistHit) MBArtistInfo {
		return MBArtistInfo{
			Country: strings.ToUpper(strings.TrimSpace(a.Country)),
			Area:    strings.TrimSpace(a.Area.Name),
			Gender:  strings.ToLower(strings.TrimSpace(a.Gender)),
			Type:    strings.TrimSpace(a.Type),
		}
	}
	var exact, aliasHit, best *MBArtistInfo
	bestScore := 0
	for _, a := range artists {
		info := fill(a)
		if ArtistNormKeySafe(a.Name) == target {
			if info.Country != "" {
				return info
			}
			if exact == nil {
				cp := info
				exact = &cp
			}
			continue
		}
		aliasMatch := false
		for _, al := range a.Aliases {
			if ArtistNormKeySafe(al.Name) == target {
				aliasMatch = true
				break
			}
		}
		if aliasMatch {
			if info.Country != "" {
				return info
			}
			if aliasHit == nil {
				cp := info
				aliasHit = &cp
			}
			continue
		}
		if info.Country != "" && a.Score >= 95 && a.Score > bestScore {
			bestScore = a.Score
			cp := info
			best = &cp
		}
	}
	if aliasHit != nil {
		return *aliasHit
	}
	if exact != nil {
		return *exact
	}
	if best != nil {
		return *best
	}
	return MBArtistInfo{}
}
