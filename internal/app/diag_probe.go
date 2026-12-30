package app

// 诊断探测用例：平台 Cookie 体检与歌词源网络连通性探测。
// HTTP 只负责方法限制、权限与响应映射。

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type CookieCheckItem struct {
	State         string         `json:"state"`
	Message       string         `json:"message"`
	TS            int64          `json:"ts"`
	MessageCode   string         `json:"message_code"`
	MessageParams map[string]any `json:"message_params"`
}

// CookieCheck 按注册表体检所有带 Cookie 的平台；空覆盖值表示沿用已保存的 Cookie。
func (s *DiagService) CookieCheck(ctx context.Context, overrides map[string]any) map[string]CookieCheckItem {
	cfg := provider.NewRuntime(store.LoadConfigSnapshot()).WithContext(ctx)
	now := time.Now().Unix()
	out := map[string]CookieCheckItem{}
	for _, src := range provider.Sources() {
		if src.CookieKey == "" {
			continue
		}
		cookie := provider.ProviderCookie(cfg, src.CookieKey)
		// 只有显式粘贴了新 Cookie 才覆盖；空串表示「沿用已保存的 Cookie」。
		// 保存后前端输入框出于安全不回显明文，若把空串当成覆盖值，重新打开
		// 设置页的自动检测就会误报「未填写」，让人以为 Cookie 没保存上。
		if v, ok := overrides[src.CookieKey]; ok {
			if str := strings.TrimSpace(core.Str(v)); str != "" {
				cookie = str
			}
		}
		h, _ := provider.CookieHealthFor(cfg, src.Name, cookie)
		out[src.Name] = CookieCheckItem{State: h.State, Message: h.Message, TS: now,
			MessageCode: h.Code, MessageParams: h.Params}
	}
	return out
}

type NetProbeCell struct {
	OK  bool   `json:"ok"`
	MS  int64  `json:"ms"`
	Err string `json:"err,omitempty"`
}

type NetProbeRow struct {
	Host string        `json:"host"`
	IPv4 []interface{} `json:"ipv4"`
	TCP4 NetProbeCell  `json:"tcp4"`
	TLS4 NetProbeCell  `json:"tls4"`
	TCP6 any           `json:"tcp6"`
	HTTP NetProbeCell  `json:"http"`
}

type NetProbeVerdictParams struct {
	OK    int `json:"ok"`
	Total int `json:"total"`
}

type NetProbeResponse struct {
	Rows          []NetProbeRow         `json:"rows"`
	Verdict       string                `json:"verdict"`
	VerdictCode   string                `json:"verdict_code"`
	VerdictParams NetProbeVerdictParams `json:"verdict_params"`
}

const netProbeDialTimeout = 4 * time.Second

// NetProbe 对给定歌词源主机逐个发起 TCP 连通性探测并给出结论。
func (s *DiagService) NetProbe(hosts []string) NetProbeResponse {
	var rows []NetProbeRow
	okCount := 0
	for _, h := range hosts {
		start := time.Now()
		conn, err := net.DialTimeout("tcp", h, netProbeDialTimeout)
		ms := time.Since(start).Milliseconds()
		cell := NetProbeCell{OK: err == nil, MS: ms}
		if err != nil {
			cell.Err = err.Error()
		} else {
			okCount++
			_ = conn.Close() // 探测连接已建立，关闭失败不影响连通性结论
		}
		rows = append(rows, NetProbeRow{Host: h, IPv4: []interface{}{}, TCP4: cell,
			TLS4: cell, TCP6: nil, HTTP: cell})
	}
	verdict := "所有歌词源都连不上，检查 NAS 的出网 / DNS / 代理设置"
	verdictCode := "netprobe_all_down"
	if okCount == len(hosts) {
		verdict = "所有歌词源都能直连，歌词检索应该没问题"
		verdictCode = "netprobe_all_ok"
	} else if okCount > 0 {
		verdict = fmt.Sprintf("%d/%d 个源可连通，失败的源会在检索时被跳过", okCount, len(hosts))
		verdictCode = "netprobe_partial"
	}
	return NetProbeResponse{Rows: rows, Verdict: verdict, VerdictCode: verdictCode,
		VerdictParams: NetProbeVerdictParams{OK: okCount, Total: len(hosts)}}
}
