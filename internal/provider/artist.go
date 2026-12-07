package provider

// 网易云歌手搜索：只用于用户主动触发的别名建议。

import (
	"context"
	"encoding/json"
	"net/url"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

type neteaseArtist struct {
	ID        int      `json:"id"`
	Name      string   `json:"name"`
	Alias     []string `json:"alias"`
	Alia      []string `json:"alia"`
	AlbumSize int      `json:"albumSize"`
}

type neteaseArtistSearch struct {
	Result struct {
		Artists []neteaseArtist `json:"artists"`
	} `json:"result"`
}

// neteaseArtistLookup 必须由调用方透传 ctx（任务取消/请求超时），
// 这样「取消任务」能立刻中断在途的网易云请求。
func NeteaseArtistLookupCtx(ctx context.Context, cfg Obj, name string) (*neteaseArtist, error) {
	return neteaseArtistLookupCtx(ctx, cfg, name)
}

func neteaseArtistLookupCtx(ctx context.Context, cfg Obj, name string) (*neteaseArtist, error) {
	q := url.QueryEscape(name)
	href := "https://music.163.com/api/search/get/web?csrf_token=&s=" + q + "&type=100&offset=0&total=true&limit=5"
	cookie := ""
	if c, ok := cfg["cookies"].(Obj); ok {
		cookie = core.Str(c["netease"])
	}
	body, err := HttpGetCtx(ctx, cfg, href, map[string]string{
		"Referer": "https://music.163.com/",
		"Origin":  "https://music.163.com",
	}, cookie)
	if err != nil {
		return nil, err
	}
	var res neteaseArtistSearch
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, err
	}
	target := ArtistNormKeySafe(name)
	best := -1
	bestScore := 99
	for i, a := range res.Result.Artists {
		score := 99
		if ArtistNormKeySafe(a.Name) == target {
			score = 0
		} else {
			for _, alias := range append(append([]string{}, a.Alias...), a.Alia...) {
				if ArtistNormKeySafe(alias) == target {
					score = 1
					break
				}
			}
		}
		if score < bestScore || (score == bestScore && best >= 0 && a.AlbumSize > res.Result.Artists[best].AlbumSize) {
			best, bestScore = i, score
		}
	}
	if best < 0 {
		return nil, nil
	}
	return &res.Result.Artists[best], nil
}
