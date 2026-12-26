package httpapi

// 运行时环境：监听端口与网关前缀、首装门、会话表裁剪、版本更新检查。
import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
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
var runningListenPort atomic.Int32

// SetRunningListenPort 在监听成功后记录实际运行端口，供 /api/config 与首设告警
// 区分“当前正在监听的端口”和“下次启动才会生效的 port 文件值”。
func SetRunningListenPort(port int) {
	if port >= 1 && port <= 65535 {
		runningListenPort.Store(int32(port))
		return
	}
	runningListenPort.Store(0)
}

func runningListenPortValue() int {
	return int(runningListenPort.Load())
}

// currentListenPort 从 DataDir()/port 文件读已保存的监听端口（fnOS 部署层配置）；
// 未写 port 文件时回退到 TRIM_SERVICE_PORT，再回退 DefaultListenPort。
// port 文件存在但内容无效时仍回落默认端口，不让坏文件把服务带到随机端口。
// 该值代表“下次启动使用的端口”；当前进程实际监听端口用 runningListenPortValue()。
func currentListenPort() int {
	b, err := os.ReadFile(filepath.Join(store.DataDir(), "port"))
	if err == nil {
		if p, perr := strconv.Atoi(strings.TrimSpace(string(b))); perr == nil && p >= 1 && p <= 65535 {
			return p
		}
		return DefaultListenPort
	}
	if env := strings.TrimSpace(os.Getenv(envkeys.TrimServicePort)); env != "" {
		if p, perr := strconv.Atoi(env); perr == nil && p >= 1 && p <= 65535 {
			return p
		}
	}
	return DefaultListenPort
}

// GatewayPrefix 按飞牛规则由 appName 生成；appName 已统一为 MusicLibDoc。
const GatewayPrefix = "/app/MusicLibDoc"

// dirProbeFailedJSONCap 是 /api/dirprobe 每个音乐根回传的失败目录上限。
// 整库只读时子目录可能上千，全量 JSON 会让设置页首屏明显变慢；
// 完整清单由 /api/dirprobe/failed 以纯文本提供。
const dirProbeFailedJSONCap = 200

type session struct {
	User     string
	Expire   time.Time
	LastSeen time.Time
}

var (
	sessMu   sync.Mutex
	sessions = map[string]session{}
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
