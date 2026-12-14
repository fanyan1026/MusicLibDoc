package httpapi

// 凭据与登录态：登录态持久化、用户名口令策略。
// 登录限流见 server_login_limit.go，来源判定见 server_net_context.go，
// 网关身份见 server_gateway_auth.go，会话与鉴权中间件见 server_auth.go。
import (
	"encoding/json"
	"os"
	"time"
	"unicode/utf8"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// LoadLoginState 在服务启动时恢复锁定记录。之前 LoginIP/LoginPeer 全是进程内
// map，重启一次所有暴力破解锁定就清零；持久化后重启/升级不会给攻击者送窗口。
func LoadLoginState() {
	b, err := os.ReadFile(loginStatePath())
	if err != nil {
		return
	}
	var st loginStateFile
	if json.Unmarshal(b, &st) != nil {
		return
	}
	LoginMu.Lock()
	defer LoginMu.Unlock()
	now := time.Now()
	for k, v := range st.IP {
		if now.Sub(v.First) <= loginWindow || now.Before(v.Lock) {
			cp := v
			LoginIP[k] = &cp
		}
	}
	for k, v := range st.Peer {
		if now.Sub(v.First) <= loginWindow || now.Before(v.Lock) {
			cp := v
			LoginPeer[k] = &cp
		}
	}
}

func saveLoginStateLocked() {
	now := time.Now()
	st := loginStateFile{IP: map[string]LoginTry{}, Peer: map[string]LoginTry{}}
	for k, v := range LoginIP {
		if now.Sub(v.First) <= loginWindow || now.Before(v.Lock) {
			st.IP[k] = *v
		}
	}
	for k, v := range LoginPeer {
		if now.Sub(v.First) <= loginWindow || now.Before(v.Lock) {
			st.Peer[k] = *v
		}
	}
	b, err := json.Marshal(st)
	if err != nil {
		return
	}
	if err := store.AtomicWriteMode(loginStatePath(), string(b), 0o600); err != nil {
		Logf("WARN", "Failed to save login lockout state: "+err.Error())
	}
}

// scheduleLoginStateSaveLocked 调用方必须持有 LoginMu。多次失败登录共用
// 一个 5 秒定时器，把磁盘写从“每次失败一次”压到“每 5 秒最多一次”。
func scheduleLoginStateSaveLocked() {
	loginStateDirty = true
	if loginFlushTimer != nil {
		return
	}
	loginFlushTimer = time.AfterFunc(loginStateFlushDelay, flushLoginState)
}

func flushLoginState() {
	LoginMu.Lock()
	defer LoginMu.Unlock()
	loginFlushTimer = nil
	if !loginStateDirty {
		return
	}
	loginStateDirty = false
	saveLoginStateLocked()
}

const (
	loginWindow     = 10 * time.Minute
	LoginMaxFails   = 5
	loginLockFor    = 10 * time.Minute
	LoginMaxEntries = 4096

	// 直连会话：7 天无操作失效，最多只能用 30 天；网关 SSO 不签发 Cookie，
	// 不受这两个时限影响。
	SessionIdleTimeout = 7 * 24 * time.Hour
	SessionMaxAge      = 30 * 24 * time.Hour

	MaxUsernameBytes = 256
	MaxPasswordBytes = 1024
	// MinPasswordRunes 统一首次设置、正常改密、命令行设置的最小密码长度。
	// 用字符数而不是字节数，避免“密码”这种 2 个汉字（6 字节）被当成 4 位。
	MinPasswordRunes = 8
)

func CredentialLengthError(username, password string) string {
	if e := CredentialLengthErrorC(username, password); e != nil {
		return e.Msg
	}
	return ""
}

// CredentialLengthErrorC 返回带稳定码和上限参数的字段校验错误，供 HTTP 层直接本地化。
func CredentialLengthErrorC(username, password string) *core.AppError {
	if len(username) > MaxUsernameBytes {
		return core.NewAppError("username_too_long", "账号不能超过 256 字节", core.Obj{"max": MaxUsernameBytes})
	}
	if len(password) > MaxPasswordBytes {
		return core.NewAppError("password_too_long", "密码不能超过 1024 字节", core.Obj{"max": MaxPasswordBytes})
	}
	return nil
}

// PasswordPolicyError 校验新密码的最小长度。所有设置/重置密码入口都必须经过这里，
// 防止旧的首设分支或 --reset-auth 留下弱口令。
func PasswordPolicyError(password string) string {
	if e := PasswordPolicyErrorC(password); e != nil {
		return e.Msg
	}
	return ""
}

// PasswordPolicyErrorC 返回带稳定码和长度参数的密码策略错误。
func PasswordPolicyErrorC(password string) *core.AppError {
	if len(password) > MaxPasswordBytes {
		return core.NewAppError("password_too_long", "密码不能超过 1024 字节", core.Obj{"max": MaxPasswordBytes})
	}
	if utf8.RuneCountInString(password) < MinPasswordRunes {
		return core.NewAppError("password_too_short", "密码至少 8 位", core.Obj{"min": MinPasswordRunes})
	}
	return nil
}

// TrustedProxy 判断直连方是否是允许代传 X-Forwarded-For 的代理。
// 默认只信本机回环；Docker 网桥等可信反代需要在 config.json 里显式写
// trusted_proxies（IP 或 CIDR 数组）。绝不能按 IsPrivate() 放信任：
// 局域网直连的任意客户端也属于内网，伪造 XFF 即可绕过登录失败锁定。
