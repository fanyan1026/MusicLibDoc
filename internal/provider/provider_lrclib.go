package provider

// LRCLIB：候选构造与检索（境外源，放最后兜底）。
import (
	"encoding/json"
	"net/url"
	"strconv"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func LrclibUA(cfg Obj) string {
	lr, _ := cfg["lrclib"].(Obj)
	if lr != nil {
		if c := core.Str(lr["contact"]); c != "" {
			return "MusicLibDoc/2.0 (" + c + ")"
		}
	}
	return "MusicLibDoc/2.0"
}

// LrclibAppID 返回 App-Id 请求头：设置里清空时仍用产品内置标识，
// 保证每个安装都带上可识别的应用名，而不是默认空值。
func LrclibAppID(cfg Obj) string {
	lr, _ := cfg["lrclib"].(Obj)
	if lr != nil {
		if id := core.Str(lr["app_id"]); id != "" {
			return id
		}
	}
	return "MusicLibDoc"
}
func lrclibItem(it map[string]interface{}) Candidate {
	return Candidate{
		Source: LabelLRCLIB, ID: core.Str(it["id"]), Title: core.Str(it["trackName"]),
		Artist: core.Str(it["artistName"]), Album: core.Str(it["albumName"]),
		Duration: core.NumOr(it["duration"], 0), Text: core.Str(it["syncedLyrics"]),
		HasSync: core.Str(it["syncedLyrics"]) != "",
	}
}
func lrclibDuration(track Obj) string {
	d := core.NumOr(track["duration"], 0)
	if d < 1 || d > 3600 {
		return ""
	}
	return strconv.Itoa(int(core.MathRound(d, 0)))
}
func searchLRCLIB(cfg Obj, track Obj, limit int) []Candidate {
	base := LRCLIBAPIBase
	hdrs := map[string]string{"User-Agent": LrclibUA(cfg), "App-Id": LrclibAppID(cfg)}
	dur := lrclibDuration(track)
	variants := core.TitleVariants(track)
	for i := len(variants) - 1; i >= 0; i-- {
		q := url.Values{}
		q.Set("track_name", variants[i])
		if a := core.Str(track["artist"]); a != "" {
			q.Set("artist_name", a)
		}
		if al := core.Str(track["album"]); al != "" {
			q.Set("album_name", al)
		}
		if dur != "" {
			q.Set("duration", dur)
		}
		body, err := NewClient(cfg).Get(base+"get?"+q.Encode(), hdrs, "")
		if err != nil {
			diagErr(cfg, "LRCLIB", err)
			continue
		}
		var it map[string]interface{}
		if err := json.Unmarshal(body, &it); err != nil {
			diagErr(cfg, "LRCLIB", err)
			continue
		}
		if core.Str(it["syncedLyrics"]) != "" {
			return []Candidate{lrclibItem(it)}
		}
	}
	q2 := url.Values{}
	if t := core.Str(track["title"]); t != "" {
		q2.Set("track_name", t)
	}
	if a := core.Str(track["artist"]); a != "" {
		q2.Set("artist_name", a)
	}
	body, err := NewClient(cfg).Get(base+"search?"+q2.Encode(), hdrs, "")
	if err != nil {
		store.Logf("WARN", "LRCLIB lookup failed: "+err.Error())
		diagErr(cfg, "LRCLIB", err)
		return nil
	}
	var items []map[string]interface{}
	if err := json.Unmarshal(body, &items); err != nil {
		diagErr(cfg, "LRCLIB", err)
		return nil
	}
	var out []Candidate
	for i, it := range items {
		if i >= limit {
			break
		}
		out = append(out, lrclibItem(it))
	}
	return out
}

// lrclibSource 只需检索：LRCLIB 的候选把 syncedLyrics 一起带回来了，
// 所以 Lyric 留空，EnsureLyricEx 会直接返回候选自带的正文，不再多发一次请求。
// 它也没有专辑封面接口与 Cookie，Cover / Health 一并留空。
var lrclibSource = &Source{
	Name:         "lrclib",
	Label:        LabelLRCLIB,
	Aliases:      []string{"lrclib.net"},
	NeedsContact: true,
	Priority:     6, // 唯一能保证「正文随候选带回」的源，排最前兜底
	On:           func(cfg Obj) bool { return ProviderOn(cfg, "lrclib") },
	Advice: func(cfg Obj) (string, string, string) {
		if lr, ok := cfg["lrclib"].(Obj); ok && core.Str(lr["contact"]) != "" {
			return "ok", "", ""
		}
		return "warn", "LRCLIB 对匿名客户端限流较严，建议在「歌词选项」填联系邮箱；遇到 429 或提示受限时尤其需要",
			"source_lrclib_contact_missing"
	},
	Search: searchLRCLIB,
}
