package app

// 平台状态与连通性探测：平台清单、开关状态与可选探测结果。
// 平台差异全部来自 provider 注册表；HTTP 层只做参数/方法校验与响应映射。

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

const providerProbeTimeout = 45 * time.Second

// SourceStateView 是平台清单里单个平台的当前状态。
type SourceStateView struct {
	State       string `json:"state"`
	Message     string `json:"message"`
	MessageCode string `json:"message_code"`
	TS          int64  `json:"ts"`
	Label       string `json:"label"`
}

// ProbeSample 用平台名 + 后缀组成前端兼容的扁平探测结果；键由注册表动态决定。
type ProbeSample map[string]any

// SourcesSnapshotView 是平台清单与可选探测结果的响应。
type SourcesSnapshotView struct {
	Sources   map[string]SourceStateView `json:"sources"`
	List      []map[string]any           `json:"list"`
	ProbeNote string                     `json:"probe_note,omitempty"`
	Sample    ProbeSample                `json:"sample,omitempty"`
}

// SourcesSnapshot 是「平台清单 + 当前状态」的只读快照，不出网。
func (s *DiagService) SourcesSnapshot() SourcesSnapshotView {
	return sourcesSnapshotFor(provider.NewRuntime(store.LoadConfigSnapshot()))
}

func sourcesSnapshotFor(cfg *provider.Runtime) SourcesSnapshotView {
	src := map[string]SourceStateView{}
	// 平台清单、展示名、配置建议全部来自注册表，这里不再逐个平台写分支：
	// 新增平台时状态页会自动多一行，「需填联系邮箱」这类提醒由平台自己声明。
	for _, s := range provider.Sources() {
		state, msg, msgCode := "ok", "", ""
		if !provider.ProviderOn(cfg, s.Name) {
			state, msg, msgCode = "warn", "已在设置里关闭", "source_disabled"
		} else if s.Advice != nil {
			state, msg, msgCode = s.Advice(cfg)
		}
		src[s.Name] = SourceStateView{State: state, Message: msg, MessageCode: msgCode,
			TS: time.Now().Unix(), Label: s.Label}
	}
	// list 是给前端渲染平台开关 / Cookie 输入框用的注册表快照（含能力标志）。
	return SourcesSnapshotView{Sources: src, List: provider.ListSources(cfg)}
}

// SourcesProbe 并发探测所有可检索平台，返回清单与探测样本；超时时在 ProbeNote 说明。
func (s *DiagService) SourcesProbe(parent context.Context) SourcesSnapshotView {
	rt := provider.NewRuntime(store.LoadConfigSnapshot())
	out := sourcesSnapshotFor(rt)
	probeCtx, cancelProbe := context.WithTimeout(parent, providerProbeTimeout)
	defer cancelProbe()
	sample, timedOut := probeSources(probeCtx, rt)
	if timedOut {
		sample["timeout"] = true
		out.ProbeNote = fmt.Sprintf("探测超时（%d 秒），标为「超时」的平台可稍后重试", int(providerProbeTimeout/time.Second))
	}
	out.Sample = sample
	return out
}

func probeSources(ctx context.Context, cfg *provider.Runtime) (ProbeSample, bool) {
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
		go func(s *provider.Source) {
			// probeOneSource 自带 defer wg.Done()，panic 解栈时也会先执行，
			// 不会让 wg.Wait 永远卡住。
			defer store.RecoverLog("音源探测", nil)
			probeOneSource(pcfg, s, probeTrack, ctx, results, &wg)
		}(s)
	}
	wg.Wait()
	close(results)
	sample := ProbeSample{"timeout": false}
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
