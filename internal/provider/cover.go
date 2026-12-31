// Package provider 适配外部歌词与平台数据源。
package provider

// 平台封面地址解析与图片下载。

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

const CoverEmbedMax = 12 << 20

func PlatformAlbumCoverURL(cfg *Runtime, meta model.Album) string {
	id := meta.PlatformID
	if id == "" {
		return ""
	}
	// 专辑元数据里存的是界面上的中文平台名（「网易云」「QQ音乐」），
	// 早期只认内部代号 netease/qq，导致平台封面回退几乎从不执行。
	// 归一化后到注册表里找平台，具体请求由平台文件自己实现。
	src := sourceByName(coverKind(meta.Source))
	if src == nil || src.Cover == nil {
		return ""
	}
	return src.Cover(cfg, id)
}

// coverKind 把各处的平台写法归一到内部代号（netease / qq …）：走注册表按
// name / 展示名 / 别名反查，认不出或该平台没有封面能力就返回空串
// （不去猜，避免拿错平台的 id 拼请求）。新增平台只需在平台文件里写 Aliases。
func coverKind(source string) string {
	src := SourceByAny(source)
	if src == nil || src.Cover == nil {
		return ""
	}
	return src.Name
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

// transportUsesProxy 判断这次请求在传输层是否真的会走代理（配置代理或
// HTTP(S)_PROXY 环境变量）。走代理时拨号目标是代理本身，不能套 dialChecked
// 的「拒绝内网目标」；返回 nil 或出错时标准库会直连，按直连处理。
func transportUsesProxy(tr *http.Transport, req *http.Request) bool {
	if tr == nil || tr.Proxy == nil {
		return false
	}
	u, err := tr.Proxy(req)
	return err == nil && u != nil
}

func FetchCoverImage(cfg *Runtime, u string) []byte {
	if u == "" {
		return nil
	}
	if err := CheckExternalURL(u); err != nil {
		return nil
	}
	// 封面是 1000px 级别的大图（1–3 MB），弱网/跨境代理下用接口的 8s 总超时
	// （含读 body）必然掐断，以前静默当「没有封面」。图片单独给 60s deadline，
	// 失败留日志，便于和「平台上确实没有封面」区分。
	ctx, cancel := context.WithTimeout(cfg.Context(), providerCoverTimeout)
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
	// 配置里没填代理不等于直连：HTTP_PROXY/HTTPS_PROXY 环境变量同样让
	// Transport 走代理，必须按这次请求实际问一次 Proxy 才能判断。
	if tr, ok := client.Transport.(*http.Transport); ok && !transportUsesProxy(tr, req) {
		tr = tr.Clone()
		preferIPv4 := isDialIPv4Transport(tr)
		if preferIPv4 {
			tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				return dialCheckedWithIPv4(ctx, network, addr, true)
			}
		} else {
			tr.DialContext = dialChecked
		}
		client.Transport = tr
		// 本次请求专用的克隆 Transport 用完立即清掉空闲连接，避免每次封面下载
		// 都留下独立连接池，长时间运行后累积空闲连接与读写协程。
		defer client.CloseIdleConnections()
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
	if !core.LooksLikeImage(b) {
		return nil
	}
	return b
}
