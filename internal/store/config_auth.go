package store

// 凭据：密码哈希/校验/升级、首装密码与 setup code。
import (
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"

	"fmt"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func AuthOf(cfg Obj) (string, bool) {
	user := core.CfgStr(cfg, "username")
	if user == "" {
		user = "admin"
	}
	has := core.CfgStr(cfg, "access_token_hash") != "" || core.CfgStr(cfg, "access_token") != ""
	return user, has
}

// AuthCredentials 是 AuthOf 的快照版本：登录鉴权不深拷贝整份配置。
func (c *Config) AuthCredentials() (string, bool) {
	if c == nil {
		return AuthOf(nil)
	}
	user := c.Username
	if user == "" {
		user = "admin"
	}
	return user, c.AccessTokenHash != "" || c.AccessToken != ""
}

// PasswordOK 是 PasswordOK 的类型化快照入口。
func (c *Config) PasswordOK(pw string) bool {
	if c == nil {
		return false
	}
	if c.AccessTokenHash != "" {
		return verifyPassword(c.AccessTokenHash, pw)
	}
	return verifyPassword(c.AccessToken, pw)
}

// PasswordHashNeedsUpgrade 是 PasswordHashNeedsUpgrade 的快照入口。
func (c *Config) PasswordHashNeedsUpgrade() bool {
	if c == nil {
		return false
	}
	if c.AccessTokenHash == "" {
		return c.AccessToken != ""
	}
	return !strings.HasPrefix(c.AccessTokenHash, "pbkdf2-hmac-sha256$")
}

// AuthEnabled 只读判断是否已配置管理员访问令牌，不克隆整份配置；
// 供每个请求都会调用的鉴权入口使用。
func AuthEnabled() bool {
	c := LoadConfigSnapshot()
	return c != nil && (c.AccessTokenHash != "" || c.AccessToken != "")
}

// ConfigMustChangePassword 只读判断当前是否处于首次改密状态，不克隆整份配置。
func ConfigMustChangePassword() bool {
	c := LoadConfigSnapshot()
	return c != nil && c.MustChangePassword
}

// ---------------- 口令哈希 -------------
// 新格式：pbkdf2-hmac-sha256$600000$盐$摘要，标准 PBKDF2-HMAC-SHA256。
// 旧配置兼容 iter-sha256 / pbkdf2-sha256（早期误用前缀，算法其实是
// 「salt + 上一轮摘要」的 SHA256 迭代），登录成功后自动升级。

const (
	passIters    = 120000
	pbkdf2Iters  = 600000
	pbkdf2KeyLen = 32
)

func hashPassword(pw string) string {
	salt := make([]byte, 16)
	core.FillRandom(salt)
	key, err := pbkdf2.Key(sha256.New, pw, salt, pbkdf2Iters, pbkdf2KeyLen)
	if err != nil {
		// 理论上不会失败；失败时退回旧算法，至少不把密码写成空。
		return hashPasswordLegacy(pw)
	}
	return fmt.Sprintf("pbkdf2-hmac-sha256$%d$%s$%s", pbkdf2Iters,
		hex.EncodeToString(salt), hex.EncodeToString(key))
}

func hashPasswordLegacy(pw string) string {
	salt := make([]byte, 16)
	core.FillRandom(salt)
	h := []byte(pw)
	saltB := salt
	for i := 0; i < passIters; i++ {
		sum := sha256.Sum256(append(saltB, h...))
		h = sum[:]
	}
	return fmt.Sprintf("iter-sha256$%d$%s$%s", passIters, hex.EncodeToString(salt),
		hex.EncodeToString(h))
}

func verifyPassword(stored, pw string) bool {
	if stored == "" {
		return false
	}
	parts := strings.Split(stored, "$")
	shaPrefix := parts[0]
	// 任何已知哈希前缀（包括被截断、格式残缺的）都必须 fail-closed，
	// 绝不能落到下面的明文比较分支。
	if shaPrefix != "pbkdf2-hmac-sha256" && shaPrefix != "iter-sha256" && shaPrefix != "pbkdf2-sha256" {
		// 老格式：明文
		return subtle.ConstantTimeCompare([]byte(stored), []byte(pw)) == 1
	}
	if len(parts) != 4 {
		return false
	}
	if shaPrefix == "pbkdf2-hmac-sha256" {
		iters, err := strconv.Atoi(parts[1])
		if err != nil || iters <= 0 || iters > 2000000 {
			return false
		}
		salt, err := hex.DecodeString(parts[2])
		if err != nil {
			return false
		}
		want, err := hex.DecodeString(parts[3])
		if err != nil || len(want) == 0 {
			return false
		}
		got, err := pbkdf2.Key(sha256.New, pw, salt, iters, len(want))
		if err != nil {
			return false
		}
		return subtle.ConstantTimeCompare(got, want) == 1
	}
	// 兼容旧前缀 iter-sha256 / pbkdf2-sha256（算法相同，只是名字误导）。
	iters, err := strconv.Atoi(parts[1])
	if err != nil || iters <= 0 || iters > 1000000 {
		return false
	}
	salt, err := hex.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := hex.DecodeString(parts[3])
	if err != nil {
		return false
	}
	h := []byte(pw)
	for i := 0; i < iters; i++ {
		sum := sha256.Sum256(append(salt, h...))
		h = sum[:]
	}
	return subtle.ConstantTimeCompare(h, want) == 1
}

// PasswordHashNeedsUpgrade 判断当前保存的口令是否需要换成标准 PBKDF2。
func PasswordHashNeedsUpgrade(cfg Obj) bool {
	h := core.CfgStr(cfg, "access_token_hash")
	if h == "" {
		return core.CfgStr(cfg, "access_token") != ""
	}
	return !strings.HasPrefix(h, "pbkdf2-hmac-sha256$")
}

// passwordOK 校验口令；老明文配置也能通过。
func PasswordOK(cfg Obj, pw string) bool {
	if h := core.CfgStr(cfg, "access_token_hash"); h != "" {
		return verifyPassword(h, pw)
	}
	return verifyPassword(core.CfgStr(cfg, "access_token"), pw)
}

// ---------------- 首次设置码 ----------------
// 首次设置：install wizard 已删，改为 Web 首次设置页。但服务监听在 0.0.0.0，
// 没有设置码时同一局域网内任何人都能在主人打开页面前抢注管理员（AUTH-01）。
// 因此没有管理员凭据时在数据目录生成一次性设置码 setup-code.txt（0600，仅本机
// 可读），首设请求必须带上它；设置成功后立即删除该文件。

const setupCodeLen = 10

// setupCodeAlphabet 长度取 32（2 的幂），按字节取模不会引入偏差；
// 同时去掉了 0/O、1/I 这类容易抄错的字符。
const setupCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func SetupCodePath() string { return filepath.Join(dataPath(), "setup-code.txt") }

func RemoveSetupCodeFile() { _ = os.Remove(SetupCodePath()) }

// ---------------- 默认管理员与一次性初始密码 ----------------
// 首次启动不再让用户在网页上自设密码，而是直接生成内置账号 admin 的随机
// 初始密码，显示在首次登录页；登录后必须改密才能使用。初始密码同时落盘
// 到 0600 的 initial-password.txt，供局域网直连或网关入口读取。

const initialPasswordLen = 12

func InitialPasswordPath() string { return filepath.Join(dataPath(), "initial-password.txt") }

func randomInitialPassword() string {
	b := make([]byte, initialPasswordLen)
	core.FillRandom(b)
	out := make([]byte, initialPasswordLen)
	for i, v := range b {
		out[i] = setupCodeAlphabet[int(v)%len(setupCodeAlphabet)]
	}
	return string(out)
}

func MustChangePassword(cfg Obj) bool {
	// 与 ConfigFromObj / 其它布尔配置共用 core.Truthy 口径，避免快照与
	// map 版本对 " YES " 之类写法判断分叉。
	return core.Truthy(cfg["must_change_password"])
}

// EnsureInitialAuth 在没有任何管理员凭据时创建内置 admin 账号和一次性随机
// 初始密码，并把密码写入 0600 文件。已有凭据时只清理过期的初始密码文件。
// 返回当前可用初始密码和本次是否新建了凭据。
// 这是启动写边界：需要保留原始 map 以补写旧配置/调用 SaveConfig，不并入只读快照。
func EnsureInitialAuth() (string, bool) {
	// config.json 已损坏时绝不能凭空重建管理员：readConfigFromDisk 刚把坏文件
	// 备份并置了 config_corrupt，这里再 SetPassword+SaveConfig 等于把“损坏保护”
	// 变成静默重置，用户会以为所有设置被清空却又能用新初始密码登录。
	// 读失败（权限/ACL/EIO）同理：原配置可能完好，只是暂时读不到，不能生成新管理员覆盖。
	if ConfigCorrupt() || ConfigReadFailed() {
		return "", false
	}
	cfg := LoadConfig()
	// 首次 LoadConfig 才真正读盘；读失败可能刚刚在上一行发生，必须再查一次。
	if ConfigCorrupt() || ConfigReadFailed() {
		return "", false
	}
	if _, has := AuthOf(cfg); has {
		// 旧版管理员配置可能没有 music_dirs_user_set：缺标记时补写 false，
		// 让启动后的 AdoptAuthorizedPaths 能按设计回填授权目录；已有标记不覆盖。
		if _, ok := cfg["music_dirs_user_set"]; !ok {
			cfg["music_dirs_user_set"] = false
			if err := SaveConfig(cfg); err != nil {
				Logf("WARN", "Failed to persist the default music directory marker: "+err.Error())
			}
		}
		if MustChangePassword(cfg) {
			if pw := InitialPassword(); pw != "" {
				return pw, false
			}
			// 标记还在但文件丢了（升级或误删）：重新生成一个，避免用户被锁死。
			// 不能把用户名强制改回 admin：用户可能已自定义过用户名。
			pw := randomInitialPassword()
			cfg["must_change_password"] = true
			SetPassword(cfg, pw)
			if err := AtomicWriteMode(InitialPasswordPath(), pw+"\n", 0o600); err != nil {
				Logf("ERROR", "Failed to write the initial password file: "+err.Error())
				return "", false
			}
			if err := SaveConfig(cfg); err != nil {
				RemoveInitialPasswordFile()
				Logf("WARN", "Failed to generate the initial password: "+err.Error())
				return "", false
			}
			return pw, true
		}
		RemoveInitialPasswordFile()
		return "", false
	}
	pw := randomInitialPassword()
	cfg["username"] = "admin"
	cfg["must_change_password"] = true
	// 首次启动落盘的默认配置显式标记“用户尚未设置音乐目录”，
	// 否则 AdoptAuthorizedPaths 会把默认的 music_dirs: [] 误当作用户已清空。
	cfg["music_dirs_user_set"] = false
	SetPassword(cfg, pw)
	ClearSetupCode(cfg)
	// 先落初始密码文件再保存管理员配置：文件写失败时不能悄悄保存一个
	// 用户永远拿不到密码的管理员账号。
	if err := AtomicWriteMode(InitialPasswordPath(), pw+"\n", 0o600); err != nil {
		Logf("ERROR", "Failed to write the initial password file: "+err.Error())
		return "", false
	}
	if err := SaveConfig(cfg); err != nil {
		RemoveInitialPasswordFile()
		Logf("WARN", "Failed to create the default administrator: "+err.Error())
		return "", false
	}
	RemoveSetupCodeFile()
	return pw, true
}

func InitialPassword() string {
	b, err := os.ReadFile(InitialPasswordPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func RemoveInitialPasswordFile() { _ = os.Remove(InitialPasswordPath()) }

func readSetupCode() string {
	b, err := os.ReadFile(SetupCodePath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// setupCodeOK 常量时间比较首设设置码。文件不存在或内容为空时一律返回 false，
// 保证「没有设置码」不会被空串绕过。
func SetupCodeOK(code string) bool {
	code = strings.TrimSpace(code)
	if code == "" {
		return false
	}
	want := readSetupCode()
	if want == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1
}

func ClearSetupCode(cfg Obj) {
	delete(cfg, "setup_code_hash")
	RemoveSetupCodeFile()
}

// upgradePassword 把明文/新口令统一写成哈希。
func SetPassword(cfg Obj, pw string) {
	cfg["access_token_hash"] = hashPassword(pw)
	delete(cfg, "access_token")
}

// EnsureSetupCode 由启动流程显式调用（main 在 EnsureInitialAuth 之后调用）：没有管理员凭据就保证设置码文件存在，
// 已有凭据则清理残留。不要在 loadConfig 里做这件事——读配置不能有副作用。
// 写盘失败会返回错误，由启动流程记录告警。
func EnsureSetupCode() error {
	if ConfigCorrupt() || ConfigReadFailed() {
		return nil
	}
	snap := LoadConfigSnapshot()
	if ConfigCorrupt() || ConfigReadFailed() {
		return nil
	}
	if _, has := snap.AuthCredentials(); has {
		RemoveSetupCodeFile()
		return nil
	}
	if b, err := os.ReadFile(SetupCodePath()); err == nil && strings.TrimSpace(string(b)) != "" {
		return nil
	}
	if err := AtomicWriteMode(SetupCodePath(), randomSetupCode()+"\n", 0o600); err != nil {
		return err
	}
	return nil
}

// randomSetupCode 供 EnsureSetupCode 与测试共用，生成一次性的首启设置码。
func randomSetupCode() string {
	b := make([]byte, setupCodeLen)
	core.FillRandom(b)
	out := make([]byte, setupCodeLen)
	for i, v := range b {
		out[i] = setupCodeAlphabet[int(v)%len(setupCodeAlphabet)]
	}
	return string(out)
}
