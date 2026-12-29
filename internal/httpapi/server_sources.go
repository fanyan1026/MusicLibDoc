package httpapi

// 平台状态页：平台清单、开关状态、可选连通性探测。
// 一切平台差异都来自 provider 注册表，这里不写任何平台名分支。

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// sourceStateView 是平台清单里单个平台的当前状态。
type sourceStateView struct {
	State       string `json:"state"`
	Message     string `json:"message"`
	MessageCode string `json:"message_code"`
	TS          int64  `json:"ts"`
	Label       string `json:"label"`
}

// probeSample 用平台名 + 后缀组成前端兼容的扁平探测结果；键由注册表动态决定。
type probeSample map[string]any

// sourcesSnapshotView 是平台清单与可选探测结果的响应。
type sourcesSnapshotView struct {
	Sources   map[string]sourceStateView `json:"sources"`
	List      []map[string]any           `json:"list"`
	ProbeNote string                     `json:"probe_note,omitempty"`
	Sample    probeSample                `json:"sample,omitempty"`
}

// sourcesSnapshot 是「平台清单 + 当前状态」的只读快照，不出网。
func sourcesSnapshot() sourcesSnapshotView {
	return sourcesSnapshotFor(provider.NewRuntime(store.LoadConfigSnapshot()))
}

func sourcesSnapshotFor(cfg *provider.Runtime) sourcesSnapshotView {
	src := map[string]sourceStateView{}
	// 平台清单、展示名、配置建议全部来自注册表，这里不再逐个平台写分支：
	// 新增平台时状态页会自动多一行，「需填联系邮箱」这类提醒由平台自己声明。
	for _, s := range provider.Sources() {
		state, msg, msgCode := "ok", "", ""
		if !provider.ProviderOn(cfg, s.Name) {
			state, msg, msgCode = "warn", "已在设置里关闭", "source_disabled"
		} else if s.Advice != nil {
			state, msg, msgCode = s.Advice(cfg)
		}
		src[s.Name] = sourceStateView{State: state, Message: msg, MessageCode: msgCode,
			TS: time.Now().Unix(), Label: s.Label}
	}
	// list 是给前端渲染平台开关 / Cookie 输入框用的注册表快照（含能力标志）。
	return sourcesSnapshotView{Sources: src, List: provider.ListSources(cfg)}
}

func (s *Server) sources(r *http.Request) (httpkit.Response, error) {
	// 探测可能耗时数十秒并对外请求，只允许 POST /api/sources/probe；
	// 这里显式拒绝 GET probe，避免静默降级成「只有列表、没有探测结果」。
	if strings.TrimSpace(r.URL.Query().Get("probe")) != "" {
		return httpkit.Response{}, httpkit.NewHandlerError(http.StatusMethodNotAllowed,
			"probe_requires_post", "平台探测已改为 POST /api/sources/probe", nil).
			WithHeader("Allow", http.MethodPost)
	}
	return httpkit.Response{Body: sourcesSnapshot()}, nil
}

// sourcesProbe 是平台连通性探测：会并发打多个平台，只接受 POST。
func (s *Server) sourcesProbe(r *http.Request) (httpkit.Response, error) {
	rt := provider.NewRuntime(store.LoadConfigSnapshot())
	out := sourcesSnapshotFor(rt)
	probeCtx, cancelProbe := context.WithTimeout(r.Context(), providerProbeTimeout)
	defer cancelProbe()
	sample, timedOut := probeSources(probeCtx, rt)
	if timedOut {
		sample["timeout"] = true
		out.ProbeNote = fmt.Sprintf("探测超时（%d 秒），标为「超时」的平台可稍后重试", int(providerProbeTimeout/time.Second))
	}
	out.Sample = sample
	return httpkit.Response{Body: out}, nil
}

func probeSources(ctx context.Context, cfg *provider.Runtime) (probeSample, bool) {
	// 同步接口里串行打多个平台，最坏要几分钟：飞牛网关/反代早超时了，
	// 用户拿到的是 504 错误页而不是 JSON。调用方给整次探测一个总超时，
	// 这里派生带 ctx 的运行时，超时即中断在途请求。
	pcfg := cfg.WithContext(ctx)
	probeTrack := model.Track{Title: "海阔天空", Artist: "BEYOND"}
	// 探测覆盖所有有检索能力的源（含无账号态的 LRCLIB 和无 Cookie 的酷狗/酷我），
	// 全部并发发起：串行时 QQ 一旦占满总超时，后面的平台连状态都不会出现。
	// 结果先落在本地结构里，等 goroutine 全部结束再写 sample，避免并发写 map。
	sources := provider.Sources()
	results := make(chan sourceProbeResult, len(sources))
	var wg sync.WaitGroup
	for _, s := range sources {
		if s.Search == nil {
			continue
		}
		wg.Add(1)
		go func() {
			// probeOneSource 自带 defer wg.Done()，panic 解栈时也会先执行，
			// 不会让 wg.Wait 永远卡住。
			defer store.RecoverLog("音源探测", nil)
			probeOneSource(pcfg, s, probeTrack, ctx, results, &wg)
		}()
	}
	wg.Wait()
	close(results)
	sample := probeSample{"timeout": false}
	for r := range results {
		sample[r.name] = r.hits
		sample[r.name+"_state"] = r.state
		if r.lyricKnown {
			sample[r.name+"_lyric"] = r.lyric
		}
	}
	return sample, ctx.Err() != nil
}

type sourceProbeResult struct {
	name       string
	hits       int
	lyric      bool
	lyricKnown bool
	state      string
}

func probeOneSource(cfg *provider.Runtime, s *provider.Source, track model.Track, ctx context.Context,
	results chan<- sourceProbeResult, wg *sync.WaitGroup) {
	defer wg.Done()
	if ctx.Err() != nil {
		results <- sourceProbeResult{name: s.Name, state: "timeout"}
		return
	}
	if s.On != nil && !s.On(cfg) {
		results <- sourceProbeResult{name: s.Name, state: "disabled"}
		return
	}
	c := s.Search(cfg, track, 8)
	r := sourceProbeResult{name: s.Name, hits: len(c), state: "ok"}
	if len(c) == 0 {
		r.state = "empty"
	} else if s.Lyric != nil {
		if ctx.Err() != nil {
			r.state = "timeout"
		} else if text, err := s.Lyric(cfg, c[0].ID); err == nil && strings.TrimSpace(text) != "" {
			r.lyric = true
		}
		r.lyricKnown = true
	} else {
		// LRCLIB 等把正文直接放在候选里；没有独立 Lyric 接口也要给出可用性。
		r.lyric = strings.TrimSpace(c[0].Text) != ""
		r.lyricKnown = true
	}
	results <- r
}
