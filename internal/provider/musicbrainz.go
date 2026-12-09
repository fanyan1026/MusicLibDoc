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
// 只有「归一后名字完全一致」的结果才采信：MusicBrainz 的模糊搜索会把
// 周杰伦 匹配到同名的其他实体，这种宁可返回空也不猜。
func MusicBrainzArtistInfoCtx(ctx context.Context, cfg Obj, name string) (MBArtistInfo, error) {
	var res MBArtistInfo
	name = strings.TrimSpace(name)
	if name == "" {
		return res, errors.New("艺人名为空")
	}
	q := url.QueryEscape(`artist:"` + luceneEscape(name) + `"`)
	href := "https://musicbrainz.org/ws/2/artist/?query=" + q + "&fmt=json&limit=3"
	ua := fmt.Sprintf("MusicLibDoc/%s (https://github.com/fanyan1026/MusicLibDoc)", core.Version)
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
	for _, a := range search.Artists {
		if ArtistNormKeySafe(a.Name) != target {
			continue
		}
		res.Country = strings.ToUpper(strings.TrimSpace(a.Country))
		res.Area = strings.TrimSpace(a.Area.Name)
		res.Gender = strings.ToLower(strings.TrimSpace(a.Gender))
		res.Type = strings.TrimSpace(a.Type)
		return res, nil
	}
	return res, nil
}
