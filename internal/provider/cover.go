package provider

// 平台封面地址解析与图片下载。

import (
	"encoding/json"
	"net/url"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

const coverEmbedMax = 12 << 20

func platformAlbumCoverURL(cfg Obj, meta Obj) string {
	source := core.Str(meta["source"])
	id := core.Str(meta["id"])
	if id == "" {
		return ""
	}
	switch source {
	case "netease":
		return neteaseCoverURL(cfg, id)
	case "qq":
		return qqCoverURL(cfg, id)
	}
	return ""
}

func neteaseCoverURL(cfg Obj, albumID string) string {
	for _, u := range neteaseURLs("/api/v1/album/" + albumID) {
		body, err := httpGet(cfg, u, neteaseHeaders(), providerCookie(cfg, "netease"))
		if err != nil {
			continue
		}
		var raw map[string]interface{}
		if json.Unmarshal(body, &raw) != nil {
			continue
		}
		if al, _ := raw["album"].(map[string]interface{}); al != nil {
			if s := strings.TrimSpace(core.Str(al["picUrl"])); s != "" {
				return strings.Replace(s, "http://", "https://", 1)
			}
		}
	}
	return ""
}

func qqCoverURL(cfg Obj, albumMid string) string {
	q := url.Values{}
	q.Set("albummid", albumMid)
	q.Set("format", "json")
	q.Set("platform", "yqq")
	q.Set("g_tk", "5381")
	q.Set("uin", qqLoginUin(cfg))
	q.Set("loginUin", qqLoginUin(cfg))
	q.Set("hostUin", "0")
	q.Set("inCharset", "utf8")
	q.Set("outCharset", "utf-8")
	body, err := httpGet(cfg, "https://c.y.qq.com/v8/fcg-bin/fcg_v8_album_info_cp.fcg?"+q.Encode(),
		qqHeaders(), providerCookie(cfg, "qq"))
	if err != nil {
		return ""
	}
	var raw map[string]interface{}
	if json.Unmarshal(body, &raw) != nil {
		return ""
	}
	d, _ := raw["data"].(map[string]interface{})
	if d == nil {
		return ""
	}
	for _, k := range []string{"photo", "front_pic", "frontPic", "cover", "pic"} {
		if s := strings.TrimSpace(core.Str(d[k])); s != "" {
			return strings.Replace(s, "http://", "https://", 1)
		}
	}
	return ""
}

func fetchCoverImage(cfg Obj, u string) []byte {
	if u == "" {
		return nil
	}
	b, err := httpGet(cfg, u, map[string]string{"User-Agent": "MusicLibDoc/2.2"}, "")
	if err != nil || len(b) == 0 || len(b) > coverEmbedMax {
		return nil
	}
	if !looksLikeImage(b) {
		return nil
	}
	return b
}

func looksLikeImage(b []byte) bool {
	if len(b) < 4 {
		return false
	}
	if string(b[:3]) == "\xff\xd8\xff" { // JPEG
		return true
	}
	if len(b) > 8 && string(b[1:4]) == "PNG" { // PNG
		return true
	}
	if string(b[:4]) == "GIF8" { // GIF
		return true
	}
	if len(b) > 12 && string(b[8:12]) == "WEBP" { // WEBP
		return true
	}
	return false
}
