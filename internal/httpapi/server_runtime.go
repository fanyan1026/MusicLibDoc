package httpapi

// 运行时环境：监听端口与网关前缀、首装门、会话表裁剪、版本更新检查。
import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/pprof"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/playback"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scanstats"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// firstSetupMu 保护首次设置的原子性（无密码时接受第一个请求，后续请求拒绝）。
var firstSetupMu sync.Mutex

// errFirstSetupDone 用于在 UpdateConfig 的 mutate 里中止保存（已经设过密码）。
var errFirstSetupDone = errors.New("first setup already done")

// DefaultListenPort 是 fnOS 部署层未写 port 文件时的默认监听端口，
// 与 fpk 启动脚本和安装向导保持一致。
const DefaultListenPort = 8899

// runningListenPort 是当前进程实际监听成功的 TCP 端口，由 serve 启动成功后写入。
// 0 表示尚未监听（测试或初始化阶段），此时展示回落到 port 文件的配置值。
var (
	runningListenPort atomic.Int32
	// processStartedAt 记录进程级调试指标的上线时间点。
	processStartedAt = time.Now()
	// cliListenPortOverride 记录本次进程是否由显式 --port CLI 参数指定端口。
	// 显式 --port 优先于 DataDir()/port 文件：同一启动命令重启后仍会采用 CLI
	// 端口，因此不能把 port 文件里的旧值当成“已保存待重启生效”。
	cliListenPortOverride atomic.Bool
)

// SetListenPortCLIOverride 由启动入口在解析完参数后调用，标记是否显式传入了 --port。
func SetListenPortCLIOverride(v bool) {
	cliListenPortOverride.Store(v)
}

// cliPortOverrideActive 返回当前是否由显式 --port CLI 参数覆盖了端口文件/环境变量。
func cliPortOverrideActive() bool {
	return cliListenPortOverride.Load()
}

// SetRunningListenPort 在监听成功后记录实际运行端口，供 /api/config 与首设告警
// 区分“当前正在监听的端口”和“下次启动才会生效的 port 文件值”。
func SetRunningListenPort(port int) {
	if core.ValidPort(port) {
		runningListenPort.Store(int32(port)) // #nosec G115 -- ValidPort 已限制端口在 1..65535
		return
	}
	runningListenPort.Store(0)
}

func runningListenPortValue() int {
	return int(runningListenPort.Load())
}

// parseListenPort 只接受 1-65535 的纯数字端口文本。
func parseListenPort(raw string) (int, bool) {
	p, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || !core.ValidPort(p) {
		return 0, false
	}
	return p, true
}

// savedListenPort 返回已保存/部署层明确配置的监听端口：
// DataDir()/port 文件优先，其次 TRIM_SERVICE_PORT、PORT（与 cmd 的 resolvePort 一致）。
// 第二个返回值为 false 表示没有任何明确配置值，此时不要把默认端口当成
// 「已保存端口」去和实际运行端口比较，否则用 --port / PORT 启动时会在
// 没有 port 文件的情况下误报“重启后生效”。
// port 文件存在但内容无效时直接返回 false（不继续读环境变量），保持坏文件
// 回落默认端口、不把服务带到随机端口的口径。
func savedListenPort() (int, bool) {
	raw, err := os.ReadFile(filepath.Join(store.DataDir(), "port"))
	if err == nil {
		return parseListenPort(string(raw))
	}
	if !os.IsNotExist(err) {
		return 0, false
	}
	for _, name := range []string{envkeys.TrimServicePort, envkeys.Port} {
		if env := strings.TrimSpace(os.Getenv(name)); env != "" {
			if p, ok := parseListenPort(env); ok {
				return p, true
			}
		}
	}
	return 0, false
}

// SavedListenPort 对外暴露已保存/部署层明确配置的监听端口，供启动参数解析复用，
// 保证「进程实际启动端口」与「/api/config 展示的已保存端口」口径一致。
func SavedListenPort() (int, bool) {
	return savedListenPort()
}

// currentListenPort 返回已保存端口；没有任何明确配置时回落到 DefaultListenPort。
// 该值仅用于展示/兜底，判断是否需要重启必须结合 savedListenPort 的 ok，
// 避免把默认端口误当成“下次启动一定会用”的已保存端口。
func currentListenPort() int {
	if p, ok := savedListenPort(); ok {
		return p
	}
	return DefaultListenPort
}

// listenPortView 计算 /api/config 的三个端口字段：
// listen_port 当前实际监听值（不可用时回落已保存/默认端口），listen_port_saved
// 下次启动的明确配置值，restart_required 仅在明确保存过端口且与运行值不同时为真。
func listenPortView() (shownPort, savedPort int, restartRequired bool) {
	savedPort, hasSaved := savedListenPort()
	running := runningListenPortValue()
	if running > 0 && cliPortOverrideActive() {
		// --port 显式覆盖 port 文件：下次用同一命令重启仍采用 --port，
		// port 文件旧值不是“待生效保存值”，不再误报重启生效。
		return running, running, false
	}
	switch {
	case running > 0 && hasSaved:
		return running, savedPort, running != savedPort
	case running > 0:
		// 没有 port 文件/端口环境变量：当前运行端口就是本次启动的生效值，
		// 不应拿默认 8899 当作“已保存的新端口”提示重启。
		return running, running, false
	case hasSaved:
		return savedPort, savedPort, false
	default:
		return DefaultListenPort, DefaultListenPort, false
	}
}

// GatewayPrefix 按飞牛规则由 appName 生成；appName 已统一为 MusicLibDoc。
const GatewayPrefix = "/app/MusicLibDoc"

type session struct {
	User     string
	Expire   time.Time
	LastSeen time.Time
}

var (
	sessMu    sync.Mutex
	sessions  = map[string]session{}
	authEpoch uint64
)

const maxSessions = 512

func pruneSessionsLocked(now time.Time) {
	for token, sess := range sessions {
		if !now.Before(sess.Expire) || (!sess.LastSeen.IsZero() && now.Sub(sess.LastSeen) > SessionIdleTimeout) {
			delete(sessions, token)
		}
	}
}

// trimSessionsLocked 在签发新会话前淘汰最旧的一条，防止长期运行后会话表无限增长。
func trimSessionsLocked() {
	if len(sessions) < maxSessions {
		return
	}
	oldestToken := ""
	var oldest time.Time
	for token, sess := range sessions {
		seen := sess.LastSeen
		if seen.IsZero() {
			seen = sess.Expire
		}
		if oldestToken == "" || seen.Before(oldest) {
			oldestToken, oldest = token, seen
		}
	}
	if oldestToken != "" {
		delete(sessions, oldestToken)
	}
}

// --- 更新信息（已上架飞牛应用中心；GitHub 仅托管源码，不再查询 GitHub Release） ---
type UpdateInfo struct {
	Latest     string `json:"latest"`
	Current    string `json:"current"`
	HasUpdate  bool   `json:"has_update"`
	URL        string `json:"url"`
	ProjectURL string `json:"project_url"`
	Message    string `json:"message"`
	Note       string `json:"note,omitempty"`
}

// CheckUpdate 返回当前版本、项目地址与更新渠道提示，不再发起任何出网请求。
func CheckUpdate(_ bool) UpdateInfo {
	return UpdateInfo{
		Current:    VERSION,
		URL:        provider.ProjectURL,
		ProjectURL: provider.ProjectURL,
		Message:    "已上架飞牛应用中心，请前往应用中心检查更新",
	}
}

// 设置页「网络连通性」检测的固定目标，覆盖全部歌词源；主机名统一由 provider 维护。
var netProbeHosts = []string{
	provider.NetProbeLRCLIB, provider.NetProbeNetease, provider.NetProbeQQ,
	provider.NetProbeKugou, provider.NetProbeKuwo,
}

// 运行时性能诊断：默认不注册任何路由，只有显式设置 MUSICLIB_PPROF=1 时才挂载
// /debug/pprof/ 与 /debug/metrics，并且仅允许本机回环或管理员（密码会话/网关管理员）
// 访问，避免把堆栈、命令行、配置路径或运行计数暴露给普通访客或局域网匿名请求。
func maybeRegisterProfileRoutes(mux *http.ServeMux) {
	if os.Getenv(envkeys.MusicLibPprof) != "1" {
		return
	}
	register := func(pattern string, handler http.HandlerFunc) {
		mux.HandleFunc(pattern, profileGuard(handler))
	}
	register("/debug/pprof/", pprof.Index)
	register("/debug/pprof/cmdline", pprof.Cmdline)
	register("/debug/pprof/profile", pprof.Profile)
	register("/debug/pprof/symbol", pprof.Symbol)
	register("/debug/pprof/trace", pprof.Trace)
	register("/debug/metrics", debugMetrics)
}

type debugMetricsView struct {
	UptimeSeconds  uint64                 `json:"uptime_seconds"`
	Goroutines     int                    `json:"goroutines"`
	HeapAllocBytes uint64                 `json:"heap_alloc_bytes"`
	NumGC          uint32                 `json:"num_gc"`
	Playback       playback.ProbeStats    `json:"playback"`
	Scan           scanstats.RuntimeStats `json:"scan"`
	Watch          jobs.WatchStats        `json:"watch"`
	SQLite         store.SQLiteStats      `json:"sqlite"`
	JSONCache      httpkit.CacheStats     `json:"json_cache"`
	StaticCache    StaticCacheStats       `json:"static_cache"`
}

// debugMetrics 输出轻量运行计数（不依赖 expvar），与 pprof 共用同一访问守卫。
func debugMetrics(w http.ResponseWriter, _ *http.Request) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	view := debugMetricsView{
		UptimeSeconds:  uint64(time.Since(processStartedAt).Seconds()),
		Goroutines:     runtime.NumGoroutine(),
		HeapAllocBytes: ms.HeapAlloc,
		NumGC:          ms.NumGC,
		Playback:       audioProber.Stats(),
		Scan:           scanstats.Stats(),
		Watch:          jobs.WatchRuntimeStats(),
		SQLite:         store.SQLiteStatsSnapshot(),
		JSONCache:      httpkit.CacheStatsSnapshot(),
		StaticCache:    StaticCacheStatsSnapshot(),
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(view)
}

func profileGuard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !profileAllowed(r) {
			WriteErrC(w, http.StatusForbidden, "pprof_forbidden", "性能诊断仅限本机或管理员访问", nil)
			return
		}
		next(w, r)
	}
}

func profileAllowed(r *http.Request) bool {
	// 初始密码未修改前只允许真正的本机回环访问调试端点；普通登录会话
	// 或网关管理员都必须先完成改密，不能被 profileGuard 绕过 RequireAuth。
	if MustChangePassword() && !LoopbackClient(r) {
		return false
	}
	if LoopbackClient(r) || GatewayAdmin(r) {
		return true
	}
	_, ok := CurrentSession(r)
	return ok
}
