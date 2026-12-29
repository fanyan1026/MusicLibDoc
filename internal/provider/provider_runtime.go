package provider

// Runtime 是一次请求/任务消费的只读配置与取消上下文。
// 它由 store 的类型化配置快照构造；派生操作（绑定任务 ctx、检索预算、诊断）
// 只返回浅拷贝，不再把控制信息塞进配置 map，也不需要全局注册表清理。
import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// SearchBudget 是单次曲目检索的总预算。网易这类源一次检索会叠「两档接口 ×
// 三个 CDN × 两轮标题变体」，每层各自重试 2 次、每次 8 秒，风控/网络抖动时
// 单曲能把任务槽占住几分钟。这里在任务上下文上再叠一层总时限：超时后同一源
// 剩下的请求全部立刻返回（任务取消仍然可以更早打断）。
const SearchBudget = 20 * time.Second

type Runtime struct {
	ctx              context.Context
	providers        map[string]bool
	cookies          map[string]string
	preferIPv4       bool
	proxy            string
	lrclibContact    string
	lrclibAppID      string
	lrclibEnabled    bool
	lrclibEnabledSet bool
	minMatchScore    int
	diag             *searchDiag
}

// NewRuntime 从类型化配置快照构造运行时上下文；nil 快照按空配置处理。
func NewRuntime(snap *store.Config) *Runtime {
	if snap == nil {
		snap = store.ConfigFromObj(nil)
	}
	return &Runtime{
		ctx:              context.Background(),
		providers:        snap.Providers,
		cookies:          snap.Cookies,
		preferIPv4:       snap.Net.PreferIPv4,
		proxy:            strings.TrimSpace(snap.Net.Proxy),
		lrclibContact:    snap.LRCLib.Contact,
		lrclibAppID:      snap.LRCLib.AppID,
		lrclibEnabled:    snap.LRCLib.Enabled,
		lrclibEnabledSet: snap.LRCLib.EnabledSet,
		minMatchScore:    snap.MinMatchScore,
	}
}

// WithContext 返回绑定了任务/请求上下文的浅拷贝。
func (r *Runtime) WithContext(ctx context.Context) *Runtime {
	if ctx == nil {
		ctx = context.Background()
	}
	cp := r.clone()
	cp.ctx = ctx
	return cp
}

func (r *Runtime) clone() *Runtime {
	if r == nil {
		return NewRuntime(nil)
	}
	cp := *r
	return &cp
}

// Context 返回运行时绑定的上下文；未绑定时为 context.Background()。
func (r *Runtime) Context() context.Context {
	if r == nil || r.ctx == nil {
		return context.Background()
	}
	return r.ctx
}

// MinMatchScore 返回类型化快照里的最低匹配分；未配置（或非正数）回落 65，
// 与 old CfgInt(..., "min_match_score") + 调用方兜底保持同一口径。
func (r *Runtime) MinMatchScore() int {
	if r == nil || r.minMatchScore <= 0 {
		return 65
	}
	return r.minMatchScore
}

// WithSearchBudget 返回在任务上下文上叠加单次检索预算的浅拷贝及取消函数。
// 用法：scfg, done := WithSearchBudget(cfg); defer done()。
func WithSearchBudget(cfg *Runtime) (*Runtime, func()) {
	ctx, cancel := context.WithTimeout(Ctx(cfg), SearchBudget)
	cp := cfg.clone()
	cp.ctx = ctx
	return cp, cancel
}

func ContextErr(cfg *Runtime) error {
	return Ctx(cfg).Err()
}

// Ctx 返回 cfg 绑定的任务上下文；没有绑定任务时等价于 context.Background()。
func Ctx(cfg *Runtime) context.Context {
	if cfg == nil {
		return context.Background()
	}
	return cfg.Context()
}

// WithDiag 返回挂载了独立诊断收集器的浅拷贝，仅在本轮请求内使用。
func (r *Runtime) WithDiag() *Runtime {
	cp := r.clone()
	cp.diag = &searchDiag{}
	return cp
}

func ProviderClient(cfg *Runtime) *http.Client {
	preferIPv4 := true
	proxy := ""
	if cfg != nil {
		preferIPv4 = cfg.preferIPv4
		proxy = strings.TrimSpace(cfg.proxy)
	}
	var proxyURL *url.URL
	if proxy != "" {
		if !strings.Contains(proxy, "://") {
			proxy = "http://" + proxy
		}
		if u, err := url.Parse(proxy); err == nil {
			proxyURL = u
		}
	}
	proxyKey := ""
	if proxyURL != nil {
		pu := *proxyURL
		pu.Scheme = strings.ToLower(pu.Scheme)
		pu.Host = strings.ToLower(pu.Host)
		if pu.Path == "/" {
			pu.Path = ""
		}
		proxyKey = pu.String()
	}
	timeout := providerRequestTimeout
	if proxyURL != nil {
		timeout = providerRequestTimeoutProxy
	}
	// 用解析后的代理 URL 做 key：非法代理、省略 http://、末尾斜杠等写法
	// 不再各自占一个缓存槽，避免无意义的重复 Client。
	key := fmt.Sprintf("%t|%s|%s", preferIPv4, proxyKey, timeout)
	clientMu.Lock()
	defer clientMu.Unlock()
	if c := clientCache[key]; c != nil {
		touchClient(key)
		return c
	}
	evictClientsLocked()
	c := &http.Client{Timeout: timeout, Transport: ProviderTransport(preferIPv4, proxyURL)}
	clientCache[key] = c
	clientOrder = append(clientOrder, key)
	return c
}

var providerOptInNames = map[string]bool{}

func init() {
	// 注册表在包初始化时构建；这里用 init 汇总 OptIn 标记，避免 ProviderOn
	// 的初始化依赖反向引用 sources 形成初始化环。
	for _, s := range sources {
		if s.OptIn {
			providerOptInNames[s.Name] = true
		}
	}
}

func sourceOptIn(name string) bool {
	return providerOptInNames[name]
}

// ProviderOn 决定平台是否启用。新平台（OptIn）缺键即关，其它平台缺键即开；
// 显式 false 一律关闭，lrclib.enabled 的旧开关仍覆盖 providers.lrclib。
func ProviderOn(cfg *Runtime, name string) bool {
	optIn := sourceOptIn(name)
	if name == "lrclib" && cfg != nil && cfg.lrclibEnabledSet {
		return cfg.lrclibEnabled
	}
	if cfg == nil || cfg.providers == nil {
		return !optIn
	}
	v, ok := cfg.providers[name]
	if !ok {
		return !optIn
	}
	return v
}

func ProviderCookie(cfg *Runtime, name string) string {
	if cfg == nil || cfg.cookies == nil {
		return ""
	}
	return cfg.cookies[name]
}
