package httpapi

// 平台状态页：平台清单、开关状态、可选连通性探测。
// 一切平台差异都来自 provider 注册表，这里不写任何平台名分支。

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func (s *Server) handleSources(w http.ResponseWriter, r *http.Request) {
	cfg := store.LoadConfig()
	src := core.Obj{}
	// 平台清单、展示名、配置建议全部来自注册表，这里不再逐个平台写分支：
	// 新增平台时状态页会自动多一行，「需填联系邮箱」这类提醒由平台自己声明。
	for _, s := range provider.Sources() {
		state, msg, msgCode := "ok", "", ""
		if !provider.ProviderOn(cfg, s.Name) {
			state, msg, msgCode = "warn", "已在设置里关闭", "source_disabled"
		} else if s.Advice != nil {
			state, msg, msgCode = s.Advice(cfg)
		}
		src[s.Name] = core.Obj{"state": state, "message": msg, "message_code": msgCode,
			"ts": time.Now().Unix(), "label": s.Label}
	}
	// list 是给前端渲染平台开关 / Cookie 输入框用的注册表快照（含能力标志）。
	out := core.Obj{"sources": src, "list": provider.ListSources(cfg)}
	if r.URL.Query().Get("probe") == "1" {
		// 同步接口里串行打多个平台，最坏要几分钟：飞牛网关/反代早超时了，
		// 用户拿到的是 504 错误页而不是 JSON。这里给整次探测一个总超时，
		// 用 WithCtx 把 ctx 挂到 provider 层，超时即中断在途请求。
		probeCtx, cancelProbe := context.WithTimeout(r.Context(), providerProbeTimeout)
		defer cancelProbe()
		pcfg, done := provider.WithCtx(cfg, probeCtx)
		defer done()
		probeTrack := core.Obj{"title": "海阔天空", "artist": "BEYOND", "duration": 0}
		sample := core.Obj{"timeout": false}
		// 探测只覆盖「有 Cookie 键」的平台：LRCLIB 没有账号态，不算接口可用性。
		// 键沿用平台内部代号，前端按同一套键读，不会因为平台数量变化而改结构。
		for _, s := range provider.Sources() {
			if s.CookieKey == "" || s.Search == nil {
				continue
			}
			sample[s.Name] = 0
			if s.Lyric != nil {
				sample[s.Name+"_lyric"] = false
			}
			if probeCtx.Err() != nil {
				break
			}
			c := s.Search(pcfg, probeTrack, 8)
			sample[s.Name] = len(c)
			if len(c) > 0 && s.Lyric != nil && probeCtx.Err() == nil {
				if text, err := s.Lyric(pcfg, c[0].ID); err == nil && strings.TrimSpace(text) != "" {
					sample[s.Name+"_lyric"] = true
				}
			}
		}
		if probeCtx.Err() != nil {
			sample["timeout"] = true
			out["probe_note"] = fmt.Sprintf("探测超时（%d 秒），部分平台状态可能没取到，可稍后重试", int(providerProbeTimeout/time.Second))
		}
		out["sample"] = sample
	}
	WriteJSON(w, 200, out)
}
