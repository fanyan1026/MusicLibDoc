package httpapi

// 诊断路由整组的接口契约：/api/health、/api/logs、/api/netprobe、目录体检
// （/api/dirprobe 系列）以及 /api/diag/*。
//
// 这一组此前基本是 0%：它们平时没人点，出问题却是最要命的一类——/api/logs
// 与 /api/dirprobe 会回传数据目录、音乐目录的绝对路径，首设阶段 /api/health
// 还会带初始密码。所以除了字段契约，重点钉住「只读访客与匿名调用方拿不到
// 这些内容」，以及日志尾读的截断口径。

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// viewerGet 构造只读访客的 GET 请求：网关已认证、非管理员。
func viewerGet(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Header.Set("X-Trim-Userid", "1001")
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), gatewayCtxKey{}, true)))
	return rec
}

// viewerPost 构造只读访客的 POST 请求（网关已认证、非管理员），用于只收 POST 的接口。
func viewerPost(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Trim-Userid", "1001")
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), gatewayCtxKey{}, true)))
	return rec
}

// anonPost 构造匿名 POST 请求，用于只收 POST 的接口。
func anonPost(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, r)
	return rec
}

// anonGet 构造匿名 GET 请求；remote 为空时用 httptest 默认来源（非回环）。
func anonGet(t *testing.T, path, remote string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	if remote != "" {
		r.RemoteAddr = remote
	}
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, r)
	return rec
}

// authConfig 写一份「已有管理员凭据」的配置，让 TokenEnabled 为 true。
func authConfig(t *testing.T) {
	t.Helper()
	cfg := store.LoadConfig()
	cfg["username"] = "admin"
	cfg["access_token"] = "plainpass1"
	delete(cfg, "access_token_hash")
	cfg["must_change_password"] = false
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}
}

// /api/health 是唯一免登录接口：必须给出前端首设引导需要的全部字段，
// 同时「初始密码明文只给网关管理员，路径只给管理员/本机回环」。
func TestHealthContractAndCredentialIsolation(t *testing.T) {
	httpapiEnv(t)

	// 还没有任何凭据：匿名调用方要知道「需要首设 + 需要设置码」。
	body := decodeBody(t, anonGet(t, "/api/health", ""))
	if ok, _ := body["ok"].(bool); !ok {
		t.Fatalf("/api/health 必须 ok=true：%v", body)
	}
	if core.Str(body["platform"]) != "go" || core.Str(body["version"]) == "" {
		t.Fatalf("必须回传版本与平台：%v", body)
	}
	if b, _ := body["setup_required"].(bool); !b {
		t.Fatalf("无凭据时 setup_required 应为 true：%v", body)
	}
	if b, _ := body["token_enabled"].(bool); b {
		t.Fatalf("无凭据时 token_enabled 应为 false：%v", body)
	}
	// 非回环、非网关管理员的匿名请求必须还要求设置码，否则同网段可抢注管理员。
	if b, _ := body["setup_code_required"].(bool); !b {
		t.Fatalf("匿名首设必须要求设置码：%v", body)
	}
	// 本机回环首次设置同样要求设置码，防止同机低权进程/SSRF 绕过。
	loopFirst := decodeBody(t, anonGet(t, "/api/health", "127.0.0.1:5555"))
	if b, _ := loopFirst["setup_code_required"].(bool); !b {
		t.Fatalf("本机回环首设也必须要求设置码：%v", loopFirst)
	}
	if core.Str(body["initial_password"]) != "" || core.Str(body["initial_password_file"]) != "" {
		t.Fatalf("没有初始密码时不得凭空返回凭据：%v", body)
	}

	// 进入「必须改初始密码」状态：明文只允许网关管理员拿到。
	cfg := store.LoadConfig()
	cfg["username"] = "admin"
	cfg["access_token"] = "initial1234"
	delete(cfg, "access_token_hash")
	cfg["must_change_password"] = true
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}
	if err := os.WriteFile(store.InitialPasswordPath(), []byte("InitPass123\n"), 0o600); err != nil {
		t.Fatalf("写初始密码文件失败：%v", err)
	}

	admin := decodeBody(t, serveAdmin(t, http.MethodGet, "/api/health", ""))
	if b, _ := admin["must_change_password"].(bool); !b {
		t.Fatalf("必须改密标记要回传：%v", admin)
	}
	if got := core.Str(admin["initial_password"]); got != "InitPass123" {
		t.Fatalf("网关管理员应拿到初始密码明文，实际 %q", got)
	}
	if core.Str(admin["initial_password_file"]) == "" {
		t.Fatalf("网关管理员应拿到初始密码文件路径：%v", admin)
	}
	if b, _ := admin["gateway_admin"].(bool); !b {
		t.Fatalf("网关管理员请求应标记 gateway_admin：%v", admin)
	}
	if b, _ := admin["viewer"].(bool); b {
		t.Fatalf("网关管理员不应被当成只读访客：%v", admin)
	}

	// 本机回环：只给路径、不给明文，避免同机非 root 进程直接读到管理员密码。
	loop := decodeBody(t, anonGet(t, "/api/health", "127.0.0.1:5555"))
	if core.Str(loop["initial_password"]) != "" {
		t.Fatalf("本机回环不得返回初始密码明文：%v", loop)
	}
	if core.Str(loop["initial_password_file"]) == "" {
		t.Fatalf("本机回环应能给初始密码文件路径：%v", loop)
	}
	// 已有管理员凭据后不再处于首次设置，任何来源都不再显示设置码要求。
	if b, _ := loop["setup_code_required"].(bool); b {
		t.Fatalf("已有凭据时不应再要求设置码：%v", loop)
	}

	// 局域网匿名：既没有明文也没有路径。
	remote := decodeBody(t, anonGet(t, "/api/health", "192.168.1.9:5000"))
	if core.Str(remote["initial_password"]) != "" || core.Str(remote["initial_password_file"]) != "" {
		t.Fatalf("匿名调用方不得拿到任何初始凭据信息：%v", remote)
	}

	// 只读访客：能看到「需要改密」，但拿不到明文与路径。
	viewer := decodeBody(t, viewerGet(t, "/api/health"))
	if b, _ := viewer["viewer"].(bool); !b {
		t.Fatalf("普通网关用户应标记 viewer：%v", viewer)
	}
	if core.Str(viewer["initial_password"]) != "" || core.Str(viewer["initial_password_file"]) != "" {
		t.Fatalf("只读访客不得拿到初始凭据信息：%v", viewer)
	}
	if b, _ := viewer["config_restore_allowed"].(bool); b {
		t.Fatalf("只读访客不得具备配置恢复权限：%v", viewer)
	}
}

// /api/logs：只给管理员，且只回尾部 400 行——日志里有绝对路径与凭据状态。
func TestLogsTailAndViewerIsolation(t *testing.T) {
	httpapiEnv(t)
	authConfig(t)

	// 500 行、结尾不留空行：split 后正好 500 条，尾读应保留 line-100..line-499。
	var b strings.Builder
	for i := 0; i < 500; i++ {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString("line-" + strconv.Itoa(i))
	}
	if err := os.WriteFile(store.LogFile(), []byte(b.String()), 0o600); err != nil {
		t.Fatalf("写日志文件失败：%v", err)
	}

	rec := serveAdmin(t, http.MethodGet, "/api/logs", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("管理员读日志应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	text := core.Str(decodeBody(t, rec)["text"])
	if !strings.Contains(text, "line-499") || !strings.Contains(text, "line-100") {
		t.Fatalf("日志应从尾部截取（保留最后 400 行）：%q", text)
	}
	if strings.Contains(text, "line-99\n") || strings.HasPrefix(text, "line-0") {
		t.Fatalf("超过 400 行时不得回传开头部分：%q", text)
	}

	// 日志文件不存在时给空文本，不能 500。
	if err := os.Remove(store.LogFile()); err != nil {
		t.Fatal(err)
	}
	if body := decodeBody(t, serveAdmin(t, http.MethodGet, "/api/logs", "")); core.Str(body["text"]) != "" {
		t.Fatalf("日志文件不存在时应回空文本：%v", body)
	}

	// 只读访客与匿名调用方都拿不到日志内容。
	if rec := viewerGet(t, "/api/logs"); rec.Code != http.StatusForbidden {
		t.Fatalf("只读访客读日志应 403，实际 %d：%s", rec.Code, rec.Body.String())
	} else if code := decodeErrCode(t, rec); code != "viewer_forbidden" {
		t.Fatalf("code 应为 viewer_forbidden，实际 %q", code)
	}
	if rec := anonGet(t, "/api/logs", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("匿名读日志应 401，实际 %d：%s", rec.Code, rec.Body.String())
	} else if code := decodeErrCode(t, rec); code != "auth_required" {
		t.Fatalf("code 应为 auth_required，实际 %q", code)
	}
}

// /api/netprobe 会对外发起连接：只给管理员，且三种结论的判定要准确。
func TestNetprobeVerdictsAndViewerIsolation(t *testing.T) {
	httpapiEnv(t)
	authConfig(t)

	// 不依赖外网：用一个本地监听器充当「可连通的主机」。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("起本地监听失败：%v", err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	up := ln.Addr().String()
	down := "127.0.0.1:1"

	// netProbeDialTimeout 是常量（4s）：下面用「立即拒绝」的地址构造不可连通，
	// 不会真的等满超时。
	oldHosts := netProbeHosts
	t.Cleanup(func() { netProbeHosts = oldHosts })

	cases := []struct {
		name   string
		hosts  []string
		code   string
		okWant int
	}{
		{"全部可连通", []string{up, up, up}, "netprobe_all_ok", 3},
		{"部分可连通", []string{up, down, down}, "netprobe_partial", 1},
		{"全部不可连通", []string{down, down, down}, "netprobe_all_down", 0},
	}
	for _, c := range cases {
		netProbeHosts = c.hosts
		rec := serveAdmin(t, http.MethodPost, "/api/netprobe", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s：应 200，实际 %d：%s", c.name, rec.Code, rec.Body.String())
		}
		body := decodeBody(t, rec)
		if got := core.Str(body["verdict_code"]); got != c.code {
			t.Fatalf("%s：结论码应为 %s，实际 %q（%v）", c.name, c.code, got, body)
		}
		params, _ := body["verdict_params"].(map[string]interface{})
		if params == nil || int(core.NumOr(params["ok"], -1)) != c.okWant {
			t.Fatalf("%s：可连通数应为 %d，实际 %v", c.name, c.okWant, body["verdict_params"])
		}
		rows, _ := body["rows"].([]interface{})
		if len(rows) != len(c.hosts) {
			t.Fatalf("%s：应逐主机回一行，实际 %v", c.name, body["rows"])
		}
	}

	// 探测会向外发连接：只收 POST（GET 在路由层就 405），只读访客与匿名调用方都不能触发。
	if rec := serveAdmin(t, http.MethodGet, "/api/netprobe", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET 探测网络应 405，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if rec := viewerPost(t, "/api/netprobe"); rec.Code != http.StatusForbidden {
		t.Fatalf("只读访客探测网络应 403，实际 %d：%s", rec.Code, rec.Body.String())
	} else if code := decodeErrCode(t, rec); code != "viewer_forbidden" {
		t.Fatalf("code 应为 viewer_forbidden，实际 %q", code)
	}
	if rec := anonPost(t, "/api/netprobe"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("匿名探测网络应 401，实际 %d：%s", rec.Code, rec.Body.String())
	}
}

// 目录体检：未体检时不冒充「已体检」，失败清单要能下载；访客全部拒绝。
func TestDirProbeRoutesContract(t *testing.T) {
	httpapiEnv(t)
	store.MarkDirProbeStale()
	t.Cleanup(store.MarkDirProbeStale)

	missing := filepath.Join(t.TempDir(), "不存在的音乐目录")
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []interface{}{missing}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}

	// 还没体检过：probed=false，不默认给全库打绿勾。
	body := decodeBody(t, serveAdmin(t, http.MethodGet, "/api/dirprobe", ""))
	if b, _ := body["probed"].(bool); b {
		t.Fatalf("从未体检时 probed 应为 false：%v", body)
	}
	if results, _ := body["results"].([]interface{}); len(results) != 0 {
		t.Fatalf("未体检时不应有结果：%v", body)
	}
	for _, k := range []string{"results", "running", "checked", "warnings"} {
		if _, ok := body[k]; !ok {
			t.Fatalf("体检响应缺少字段 %s：%v", k, body)
		}
	}

	// 触发一次体检：目录不存在，结果里应记一条失败。
	rec := serveAdmin(t, http.MethodPost, "/api/dirprobe/refresh", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("触发体检应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if _, ok := decodeBody(t, rec)["already_running"]; !ok {
		t.Fatalf("应回 already_running 让前端区分「刚触发」和「已在跑」：%s", rec.Body.String())
	}
	body = waitDirProbeDone(t)
	results, _ := body["results"].([]interface{})
	if len(results) != 1 {
		t.Fatalf("应有一个音乐根的体检结果，实际 %v", body["results"])
	}
	root, _ := results[0].(map[string]interface{})
	if root == nil || !strings.Contains(core.Str(root["dir"]), "不存在的音乐目录") {
		t.Fatalf("体检结果应包含音乐根路径：%v", results[0])
	}
	if failed, _ := root["failed"].([]interface{}); len(failed) == 0 {
		t.Fatalf("不可读的音乐根必须记进失败清单：%v", root)
	}

	// 失败清单下载：纯文本附件里要有具体路径。
	rec = serveAdmin(t, http.MethodGet, "/api/dirprobe/failed", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("下载失败清单应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/plain") {
		t.Fatalf("失败清单应为纯文本，实际 %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("失败清单应按附件下载，实际 %q", cd)
	}
	if !strings.Contains(rec.Body.String(), "不存在的音乐目录") {
		t.Fatalf("失败清单应包含具体目录：%s", rec.Body.String())
	}

	// 方法约束：读用 GET、触发/取消用 POST，错方法必须 405 而不是静默成功。
	if rec := serveAdmin(t, http.MethodPost, "/api/dirprobe/failed", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST 失败清单应 405，实际 %d", rec.Code)
	}
	if rec := serveAdmin(t, http.MethodGet, "/api/dirprobe/refresh", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET 触发体检应 405，实际 %d", rec.Code)
	}
	if rec := serveAdmin(t, http.MethodGet, "/api/dirprobe/cancel", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET 取消体检应 405，实际 %d", rec.Code)
	}
	if rec := serveAdmin(t, http.MethodPost, "/api/dirprobe/cancel", ""); rec.Code != http.StatusOK {
		t.Fatalf("取消体检应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}

	// 体检结果与失败清单都带绝对路径，只读访客必须被挡住。
	for _, p := range []string{"/api/dirprobe", "/api/dirprobe/failed"} {
		rec := viewerGet(t, p)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("只读访客访问 %s 应 403，实际 %d：%s", p, rec.Code, rec.Body.String())
		}
		if code := decodeErrCode(t, rec); code != "viewer_dirprobe_denied" {
			t.Fatalf("%s 的 code 应为 viewer_dirprobe_denied，实际 %q", p, code)
		}
	}
}

// waitDirProbeDone 轮询体检结束（后台 goroutine 写结果）。
func waitDirProbeDone(t *testing.T) map[string]any {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		body := decodeBody(t, serveAdmin(t, http.MethodGet, "/api/dirprobe", ""))
		probed, _ := body["probed"].(bool)
		running, _ := body["running"].(bool)
		if probed && !running {
			return body
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("目录体检没有在 3s 内完成，后台结果状态不可观测")
	return nil
}

// /api/diag/* 与 /api/cookie/check 同属诊断面：访客拒绝，管理员可拿到分段结论。
func TestDiagRoutesViewerIsolation(t *testing.T) {
	httpapiEnv(t)
	stubLibrary(t)
	authConfig(t)

	for _, p := range []string{"/api/diag/audio?track=x", "/api/diag/cover"} {
		rec := viewerGet(t, p)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("只读访客访问 %s 应 403，实际 %d：%s", p, rec.Code, rec.Body.String())
		}
		if code := decodeErrCode(t, rec); code != "viewer_diag_denied" {
			t.Fatalf("%s 的 code 应为 viewer_diag_denied，实际 %q", p, code)
		}
	}

	// 曲目不存在时逐段诊断只回 track_missing，不能去 stat 一个空路径。
	body := decodeBody(t, serveAdmin(t, http.MethodGet, "/api/diag/audio?track=不存在", ""))
	if got := core.Str(body["step"]); got != "track_missing" {
		t.Fatalf("step 应为 track_missing，实际 %q（%v）", got, body)
	}

	rec := serveAdmin(t, http.MethodGet, "/api/diag/cover", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("封面诊断应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "tracks total:") {
		t.Fatalf("封面诊断应回统计文本：%s", rec.Body.String())
	}

	// Cookie 检测会读已保存的凭据状态，访客不得触发。
	if rec := serveViewer(t, "/api/cookie/check", "{}"); rec.Code != http.StatusForbidden {
		t.Fatalf("只读访客做 Cookie 检测应 403，实际 %d：%s", rec.Code, rec.Body.String())
	}
	rec = serveAdmin(t, http.MethodPost, "/api/cookie/check", "{}")
	if rec.Code != http.StatusOK {
		t.Fatalf("管理员做 Cookie 检测应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
}

// Cookie 检测绑定请求上下文：客户端已断开/取消时，平台探测应立即返回，
// 不能继续在后台等平台网络超时。
func TestCookieCheckBindsRequestContext(t *testing.T) {
	httpapiEnv(t)
	authConfig(t)
	cfg := store.LoadConfig()
	cfg["cookies"] = map[string]interface{}{"netease": "MUSIC_U=test-cookie"}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存 Cookie 配置失败：%v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := newAdminRequest(http.MethodPost, "/api/cookie/check", "{}")
	req = req.WithContext(context.WithValue(ctx, gatewayCtxKey{}, true))
	rec := httptest.NewRecorder()
	start := time.Now()
	Handler(fstest.MapFS{}).ServeHTTP(rec, req)
	if time.Since(start) > 2*time.Second {
		t.Fatalf("请求上下文已取消，Cookie 检测仍耗时 %v", time.Since(start))
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("Cookie 检测应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	item, _ := body["netease"].(map[string]any)
	if item == nil || !strings.Contains(core.Str(item["message"]), "context canceled") {
		t.Fatalf("平台探测应被请求上下文取消：%v", body)
	}
}

// 库记录被历史脏数据指到音乐目录外时，诊断接口只返回越界说明，不得继续探测文件。
func TestDiagAudioSkipsOutsideMusicDirs(t *testing.T) {
	httpapiEnv(t)
	authConfig(t)
	musicDir := filepath.Join(t.TempDir(), "music")
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []interface{}{musicDir}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存音乐目录失败：%v", err)
	}
	outsidePath := filepath.Join(t.TempDir(), "outside.flac")
	if err := os.WriteFile(outsidePath, []byte("not-audio"), 0o600); err != nil {
		t.Fatalf("造库外文件失败：%v", err)
	}
	const id = "diag-outside"
	if err := saveHTTPTestTracks([]map[string]any{{"id": id, "name": "outside", "path": outsidePath}}, nil); err != nil {
		t.Fatalf("造库外曲目失败：%v", err)
	}
	t.Cleanup(func() {
		_ = store.UpdateTracksChange(func(_ map[string]model.Track, ch *store.Change) {
			ch.DelTrack(id)
		})
	})

	body := decodeBody(t, serveAdmin(t, http.MethodGet, "/api/diag/audio?track="+id, ""))
	if got := core.Str(body["step"]); got != "outside_music_dirs" {
		t.Fatalf("库外曲目 step 应为 outside_music_dirs，实际 %q（%v）", got, body)
	}
	if inside, _ := body["safe_inside"].(bool); inside {
		t.Fatalf("库外曲目 safe_inside 应为 false：%v", body)
	}
	for _, key := range []string{"stat_ok", "open_path", "probe"} {
		if _, found := body[key]; found {
			t.Fatalf("库外曲目不应继续探测文件，却出现 %s：%v", key, body)
		}
	}
}

func writeTailTemp(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "MusicLibDoc.log")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadTailKeepsWholeFileWhenShorterThanWindow(t *testing.T) {
	p := writeTailTemp(t, "a\nb\nc")
	got, err := readTail(p, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "a\nb\nc" {
		t.Fatalf("readTail=%q", got)
	}
}

func TestReadTailDropsPartialFirstLine(t *testing.T) {
	p := writeTailTemp(t, "0123456789\nsecond\nthird\n")
	// 12 字节窗口从第二行中间开始，残破首行必须丢掉。
	got, err := readTail(p, 12)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "third\n" {
		t.Fatalf("readTail=%q，期望只剩完整行", got)
	}
}

func TestReadTailKeepsLineWhenWindowStartsAtLineBoundary(t *testing.T) {
	p := writeTailTemp(t, "0123456789\nsecond\nthird\n")
	// 13 字节窗口正好从第二行行首开始，不能把完整行当残行丢掉。
	got, err := readTail(p, 13)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "second\nthird\n" {
		t.Fatalf("readTail=%q，期望保留完整两行", got)
	}
}

func TestReadTailExactWindowAndMissingFile(t *testing.T) {
	p := writeTailTemp(t, "abcdef")
	got, err := readTail(p, 6)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "abcdef" {
		t.Fatalf("readTail=%q", got)
	}
	if _, err := readTail(filepath.Join(t.TempDir(), "missing.log"), 8); err == nil {
		t.Fatal("缺失文件应返回错误")
	}
}

func TestTailTextLimitsLinesAndKeepsTrailingNewline(t *testing.T) {
	p := writeTailTemp(t, "1\n2\n3\n4\n5\n")
	if got := tailText(p, 1024, 2); got != "4\n5\n" {
		t.Fatalf("tailText=%q", got)
	}
	if got := tailText(p, 1024, 0); got != "1\n2\n3\n4\n5\n" {
		t.Fatalf("maxLines=0 不应截断：%q", got)
	}
	if got := tailText(p, 1024, 1); got != "5\n" {
		t.Fatalf("tailText=%q", got)
	}
	if got := tailText(filepath.Join(t.TempDir(), "missing.log"), 8, 2); got != "" {
		t.Fatalf("缺失文件应返回空串：%q", got)
	}
}

func TestWriteCSVRowOutput(t *testing.T) {
	var b bytes.Buffer
	writeCSVRow(&b, []string{"普通", "a,b", `a"b`})
	if got, want := b.String(), "\"普通\",\"a,b\",\"a\"\"b\"\n"; got != want {
		t.Fatalf("writeCSVRow=%q，期望 %q", got, want)
	}
}
