package provider

// 平台封面地址解析与图片下载。

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

const CoverEmbedMax = 12 << 20

func PlatformAlbumCoverURL(cfg Obj, meta Obj) string {
	id := core.Str(meta["id"])
	if id == "" {
		return ""
	}
	// 专辑元数据里存的是界面上的中文平台名（「网易云」「QQ音乐」），
	// 早期只认内部代号 netease/qq，导致平台封面回退几乎从不执行。
	switch coverKind(core.Str(meta["source"])) {
	case "netease":
		return neteaseCoverURL(cfg, id)
	case "qq":
		return qqCoverURL(cfg, id)
	}
	return ""
}

// coverKind 把各处的平台写法归一到内部代号：netease / qq，
// 认不出就返回空串（不去猜，避免拿错平台的 id 拼请求）。
func coverKind(source string) string {
	s := strings.ToLower(strings.TrimSpace(source))
	switch {
	case s == "netease" || s == "网易云" || s == "网易云音乐":
		return "netease"
	case s == "qq" || s == "qq音乐" || s == "qqmusic" || s == "qq music":
		return "qq"
	}
	return ""
}

func neteaseCoverURL(cfg Obj, albumID string) string {
	for _, u := range NeteaseURLs("/api/v1/album/" + albumID) {
		body, err := HttpGet(cfg, u, NeteaseHeaders(), ProviderCookie(cfg, "netease"))
		if err != nil {
			continue
		}
		var raw map[string]interface{}
		if json.Unmarshal(body, &raw) != nil {
			continue
		}
		if al, _ := raw["album"].(map[string]interface{}); al != nil {
			if s := strings.TrimSpace(core.Str(al["picUrl"])); s != "" {
				return normalizeImgURL(s)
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
	q.Set("uin", QqLoginUin(cfg))
	q.Set("loginUin", QqLoginUin(cfg))
	q.Set("hostUin", "0")
	q.Set("inCharset", "utf8")
	q.Set("outCharset", "utf-8")
	body, err := HttpGet(cfg, QQAlbumInfoURL+"?"+q.Encode(),
		QqHeaders(), ProviderCookie(cfg, "qq"))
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
			return normalizeImgURL(s)
		}
	}
	return ""
}

// normalizeImgURL 统一平台图片地址：补协议、尽量走 https。
// 有的接口返回 //host/path 这种协议相对地址，直接交给 http.NewRequest 会失败。
func normalizeImgURL(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "//") {
		return "https:" + s
	}
	if strings.HasPrefix(s, "http://") {
		return "https://" + strings.TrimPrefix(s, "http://")
	}
	return s
}

func FetchCoverImage(cfg Obj, u string) []byte {
	if u == "" {
		return nil
	}
	if err := CheckExternalURL(u); err != nil {
		return nil
	}
	// 封面是 1000px 级别的大图（1–3 MB），弱网/跨境代理下用接口的 8s 总超时
	// （含读 body）必然掐断，以前静默当「没有封面」。图片单独给 60s deadline，
	// 失败留日志，便于和「平台上确实没有封面」区分。
	ctx, cancel := context.WithTimeout(ctxOf(cfg), providerCoverTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "MusicLibDoc/2.2")
	req.Header.Set("Accept", "image/*,*/*;q=0.8")
	client := *ProviderClient(cfg)
	// 接口客户端带 8s 总超时（连接+读 body）；图片改由上面的 60s ctx 控制。
	client.Timeout = 0
	// 重定向的每一跳都要重新校验：首跳是公网、302 到内网一样是 SSRF。
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("封面地址重定向过多")
		}
		return CheckExternalURL(next.URL.String())
	}
	// 直连时把拨号也换成「解析 + 校验 + 连同一批地址」，避免校验与实际拨号
	// 分离造成的 DNS rebinding。走代理时目标地址由代理解析，这里不能替换
	// DialContext（拨号目标是代理本身，可能是本机/内网），只能靠逐跳校验。
	if netCfg, ok := cfg["net"].(Obj); !ok || strings.TrimSpace(core.Str(netCfg["proxy"])) == "" {
		if tr, ok := client.Transport.(*http.Transport); ok {
			tr = tr.Clone()
			tr.DialContext = dialChecked
			client.Transport = tr
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		store.Logf("WARN", "Cover download failed ("+u+"): "+err.Error())
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		store.Logf("WARN", "Cover download returned HTTP "+resp.Status+" ("+u+")")
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, CoverEmbedMax+1))
	if err != nil {
		store.Logf("WARN", "Failed to read the cover ("+u+"): "+err.Error())
		return nil
	}
	if len(b) == 0 || len(b) > CoverEmbedMax {
		return nil
	}
	if !LooksLikeImage(b) {
		return nil
	}
	return b
}

func LooksLikeImage(b []byte) bool {
	return core.LooksLikeImage(b)
}
