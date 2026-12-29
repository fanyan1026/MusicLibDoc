package provider

// 网易云检索与响应解析。
import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func parseNeteaseSongsCode(body []byte) ([]map[string]interface{}, int, error) {
	var res struct {
		Code   int `json:"code"`
		Result struct {
			Songs []map[string]interface{} `json:"songs"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, 0, err
	}
	if res.Code != 0 && res.Code != 200 {
		return nil, res.Code, fmt.Errorf("网易云搜索返回 code=%d", res.Code)
	}
	return res.Result.Songs, res.Code, nil
}

// parseNeteaseSongs 保留兼容签名：解析失败或业务码非成功都返回 nil。
func parseNeteaseSongs(body []byte) []map[string]interface{} {
	songs, _, err := parseNeteaseSongsCode(body)
	if err != nil {
		return nil
	}
	return songs
}

func neteaseQuery(cfg *Runtime, q string, n int) []map[string]interface{} {
	v := url.Values{}
	v.Set("s", q)
	v.Set("type", "1")
	v.Set("offset", "0")
	v.Set("limit", strconv.Itoa(n))
	v.Set("total", "true")
	var lastErr error
	body, err := NewClient(cfg).GetFirstOK(NeteaseURLs("/api/search/get/web?"+v.Encode()), NeteaseHeaders(),
		ProviderCookie(cfg, "netease"))
	if err == nil {
		songs, _, perr := parseNeteaseSongsCode(body)
		if perr == nil && len(songs) > 0 {
			return songs
		}
		lastErr = perr
	} else {
		lastErr = err
	}
	body2, err2 := NewClient(cfg).GetFirstOK(NeteaseURLs("/api/cloudsearch/pc?"+v.Encode()), NeteaseHeaders(),
		ProviderCookie(cfg, "netease"))
	if err2 != nil {
		lastErr = err2
	} else {
		songs, _, perr := parseNeteaseSongsCode(body2)
		if perr == nil {
			return songs
		}
		lastErr = perr
	}
	if lastErr != nil {
		diagErr(cfg, "netease", lastErr)
	}
	return nil
}
func SearchNetease(cfg *Runtime, track model.Track, limit int) []Candidate {
	if !ProviderOn(cfg, "netease") {
		return nil
	}
	n := limit
	if n < 8 {
		n = 8
	}
	var songs []map[string]interface{}
	seen := map[string]bool{}
	for i, tv := range titleVariantsFor(track) {
		if i > 0 {
			time.Sleep(150 * time.Millisecond)
		}
		q := strings.TrimSpace(tv + " " + track.Artist)
		for _, s := range neteaseQuery(cfg, q, n) {
			sid := core.Str(s["id"])
			if sid != "" && !seen[sid] {
				seen[sid] = true
				songs = append(songs, s)
			}
		}
		if len(songs) >= n {
			break
		}
	}
	var out []Candidate
	for i, s := range songs {
		if i >= n {
			break
		}
		dur := core.NumOr(s["duration"], 0)
		if dur == 0 {
			dur = core.NumOr(s["dt"], 0)
		}
		var artists []string
		if list, ok := s["artists"].([]interface{}); ok {
			for _, a := range list {
				if m, ok := a.(map[string]interface{}); ok {
					artists = append(artists, core.Str(m["name"]))
				}
			}
		} else if list, ok := s["ar"].([]interface{}); ok {
			for _, a := range list {
				if m, ok := a.(map[string]interface{}); ok {
					artists = append(artists, core.Str(m["name"]))
				}
			}
		}
		album := ""
		if m, ok := s["album"].(map[string]interface{}); ok {
			album = core.Str(m["name"])
		} else if m, ok := s["al"].(map[string]interface{}); ok {
			album = core.Str(m["name"])
		}
		out = append(out, Candidate{Source: LabelNetease, ID: core.Str(s["id"]), Title: core.Str(s["name"]),
			Artist: strings.Join(artists, "/"), Album: album, Duration: dur / 1000.0, HasSync: true})
	}
	return out
}
