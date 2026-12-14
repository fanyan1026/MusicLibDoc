package httpapi

// 运行时环境：监听端口与网关前缀、首装门、会话表裁剪、版本更新检查。
import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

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

// currentListenPort 从 DataDir()/port 文件读当前监听端口（fnOS 部署层配置）。
// 文件不存在或内容非法时返回 DefaultListenPort。
func currentListenPort() int {
	b, err := os.ReadFile(filepath.Join(store.DataDir(), "port"))
	if err != nil {
		return DefaultListenPort
	}
	p, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || p < 1 || p > 65535 {
		return DefaultListenPort
	}
	return p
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

// --- 版本更新检查（后台缓存 1 小时；失败则静默降级，不影响启动） ---
type UpdateInfo struct {
	Latest    string `json:"latest"`
	Current   string `json:"current"`
	HasUpdate bool   `json:"has_update"`
	URL       string `json:"url"`
	Note      string `json:"note,omitempty"`
}

var (
	updateMu        sync.Mutex
	updateCached    UpdateInfo
	updateExpire    time.Time
	updateLastForce time.Time
)

const updateRepo = provider.GitHubReleaseLatestURL

// 设置页「网络连通性」检测的三个固定目标。
const (
	netProbeLRCLIB  = "lrclib.net:443"
	netProbeNetease = "music.163.com:443"
	netProbeQQ      = "u.y.qq.com:443"
)

var netProbeHosts = []string{netProbeLRCLIB, netProbeNetease, netProbeQQ}

// 更新检查的缓存与网络等待：成功结果缓存 1 小时，失败/异常缓存 15 分钟，
// 强制刷新 60 秒内只真正出网一次。
const (
	updateHTTPTimeout      = 8 * time.Second
	updateFailTTL          = 15 * time.Minute
	updateSuccessTTL       = time.Hour
	updateForceMinInterval = time.Minute
)

func CheckUpdate(force bool) UpdateInfo {
	// 强制刷新也必须在同一把锁内完成网络请求，避免并发 force=1 穿透缓存，
	// 同时向 GitHub 发出多份请求并互相覆盖结果。
	updateMu.Lock()
	defer updateMu.Unlock()
	if !force && !updateExpire.IsZero() && time.Now().Before(updateExpire) {
		return updateCached
	}
	// force=1 是外部请求放大器：同一进程 60 秒内只允许真正出网一次。
	if force && !updateLastForce.IsZero() && time.Since(updateLastForce) < updateForceMinInterval {
		if updateCached.Current != "" {
			return updateCached
		}
		return UpdateInfo{Current: VERSION}
	}
	if force {
		updateLastForce = time.Now()
	}
	info := UpdateInfo{Current: VERSION}
	client := &http.Client{Timeout: updateHTTPTimeout}
	req, err := http.NewRequest("GET", updateRepo, nil)
	if err != nil {
		updateCached = info
		updateExpire = time.Now().Add(updateFailTTL)
		return info
	}
	req.Header.Set("User-Agent", "MusicLibDoc/"+VERSION)
	resp, err := client.Do(req)
	if err != nil {
		updateCached = info
		updateExpire = time.Now().Add(updateFailTTL)
		return info
	}
	var body struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
		Body    string `json:"body"`
	}
	decodeErr := json.NewDecoder(resp.Body).Decode(&body)
	resp.Body.Close() // #nosec G104 -- 响应体已交给 Decoder 读尽，Close 错误不改变更新检查结果
	if resp.StatusCode >= 400 || decodeErr != nil || body.TagName == "" {
		updateCached = info
		updateExpire = time.Now().Add(updateFailTTL)
		return info
	}
	latest := strings.TrimPrefix(body.TagName, "v")
	info.Latest = latest
	info.URL = body.HTMLURL
	info.HasUpdate = compareSemver(latest, VERSION) > 0
	info.Note = FirstParagraph(body.Body)

	updateCached = info
	updateExpire = time.Now().Add(updateSuccessTTL)
	return info
}
func compareSemver(a, b string) int {
	ap := strings.FieldsFunc(a, func(r rune) bool { return r == '.' || r == '-' })
	bp := strings.FieldsFunc(b, func(r rune) bool { return r == '.' || r == '-' })
	for i := 0; i < len(ap) || i < len(bp); i++ {
		var an, bn int
		if i < len(ap) {
			n, _ := strconv.Atoi(ap[i])
			an = n
		}
		if i < len(bp) {
			n, _ := strconv.Atoi(bp[i])
			bn = n
		}
		if an != bn {
			if an > bn {
				return 1
			}
			return -1
		}
	}
	return 0
}
func FirstParagraph(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	idx := strings.IndexAny(s, "\n#")
	if idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	// 按 rune 截断：Release Note 首段常含中文，按字节切会把多字节字符劈成
	// 半个 UTF-8 序列，JSON 里变成 replacement char（更新提示乱码）。
	// 保留 200 个 rune 的预算，语义与原 200 字节接近但不会切坏字符。
	if utf8.RuneCountInString(s) > 200 {
		s = string([]rune(s)[:200]) + "…"
	}
	return s
}
