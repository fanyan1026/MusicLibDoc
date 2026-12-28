package httpapi

// 本文件承接 server.go 里原本内联注册的登录/凭据类 handler。
// 抽出后 Handler 只剩路由表，单函数体量与单文件都可控。

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type loginResponse struct {
	OK                 bool     `json:"ok"`
	Message            string   `json:"message"`
	MessageCode        string   `json:"message_code"`
	MustChangePassword bool     `json:"must_change_password"`
	Warning            string   `json:"warning"`
	WarningCode        string   `json:"warning_code"`
	Warnings           []string `json:"warnings,omitempty"`
}

type passwordResponse struct {
	OK                 bool   `json:"ok"`
	Username           string `json:"username"`
	MustChangePassword bool   `json:"must_change_password"`
	Message            string `json:"message"`
	MessageCode        string `json:"message_code"`
}

func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "1"
	info := CheckUpdate(force)
	WriteJSON(w, 200, info)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		http.Redirect(w, r, "/login.html", http.StatusFound)
		return
	}
	// 只有 GET（跳转登录页）和 POST（提交登录）两种方法；PUT/DELETE/PATCH
	// 不能进入登录流程，否则会按写操作被审计或绕过前端预期。
	if r.Method != http.MethodPost {
		WriteErrC(w, http.StatusMethodNotAllowed, "method_get_post_only", "该接口只支持 GET / POST", nil)
		return
	}
	// 网关已认证的只读访客不能拿登录接口尝试管理员口令（虽有失败限流，
	// 但访客本就不应进入管理员口令校验路径）。
	if GatewayTrusted(r) && !GatewayAdmin(r) {
		WriteErrC(w, http.StatusForbidden, "viewer_forbidden", "只读访客不能执行此操作", nil)
		return
	}
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	user := strings.TrimSpace(core.Str(body["username"]))
	pass := core.Str(body["password"])
	var setupPortWarn, setupPortWarnCode string
	var setupWarnings []string
	if e := CredentialLengthErrorC(user, pass); e != nil {
		WriteErrE(w, http.StatusBadRequest, e, "credential_invalid")
		return
	}
	// 账号+IP 与独立来源两层计数：攻击者不断更换账号也不能绕过来源限流。
	// 网关下来源取网关用户 ID，避免全站共用一个桶被一键锁死。
	ip := LoginPeerKey(r)
	key := ip + "|" + strings.ToLower(user)
	if rejectLoginRateLimited(w, ip, key) {
		return
	}
	cfg := store.LoadConfig()
	curUser, has := store.AuthOf(cfg)
	if !has {
		var setupWarn, setupWarnCode string
		nu, ok, setupWarn, setupWarnCode, firstWarnings := loginFirstSetup(w, r, body, user, pass, ip, key)
		if !ok {
			return
		}
		user = nu
		setupPortWarn = setupWarn
		setupPortWarnCode = setupWarnCode
		setupWarnings = firstWarnings
	} else if !loginVerifyCredentials(w, cfg, curUser, user, pass, ip, key) {
		return
	}
	loginOK(key)
	loginPeerOK(ip)
	// 老配置是明文，或仍用早期 iter-sha256：登录成功后顺手升级成标准
	// PBKDF2-HMAC-SHA256（走锁内读-改-写）。
	loginUpgradePasswordHash(cfg, curUser, pass)
	issueLoginSession(w, r, user)
	writeLoginOK(w, cfg, user, setupPortWarn, setupPortWarnCode, setupWarnings)
}

// writeLoginOK 写登录成功响应；warning 是给人看的兜底文案，前端优先用
// warning_code 本地化，避免英文界面直接渲染中文告警。
func writeLoginOK(w http.ResponseWriter, cfg store.Obj, user, setupPortWarn, warningCode string, warnings []string) {
	if setupPortWarn != "" && warningCode == "" {
		warningCode = "setup_port_write_failed"
	}
	WriteJSON(w, 200, loginResponse{
		OK:                 true,
		Message:            "已登录",
		MessageCode:        "logged_in",
		MustChangePassword: store.MustChangePassword(cfg),
		Warning:            setupPortWarn,
		WarningCode:        warningCode,
		Warnings:           warnings,
	})
}

// rejectLoginRateLimited 命中任意一层限流就直接回 429，返回 true 表示已处理。
func rejectLoginRateLimited(w http.ResponseWriter, ip, key string) bool {
	wait, locked := LoginPeerLocked(ip)
	if !locked {
		wait, locked = LoginLocked(key)
	}
	if !locked {
		return false
	}
	secs := int(wait.Seconds())
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	WriteErrC(w, http.StatusTooManyRequests, "login_rate_limited",
		fmt.Sprintf("登录尝试过于频繁，请 %d 秒后再试", secs),
		model.NoteParams{"seconds": secs})
	return true
}

// loginFirstSetup 处理「还没有管理员凭据」的首次设置。
// 返回写入后的账号名、端口告警文案、告警码与附加告警；ok=false 表示已经把错误响应写回。
func loginFirstSetup(w http.ResponseWriter, r *http.Request, body RequestBody, user, pass, ip, key string) (string, bool, string, string, []string) {
	// 配置读不出来时内存里可能是默认配置，管理员凭据看起来“丢失”；继续首设
	// 会覆盖磁盘上原本完好的 config.json，必须先修复读取权限/磁盘错误。
	if store.ConfigReadFailed() {
		WriteErrC(w, 409, "first_setup_config_read_failed", "无法读取配置文件，已停止首次设置；请检查应用数据目录的读取权限或磁盘状态", nil)
		return "", false, "", "", nil
	}
	// 配置损坏时内存里是默认配置，管理员凭据看起来“丢失”。此时如果
	// 继续首设，会把损坏文件的可恢复内容彻底覆盖，必须等显式恢复。
	if store.ConfigCorrupt() {
		WriteErrC(w, 409, "first_setup_config_corrupt", "配置文件损坏，已停止首次设置；请先从 .corrupt 备份或有效快照恢复配置", nil)
		return "", false, "", "", nil
	}
	// 首次设置：局域网直连和本机回环都必须带数据目录 setup-code.txt 里的
	// 一次性设置码，否则同网段或同机任意低权进程/SSRF 能在主人打开页面之前
	// 抢注管理员（AUTH-01）。只有飞牛网关管理员凭网关身份免码；普通网关用户
	// 即使能打开图标，也不能抢注管理员。
	exempt := GatewayAdmin(r)
	if !exempt && !store.SetupCodeOK(core.Str(body["setup_code"])) {
		LoginFail(key)
		LoginPeerFail(ip)
		WriteErrC(w, http.StatusForbidden, "setup_code_invalid", "设置码不正确：请查看应用数据目录下的 setup-code.txt（仅本机可读，设置成功后自动删除）", nil)
		return "", false, "", "", nil
	}
	// 接受 username + password + 可选的 music_dirs + listen_port。
	if e := PasswordPolicyErrorC(pass); e != nil {
		WriteErrE(w, 400, e, "password_policy_invalid")
		return "", false, "", "", nil
	}
	wantUser := user
	if wantUser == "" {
		wantUser = "admin"
	}
	dirs := firstSetupMusicDirs(body)
	// 原子写入：走 store.UpdateConfig 的 cfgMu，与并发的 /api/config 保存
	// 序列化，避免两边各自读旧快照后互相覆盖。
	err := persistFirstSetup(wantUser, pass, dirs)
	if errors.Is(err, errFirstSetupDone) {
		WriteErrC(w, 409, "first_setup_done", "已完成首次设置，请直接登录", nil)
		return "", false, "", "", nil
	}
	if err != nil {
		WriteErrC(w, 500, "config_save_failed", "保存配置失败："+err.Error(), causeDetail(err))
		return "", false, "", "", nil
	}
	// 设置码是一次性的：落盘成功后再删除，避免保存失败把主人锁在门外。
	store.RemoveSetupCodeFile()
	store.RemoveInitialPasswordFile()
	// 锁已在 UpdateConfig 返回后释放，这里不能再 Unlock（会 fatal）。
	setupWarn, setupWarnCode := firstSetupPortWarning(body)
	return wantUser, true, setupWarn, setupWarnCode, broadMusicDirWarnings(RequestBody{"music_dirs": dirs})
}

// firstSetupPortWarning 处理首设后的端口写入结果：写盘失败与“已保存待重启”
// 都必须形成明确提示，避免用户按新端口访问失败却不知道原因。
func firstSetupPortWarning(body RequestBody) (string, string) {
	wrote, err := firstSetupWritePort(body)
	if err != nil {
		// 凭据已保存、设置码已删：不回滚（既成事实），但要透出端口未生效。
		store.Logf("WARN", "First setup saved credentials but the port file was not written: "+err.Error())
		// #nosec G101 -- 给用户看的提示文案，不含任何凭据
		return "凭据已保存，但监听端口写入失败，请检查数据目录可写性后手动配置端口", "setup_port_write_failed"
	}
	// 没提交端口（或端口值非法被忽略）时不能凭环境里的旧 port 配置误报“已保存”。
	if wrote && configRestartRequired() {
		// 端口文件已保存，但当前进程仍监听旧端口；必须明确提示重启后生效。
		return "凭据已保存，监听端口已保存，重启乐库医生后生效", "setup_port_restart_required"
	}
	return "", ""
}

// persistFirstSetup 在首设互斥锁保护下写入凭据与音乐目录；若已设置凭据则返回 errFirstSetupDone。
func persistFirstSetup(wantUser, pass string, dirs []interface{}) error {
	firstSetupMu.Lock()
	defer firstSetupMu.Unlock()
	return store.UpdateConfig(func(cfg2 map[string]any) error {
		if _, has2 := store.AuthOf(cfg2); has2 {
			return errFirstSetupDone
		}
		cfg2["username"] = wantUser
		cfg2["must_change_password"] = false
		store.SetPassword(cfg2, pass)
		if len(dirs) > 0 {
			cfg2["music_dirs"] = dirs
			store.MarkMusicDirsUserSet(cfg2)
		}
		return nil
	})
}

// firstSetupMusicDirs 过滤首次设置时提交的音乐目录，非法或空的目录直接丢弃。
func firstSetupMusicDirs(body RequestBody) []interface{} {
	v, ok := body["music_dirs"]
	if !ok {
		return nil
	}
	var dirs []interface{}
	for _, p := range core.ParseStringList(v) {
		p = strings.TrimSpace(p)
		if p != "" && store.ValidMusicDir(p) {
			dirs = append(dirs, filepath.Clean(p))
		}
	}
	return dirs
}

// firstSetupWritePort 处理可选的监听端口：先写唯一临时文件再原子 rename 到 port。
// 返回是否实际写入了新端口，以及写入错误：首设凭据已落盘、设置码已删，端口写失败
// 不能再静默吞掉，否则用户按新端口访问会失败且界面无提示。
func firstSetupWritePort(body RequestBody) (bool, error) {
	v, ok := body["listen_port"]
	if !ok {
		return false, nil
	}
	port := int(core.NumOr(v, 0))
	if port < 1 || port > 65535 {
		return false, nil
	}
	portFile := filepath.Join(store.DataDir(), "port")
	f, err := os.CreateTemp(store.DataDir(), "port-*")
	if err != nil {
		return false, err
	}
	name := f.Name()
	if _, err := f.WriteString(core.Str(port)); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return false, err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return false, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return false, err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		_ = os.Remove(name)
		return false, err
	}
	if err := atomicfs.RenameRetry(name, portFile); err != nil {
		_ = os.Remove(name)
		return false, err
	}
	syncDataDirQuiet()
	return true, nil
}

// loginVerifyCredentials 校验既有管理员凭据；ok=false 表示已回写错误响应。
func loginVerifyCredentials(w http.ResponseWriter, cfg map[string]any, curUser, user, pass, ip, key string) bool {
	// 无论用户名是否正确都先跑完整的 KDF，避免「用户名错时短路、
	// 不计算哈希」产生的响应耗时差被用来枚举管理员账号。
	passOK := store.PasswordOK(cfg, pass)
	if user == curUser && passOK {
		return true
	}
	LoginFail(key)
	LoginPeerFail(ip)
	WriteErrC(w, 401, "login_invalid_credentials", "账号或密码不正确", nil)
	return false
}

// errPasswordChangedConcurrently 表示改密在锁外校验之后、落盘之前，账号或
// 密码被另一个请求修改过；此时必须拒绝覆盖并让用户刷新后重试。
var errPasswordChangedConcurrently = errors.New("password changed concurrently")

// loginUpgradePasswordHash 把老编码（明文 / 早期 iter-sha256）升级成标准 PBKDF2。
func loginUpgradePasswordHash(cfg map[string]any, curUser, pass string) {
	if !store.PasswordHashNeedsUpgrade(cfg) {
		return
	}
	// 写盘失败只影响「下次登录再试一次升级」，不影响本次登录；
	// 但必须留痕，否则弱哈希永远升不上去也没人知道。
	if err := store.UpdateConfig(func(c map[string]any) error {
		// 配置锁内重新核对：登录校验到升级落盘之间管理员可能已改密或改账号，
		// 不能拿旧快照里的用户名/密码把新凭据覆盖回去。
		nowUser, ok := store.AuthOf(c)
		if !ok || nowUser != curUser || !store.PasswordHashNeedsUpgrade(c) || !store.PasswordOK(c, pass) {
			return nil
		}
		c["username"] = curUser
		store.SetPassword(c, pass)
		delete(c, "access_token")
		return nil
	}); err != nil {
		store.Logf("WARN", "密码哈希升级写盘失败（下次登录会重试）："+err.Error())
	}
}

// issueLoginSession 签发会话。网关模式靠 X-Trim-Userid 鉴权，不需要会话
// Cookie；若签发 Path=/ 的 Cookie，令牌会被发往同一 NAS 主机上的其它应用，
// 存在泄露风险。
func issueLoginSession(w http.ResponseWriter, r *http.Request, user string) {
	isGateway, _ := r.Context().Value(gatewayCtxKey{}).(bool)
	if isGateway {
		return
	}
	tok := NewSessionToken()
	now := time.Now()
	sessMu.Lock()
	pruneSessionsLocked(now)
	trimSessionsLocked()
	sessions[tok] = session{User: user, Expire: now.Add(SessionMaxAge), LastSeen: now}
	sessMu.Unlock()
	setCookie(w, r, "ld_sess", tok, int(SessionMaxAge.Seconds()))
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	// 在删除会话前取操作者，保证审计日志能记录是谁退出的。
	user := auditUserName(r)
	if c, err := r.Cookie("ld_sess"); err == nil {
		sessMu.Lock()
		delete(sessions, c.Value)
		sessMu.Unlock()
	}
	// 与登录对称：网关模式没有签发 Cookie，也就不发清除 Cookie。
	isGateway, _ := r.Context().Value(gatewayCtxKey{}).(bool)
	if !isGateway {
		setCookie(w, r, "ld_sess", "", -1)
	}
	// 匿名请求也会打到这个公开路由；只给可解析出真实身份（会话/网关用户）的
	// 登出写审计，避免匿名 POST 反复刷审计日志。
	if user != "" && user != "-" {
		if err := store.AppendAudit("退出登录", "logout", "", user, http.StatusOK, ""); err != nil {
			Logf("WARN", "Failed to write the operation audit log: "+err.Error())
		}
	}
	WriteJSON(w, 200, okResponse{OK: true})
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) {
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	user := strings.TrimSpace(core.Str(body["username"]))
	pass := core.Str(body["password"])
	cfg := store.LoadConfig()
	curUser, hasAuth := store.AuthOf(cfg)
	mustChange := store.MustChangePassword(cfg)
	curPass := ""
	// 已设置管理员凭据时，改账号或改密码必须额外提供当前密码（AUTH-02）：
	// 仅凭一个有效会话不应直接升级为账号接管。当前密码校验与登录共用
	// IP/账号失败限流，拿到会话也不能无限次爆破当前密码。
	ip := LoginPeerKey(r)
	loginKey := ip + "|" + strings.ToLower(curUser)
	if hasAuth {
		if rejectLoginRateLimited(w, ip, loginKey) {
			return
		}
		curPass = core.Str(body["current_password"])
		if curPass == "" {
			WriteErrC(w, http.StatusForbidden, "password_current_required", "请输入当前密码", nil)
			return
		}
		if !store.PasswordOK(cfg, curPass) {
			LoginFail(loginKey)
			LoginPeerFail(ip)
			WriteErrC(w, http.StatusForbidden, "password_current_wrong", "当前密码不正确", nil)
			return
		}
	}
	if user == "" {
		user = curUser
	}
	if rejectPasswordInput(w, user, pass, curUser, curPass, mustChange) {
		return
	}
	if err := passwordApply(w, r, user, pass, curUser, curPass, mustChange, hasAuth); err != nil {
		if errors.Is(err, errPasswordChangedConcurrently) {
			WriteErrC(w, http.StatusConflict, "password_changed_concurrently", "账号或密码已被其他操作修改，请刷新后重试", nil)
			return
		}
		WriteErrC(w, 500, "password_save_failed", "保存失败", nil)
		return
	}
	if hasAuth {
		loginOK(loginKey)
		loginPeerOK(ip)
	}
	msg, msgCode := passwordChangedMessage(mustChange)
	WriteJSON(w, 200, passwordResponse{OK: true, Username: user,
		MustChangePassword: false, Message: msg, MessageCode: msgCode})
}

// rejectPasswordInput 承载改密的全部前置校验，返回 true 表示已回写错误响应。
func rejectPasswordInput(w http.ResponseWriter, user, pass, curUser, curPass string, mustChange bool) bool {
	if mustChange && user != curUser {
		WriteErrC(w, http.StatusBadRequest, "password_first_change_only", "首次使用只能修改密码，不能同时修改账号", nil)
		return true
	}
	if e := CredentialLengthErrorC(user, pass); e != nil {
		WriteErrE(w, 400, e, "credential_invalid")
		return true
	}
	if pass != "" {
		if e := PasswordPolicyErrorC(pass); e != nil {
			WriteErrE(w, 400, e, "password_policy_invalid")
			return true
		}
	}
	if mustChange && pass == "" {
		WriteErrC(w, 400, "password_change_required", "首次使用必须修改初始密码", nil)
		return true
	}
	if mustChange && pass == curPass {
		WriteErrC(w, 400, "password_same_as_initial", "新密码不能与初始密码相同", nil)
		return true
	}
	if pass == "" && user == curUser {
		WriteErrC(w, 400, "password_nothing_changed", "没有要修改的内容", nil)
		return true
	}
	return false
}

// passwordApply 落盘改密结果，并处理会话失效与首改后补发会话。
func passwordApply(w http.ResponseWriter, r *http.Request, user, pass, curUser, curPass string, mustChange, hasAuth bool) error {
	if err := store.UpdateConfig(func(c map[string]any) error {
		// 锁内复核：handler 校验旧密码与首改状态发生在锁外，期间另一个改密
		// 请求可能已提交；基于旧前提写回会把别人的新账号/新密码覆盖掉。
		nowUser, nowHasAuth := store.AuthOf(c)
		if nowHasAuth != hasAuth {
			return errPasswordChangedConcurrently
		}
		if hasAuth && (nowUser != curUser || !store.PasswordOK(c, curPass) || store.MustChangePassword(c) != mustChange) {
			return errPasswordChangedConcurrently
		}
		c["username"] = user
		if pass != "" {
			store.SetPassword(c, pass)
			if mustChange {
				c["must_change_password"] = false
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if pass != "" {
		// 初始密码一经修改就作废，不再保留明文文件。
		store.RemoveInitialPasswordFile()
	}
	credsChanged := pass != "" || user != curUser
	if !credsChanged {
		return nil
	}
	// 旧密码/初始密码换来的会话必须全部失效，否则改密只是一句提示。
	sessMu.Lock()
	sessions = map[string]session{}
	sessMu.Unlock()
	// 首次强制改密是「改完直接进主界面」的流程：给这次请求补一张新会话，
	// 免得用户刚改完就被自己的清空逻辑踢回登录页。网关模式靠请求头鉴权，
	// 不签发 Cookie（Path=/ 的令牌会泄露给同主机其它应用）。
	if mustChange {
		issueLoginSession(w, r, user)
	}
	return nil
}

// passwordChangedMessage 只决定回显文案：首改是「改完直接进主界面」。
func passwordChangedMessage(mustChange bool) (string, string) {
	if mustChange {
		return "初始密码已修改，正在进入主界面", "password_changed_first"
	}
	return "已保存，请用新账号密码重新登录", "password_changed"
}

// registerAuthRoutes routes: 登录/登出与密码；/api/login 不鉴权，其余都要登录。
func (s *Server) registerAuthRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/login", s.handleLogin)
	mux.HandleFunc("/api/logout", s.handleLogout)
	mux.HandleFunc("/api/password", RequireAuth(s.handlePassword))
}
