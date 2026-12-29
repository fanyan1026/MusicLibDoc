package provider

// QQ 音乐检索入口：smartbox 优先、旧接口兜底与候选转换。
import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func QqSmartboxItems(cfg *Runtime, key string, limit int) []Candidate {
	if strings.TrimSpace(key) == "" {
		return nil
	}
	body, err := NewClient(cfg).Get(QQSmartbox+"?"+QqBaseQuery(cfg, key).Encode(), QqHeaders(),
		ProviderCookie(cfg, "qq"))
	if err != nil {
		diagErr(cfg, "qq", err)
		return nil
	}
	var res struct {
		Data struct {
			Song struct {
				Itemlist []struct {
					Mid    string      `json:"mid"`
					ID     json.Number `json:"id"`
					Name   string      `json:"name"`
					Singer string      `json:"singer"`
				} `json:"itemlist"`
			} `json:"song"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &res) != nil {
		diagDetail(cfg, "qq", "搜索接口返回的 JSON 无法解析")
		return nil
	}
	var out []Candidate
	seen := map[string]bool{}
	for _, it := range res.Data.Song.Itemlist {
		// 按已保留的条数截断，而不是原始下标：前面有空 id 或重复项时
		// 后面的有效候选仍要补进来，最终条数才能达到 limit。
		if len(out) >= limit {
			break
		}
		id := it.Mid
		if id == "" {
			id = it.ID.String()
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, Candidate{Source: LabelQQ, ID: id, Title: it.Name,
			Artist: it.Singer, HasSync: true})
	}
	return out
}
func qqLegacySearchQuery(track map[string]any, limit int) url.Values {
	q := url.Values{}
	q.Set("ct", "24")
	q.Set("qqmusic_ver", "1298")
	q.Set("new_json", "1")
	q.Set("remoteplace", "txt.yqq.song")
	q.Set("t", "0")
	q.Set("aggr", "1")
	q.Set("cr", "1")
	q.Set("catZhida", "1")
	q.Set("lossless", "0")
	q.Set("flag_qc", "0")
	q.Set("p", "1")
	q.Set("n", strconv.Itoa(limit))
	q.Set("w", strings.TrimSpace(core.Str(track["title"])+" "+core.Str(track["artist"])))
	q.Set("format", "json")
	q.Set("g_tk", "5381")
	q.Set("platform", "yqq")
	q.Set("needNewCode", "0")
	q.Set("loginUin", "0")
	q.Set("hostUin", "0")
	q.Set("inCharset", "utf8")
	q.Set("outCharset", "utf-8")
	q.Set("notice", "0")
	return q
}

type qqLegacySong struct {
	SongMid   string      `json:"songmid"`
	SongID    json.Number `json:"songid"`
	SongName  string      `json:"songname"`
	AlbumName string      `json:"albumname"`
	Interval  float64     `json:"interval"`
	Singer    []struct {
		Name string `json:"name"`
	} `json:"singer"`
}

func qqLegacySearchCandidates(list []qqLegacySong, limit int) []Candidate {
	var out []Candidate
	for i, s := range list {
		if i >= limit {
			break
		}
		id := s.SongMid
		if id == "" {
			id = s.SongID.String()
		}
		var names []string
		for _, x := range s.Singer {
			names = append(names, x.Name)
		}
		out = append(out, Candidate{Source: LabelQQ, ID: id, Title: s.SongName,
			Artist: strings.Join(names, "/"), Album: s.AlbumName, Duration: s.Interval, HasSync: true})
	}
	return out
}

func qqLegacySearch(cfg *Runtime, track map[string]any, limit int) []Candidate {
	body, err := NewClient(cfg).Get(qqLegacySoso+"?"+qqLegacySearchQuery(track, limit).Encode(),
		QqHeaders(), ProviderCookie(cfg, "qq"))
	if err != nil {
		diagErr(cfg, "qq", err)
		return nil
	}
	var res struct {
		Data struct {
			Song struct {
				List []qqLegacySong `json:"list"`
			} `json:"song"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &res) != nil {
		diagDetail(cfg, "qq", "备用搜索接口返回的 JSON 无法解析")
		return nil
	}
	return qqLegacySearchCandidates(res.Data.Song.List, limit)
}

func SearchQQ(cfg *Runtime, track map[string]any, limit int) []Candidate {
	if !ProviderOn(cfg, "qq") {
		return nil
	}
	var queries []string
	if b := strings.TrimSpace(core.Str(track["title"]) + " " + core.Str(track["artist"])); b != "" {
		queries = append(queries, b)
	}
	if t := core.Str(track["title"]); t != "" {
		queries = append(queries, t)
	}
	if a, ar := core.Str(track["album"]), core.Str(track["artist"]); a != "" && ar != "" {
		queries = append(queries, strings.TrimSpace(a+" "+ar))
	}
	for _, key := range queries {
		if out := QqSmartboxItems(cfg, key, limit); len(out) > 0 {
			return out
		}
	}
	if out := qqLegacySearch(cfg, track, limit); len(out) > 0 {
		return out
	}
	return nil
}

// 这些入口是可替换变量而不是常量：单测需要把它们指到本地测试服务器，
