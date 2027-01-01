package httpapi

// 登录 / 登出 / 改密的接口契约。
//
// 这一组此前大多是 0%：handlePassword / passwordApply / rejectPasswordInput /
// handleLogout / issueLoginSession / loginVerifyCredentials / loginUpgradePasswordHash
// 都没测过。它们出错的方式都很极端——首设没拦住等于同网段任何人都能抢注管理员，
// 改密不校验当前密码等于会话直接升级成账号接管，改密后不清会话等于旧密码还能用，
// 首改后不发会话等于用户刚改完就被自己踢回登录页。所以断言比覆盖率更重要。
//
// 为了让用例不被 PBKDF2（600k 次迭代）拖慢，绝大多数场景用「老配置明文口令」，
// 只有确实要验证哈希行为的用例才走真实哈希。

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// doLogin 发一次直连（非网关）登录请求；remote 决定来源限流桶。
func doLogin(t *testing.T, remote, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.RemoteAddr = remote
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, r)
	return rec
}

// loginPlainFixture 造「已有管理员凭据」的老配置：口令存明文（早期版本形态）。
// 明文比较不需要 PBKDF2，用例跑得快；需要哈希的断言单独用 store.SetPassword 造。
func loginPlainFixture(t *testing.T, pass string) {
	t.Helper()
	httpapiEnv(t)
	saveLoginMaps(t)
	cfg := store.LoadConfig()
	cfg["username"] = "admin"
	cfg["access_token"] = pass
	delete(cfg, "access_token_hash")
	cfg["must_change_password"] = false
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}
}

// sessionRequest 构造带会话 Cookie 的直连请求（非网关，走应用自身身份）。
func sessionRequest(method, path, body, token string) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.AddCookie(&http.Cookie{Name: "ld_sess", Value: token})
	}
	return r
}

func serveSession(t *testing.T, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, sessionRequest(method, path, body, token))
	return rec
}

// 首次设置：设置码是「别人别抢注管理员」的唯一门槛，必须逐条钉住。
func TestLoginFirstSetupFlow(t *testing.T) {
	httpapiEnv(t)
	saveLoginMaps(t)
	if err := os.MkdirAll(store.DataDir(), 0o750); err != nil {
		t.Fatal(err)
	}

	// GET 只做跳转，不能当成一次登录尝试。
	if rec := serveAdmin(t, http.MethodGet, "/api/login", ""); rec.Code != http.StatusFound {
		t.Errorf("GET /api/login 应 302 到登录页，实际 %d", rec.Code)
	}

	// 非回环、非网关管理员且没带设置码 → 403，不能把管理员白送出去。
	rec := doLogin(t, "192.168.1.9:5000", `{"username":"boss","password":"firstpass123"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("缺少设置码的首设应 403，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "setup_code_invalid" {
		t.Fatalf("code 应为 setup_code_invalid，实际 %q", code)
	}
	// 本机回环不再免码：同机低权进程/SSRF 也不能绕过 setup-code.txt 抢注。
	rec = doLogin(t, "127.0.0.1:5555", `{"username":"boss","password":"firstpass123"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("回环缺少设置码的首设也应 403，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "setup_code_invalid" {
		t.Fatalf("回环首设 code 应为 setup_code_invalid，实际 %q", code)
	}

	const setupCode = "ABCD2345"
	if err := os.WriteFile(store.SetupCodePath(), []byte(setupCode+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 设置码对了，但密码不满足策略 → 400，且这时不能写入任何凭据。
	// code 用策略校验自己的稳定码（WriteErrE 优先取 AppError 的 code），
	// 前端据此显示「至少 8 位」并带上 params.min。
	rec = doLogin(t, "192.168.1.9:5000",
		`{"username":"boss","password":"short","setup_code":"`+setupCode+`"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("弱密码应 400，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "password_too_short" {
		t.Fatalf("code 应为 password_too_short，实际 %q", code)
	}
	if _, has := store.AuthOf(store.LoadConfig()); has {
		t.Fatal("校验失败的首设不能写入凭据")
	}

	// 正常首设：音乐目录要过滤（只留真实存在的），端口写入 port 文件。
	goodDir := t.TempDir()
	badDir := filepath.Join(t.TempDir(), "不存在的目录")
	body := `{"username":"boss","password":"firstpass123","setup_code":"` + setupCode +
		`","music_dirs":["` + strings.ReplaceAll(goodDir, `\`, `\\`) + `","` +
		strings.ReplaceAll(badDir, `\`, `\\`) + `","  "],"listen_port":9099}`
	rec = doLogin(t, "192.168.1.9:5000", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("首设应成功，实际 %d：%s", rec.Code, rec.Body.String())
	}
	waitDirCheckIdle(t)
	resp := decodeBody(t, rec)
	if code := core.Str(resp["message_code"]); code != "logged_in" {
		t.Fatalf("message_code 应为 logged_in，实际 %q", code)
	}
	if b, _ := resp["must_change_password"].(bool); b {
		t.Fatal("首设自己设的密码不需要再强制修改")
	}
	// 非网关登录必须签发会话 Cookie，否则刷新就掉登录。
	if !strings.Contains(rec.Header().Get("Set-Cookie"), "ld_sess=") {
		t.Fatalf("首设后应签发会话 Cookie，实际 %q", rec.Header().Get("Set-Cookie"))
	}

	cfg := store.LoadConfig()
	if got := core.Str(cfg["username"]); got != "boss" {
		t.Errorf("账号应为 boss，实际 %q", got)
	}
	if !store.PasswordOK(cfg, "firstpass123") {
		t.Error("首设写入的密码应可直接登录")
	}
	dirs := core.ParseStringList(cfg["music_dirs"])
	if len(dirs) != 1 || dirs[0] != filepath.Clean(goodDir) {
		t.Errorf("不存在的音乐目录应被过滤，实际 %v", dirs)
	}
	// 设置码与初始密码文件都是「用一次就该消失」的凭据。
	if _, err := os.Stat(store.SetupCodePath()); !os.IsNotExist(err) {
		t.Errorf("首设成功后设置码文件应被删除，err=%v", err)
	}
	if _, err := os.Stat(store.InitialPasswordPath()); !os.IsNotExist(err) {
		t.Errorf("首设成功后初始密码文件应被删除，err=%v", err)
	}
	portBytes, err := os.ReadFile(filepath.Join(store.DataDir(), "port"))
	if err != nil || strings.TrimSpace(string(portBytes)) != "9099" {
		t.Errorf("端口应写入 port 文件，得到 %q err=%v", string(portBytes), err)
	}
}

// 端口文件只接受 1..65535：越界或缺失时不能写出一个让服务起不来的值。
func TestFirstSetupWritePortValidation(t *testing.T) {
	httpapiEnv(t)
	srv := NewServer()
	portFile := filepath.Join(store.DataDir(), "port")

	bodies := []map[string]any{
		{},
		{"listen_port": 70000},
		{"listen_port": 0},
		// 端口写的是数字；字符串不是合法数值，按「没提供」处理，不能猜。
		{"listen_port": "9099"},
	}
	for _, body := range bodies {
		wrote, err := srv.firstSetupWritePort(body)
		if err != nil || wrote {
			t.Fatalf("非法/缺失端口不应写入成功：wrote=%v err=%v（body=%v）", wrote, err, body)
		}
	}
	if _, err := os.Stat(portFile); !os.IsNotExist(err) {
		t.Fatalf("非法端口不该写文件，err=%v", err)
	}

	wrote, err := srv.firstSetupWritePort(map[string]any{"listen_port": 9099})
	if err != nil || !wrote {
		t.Fatalf("合法端口写入失败：wrote=%v err=%v", wrote, err)
	}
	b, err := os.ReadFile(portFile)
	if err != nil || strings.TrimSpace(string(b)) != "9099" {
		t.Fatalf("合法端口应写入 port 文件：%q err=%v", string(b), err)
	}
}

// 已有凭据时的登录：账号错也要跑完整校验、密码错要计数、成功后升级老哈希。
func TestLoginExistingCredentials(t *testing.T) {
	loginPlainFixture(t, "correctpass1")

	rec := doLogin(t, "10.0.0.5:1234", `{"username":"admin","password":"wrongpass1"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("密码错应 401，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "login_invalid_credentials" {
		t.Fatalf("code 应为 login_invalid_credentials，实际 %q", code)
	}
	// 账号错但密码对：同样 401，不能因为账号不存在就跳过校验。
	rec = doLogin(t, "10.0.0.5:1234", `{"username":"someone","password":"correctpass1"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("账号不存在应 401，实际 %d：%s", rec.Code, rec.Body.String())
	}

	rec = doLogin(t, "10.0.0.5:1234", `{"username":"admin","password":"correctpass1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("正确凭据应登录成功，实际 %d：%s", rec.Code, rec.Body.String())
	}
	cookie := rec.Header().Get("Set-Cookie")
	if !strings.Contains(cookie, "ld_sess=") {
		t.Fatalf("登录成功应签发会话 Cookie，实际 %q", cookie)
	}
	// 明文口令登录成功后必须顺手升级成标准 PBKDF2，不能一直留着弱存储。
	hash := core.Str(store.LoadConfig()["access_token_hash"])
	if !strings.HasPrefix(hash, "pbkdf2-hmac-sha256$") {
		t.Fatalf("登录成功后应把明文口令升级为 PBKDF2 哈希，实际 %q", hash)
	}
	if core.Str(store.LoadConfig()["access_token"]) != "" {
		t.Error("升级后不该再保留明文字段")
	}
}

// 连续失败到达阈值后必须回 429 且带 Retry-After：否则爆破可以无限试。
func TestLoginRateLimited(t *testing.T) {
	loginPlainFixture(t, "correctpass1")
	const remote = "10.1.1.1:9000"

	for i := 0; i < LoginMaxFails; i++ {
		rec := doLogin(t, remote, `{"username":"admin","password":"badpass123"}`)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("第 %d 次失败登录应 401，实际 %d：%s", i+1, rec.Code, rec.Body.String())
		}
	}

	// 锁定优先于凭据校验：即使这次密码是对的，也必须先被限流拦住。
	rec := doLogin(t, remote, `{"username":"admin","password":"correctpass1"}`)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("锁定期应 429，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "login_rate_limited" {
		t.Fatalf("code 应为 login_rate_limited，实际 %q", code)
	}
	if retry := rec.Header().Get("Retry-After"); retry == "" || retry == "0" {
		t.Fatalf("429 必须带 Retry-After，实际 %q", retry)
	}

	// 换一个来源仍然可以正常登录：限流只能锁住攻击来源，不能全站锁死。
	rec = doLogin(t, "10.1.1.2:9000", `{"username":"admin","password":"correctpass1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("其它来源不该被连带锁定，实际 %d：%s", rec.Code, rec.Body.String())
	}
}

// 改密：当前密码校验是「会话不能升级为账号接管」的唯一屏障，逐条钉住 code。
func TestPasswordChangeRejectionsAndSuccess(t *testing.T) {
	loginPlainFixture(t, "correctpass1")
	saveSessions(t)

	if rec := serveAdmin(t, http.MethodPost, "/api/password", `{"password":"newpass12345"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("缺当前密码应 403，实际 %d：%s", rec.Code, rec.Body.String())
	} else if code := decodeErrCode(t, rec); code != "password_current_required" {
		t.Fatalf("code 应为 password_current_required，实际 %q", code)
	}

	rec := serveAdmin(t, http.MethodPost, "/api/password",
		`{"current_password":"wrongnow","password":"newpass12345"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("当前密码错应 403，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "password_current_wrong" {
		t.Fatalf("code 应为 password_current_wrong，实际 %q", code)
	}

	rec = serveAdmin(t, http.MethodPost, "/api/password",
		`{"current_password":"correctpass1","password":"short"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("新密码过短应 400，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "password_too_short" {
		t.Fatalf("code 应为 password_too_short，实际 %q", code)
	}

	// 什么都没改（账号没变、密码留空）不能回 200 让用户以为改成功了。
	rec = serveAdmin(t, http.MethodPost, "/api/password", `{"current_password":"correctpass1"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("无改动应 400，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "password_nothing_changed" {
		t.Fatalf("code 应为 password_nothing_changed，实际 %q", code)
	}

	// 旧会话必须在改密成功后立刻失效，否则「改密」只是句提示。
	old := NewSessionToken()
	sessMu.Lock()
	sessions[old] = session{User: "admin", Expire: time.Now().Add(time.Hour), LastSeen: time.Now()}
	sessMu.Unlock()

	rec = serveAdmin(t, http.MethodPost, "/api/password",
		`{"current_password":"correctpass1","password":"newpass12345"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("改密应成功，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if code := core.Str(body["message_code"]); code != "password_changed" {
		t.Fatalf("message_code 应为 password_changed，实际 %q", code)
	}
	if b, _ := body["must_change_password"].(bool); b {
		t.Error("改密后不应再要求强制改密")
	}
	sessMu.Lock()
	_, still := sessions[old]
	sessMu.Unlock()
	if still {
		t.Fatal("改密后旧会话必须全部失效")
	}
	if !store.PasswordOK(store.LoadConfig(), "newpass12345") {
		t.Fatal("新密码应立刻生效")
	}
	if store.PasswordOK(store.LoadConfig(), "correctpass1") {
		t.Fatal("旧密码必须失效")
	}
}

// 首次强制改密：只能改密码不能改账号；改完要补发会话，否则用户刚改完就被踢回登录页。
func TestPasswordFirstChangeFlow(t *testing.T) {
	httpapiEnv(t)
	saveSessions(t)
	cfg := store.LoadConfig()
	cfg["username"] = "admin"
	cfg["access_token"] = "initial1234"
	delete(cfg, "access_token_hash")
	cfg["must_change_password"] = true
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}

	tok := NewSessionToken()
	sessMu.Lock()
	sessions[tok] = session{User: "admin", Expire: time.Now().Add(time.Hour), LastSeen: time.Now()}
	sessMu.Unlock()

	// 首改时顺手改账号 = 把「必须改初始密码」变成账号接管。
	rec := serveSession(t, http.MethodPost, "/api/password",
		`{"username":"boss","current_password":"initial1234","password":"newpass12345"}`, tok)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("首改改账号应 400，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "password_first_change_only" {
		t.Fatalf("code 应为 password_first_change_only，实际 %q", code)
	}

	// 首改必须真的给出新密码。
	rec = serveSession(t, http.MethodPost, "/api/password",
		`{"current_password":"initial1234"}`, tok)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("首改不给新密码应 400，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "password_change_required" {
		t.Fatalf("code 应为 password_change_required，实际 %q", code)
	}

	rec = serveSession(t, http.MethodPost, "/api/password",
		`{"current_password":"initial1234","password":"initial1234"}`, tok)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("新密码等于初始密码应 400，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "password_same_as_initial" {
		t.Fatalf("code 应为 password_same_as_initial，实际 %q", code)
	}

	rec = serveSession(t, http.MethodPost, "/api/password",
		`{"current_password":"initial1234","password":"newpass12345"}`, tok)
	if rec.Code != http.StatusOK {
		t.Fatalf("首改应成功，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if code := core.Str(body["message_code"]); code != "password_changed_first" {
		t.Fatalf("message_code 应为 password_changed_first，实际 %q", code)
	}
	// 旧会话被清空，但这次请求必须补发一张新会话，前端才能直接进主界面。
	setCookieHeader := rec.Header().Get("Set-Cookie")
	if !strings.Contains(setCookieHeader, "ld_sess=") {
		t.Fatalf("首改后应补发会话 Cookie，实际 %q", setCookieHeader)
	}
	sessMu.Lock()
	_, oldStill := sessions[tok]
	n := len(sessions)
	sessMu.Unlock()
	if oldStill {
		t.Error("首改后旧会话应失效")
	}
	if n == 0 {
		t.Fatal("首改后应登记一张新会话")
	}
	if store.MustChangePassword(store.LoadConfig()) {
		t.Fatal("首改成功后必须清除强制改密标记")
	}
}

// 登出：清掉服务端会话；网关模式没有 Cookie，不能反过来下发清除指令。
func TestLogoutClearsSession(t *testing.T) {
	httpapiEnv(t)
	saveSessions(t)
	cfg := store.LoadConfig()
	cfg["username"] = "admin"
	cfg["access_token"] = "plainpass1"
	delete(cfg, "access_token_hash")
	cfg["must_change_password"] = false
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}

	tok := NewSessionToken()
	sessMu.Lock()
	sessions[tok] = session{User: "admin", Expire: time.Now().Add(time.Hour), LastSeen: time.Now()}
	sessMu.Unlock()

	// 匿名调用公开的 logout 路由：幂等 200，但不应写审计记录。
	anonReq := httptest.NewRequest(http.MethodPost, "/api/logout", nil)
	anonReq.RemoteAddr = "127.0.0.1:12345"
	anon := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(anon, anonReq)
	if anon.Code != http.StatusOK {
		t.Fatalf("匿名登出应幂等 200，实际 %d：%s", anon.Code, anon.Body.String())
	}
	if audits := store.ListAudit(10); len(audits) != 0 {
		t.Fatalf("匿名登出不应写审计：%v", audits)
	}

	rec := serveSession(t, http.MethodPost, "/api/logout", "", tok)
	if rec.Code != http.StatusOK {
		t.Fatalf("登出应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	audits := store.ListAudit(10)
	if len(audits) != 1 || audits[0].ActionCode != "logout" || audits[0].User != "admin" {
		t.Fatalf("已登录登出应写一条操作者审计，实际 %v", audits)
	}
	sessMu.Lock()
	_, still := sessions[tok]
	sessMu.Unlock()
	if still {
		t.Fatal("登出后服务端会话必须删除")
	}
	if !strings.Contains(rec.Header().Get("Set-Cookie"), "ld_sess=") {
		t.Fatalf("直连登出应下发清除 Cookie，实际 %q", rec.Header().Get("Set-Cookie"))
	}

	// 网关模式：没有 ld_sess，失败调用会误清同主机其它应用的同名 Cookie。
	gw := serveAdmin(t, http.MethodPost, "/api/logout", "")
	if gw.Code != http.StatusOK {
		t.Fatalf("网关登出应 200，实际 %d：%s", gw.Code, gw.Body.String())
	}
	if strings.Contains(gw.Header().Get("Set-Cookie"), "ld_sess=") {
		t.Fatalf("网关模式不该下发 ld_sess，实际 %q", gw.Header().Get("Set-Cookie"))
	}
}
