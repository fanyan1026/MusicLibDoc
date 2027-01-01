package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"github.com/fanyan1026/MusicLibDoc/internal/httpapi"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/notify"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestReadBodyRejectsInvalidJSONAndOversize(t *testing.T) {
	for _, body := range []string{"{", "[]", "null", `"text"`, "{}{}", "{} trailing"} {
		r := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(body))
		_, status, err := httpapi.ReadBody(r)
		if err == nil || status != http.StatusBadRequest {
			t.Fatalf("httpapi.ReadBody(%q) status=%d err=%v, want 400", body, status, err)
		}
	}
	r := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(make([]byte, httpapi.MaxRequestBodyBytes+1)))
	_, status, err := httpapi.ReadBody(r)
	if err == nil || status != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize status=%d err=%v, want 413", status, err)
	}
	r = httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(" {\"ok\":true} \n"))
	body, status, err := httpapi.ReadBody(r)
	if err != nil || status != 0 || body["ok"] != true {
		t.Fatalf("valid body=%v status=%d err=%v", body, status, err)
	}
}

func resetLoginAttemptsForTest(t *testing.T) {
	t.Helper()
	httpapi.LoginMu.Lock()
	httpapi.LoginIP = map[string]*httpapi.LoginTry{}
	httpapi.LoginPeer = map[string]*httpapi.LoginTry{}
	httpapi.LoginMu.Unlock()
	t.Cleanup(func() {
		httpapi.LoginMu.Lock()
		httpapi.LoginIP = map[string]*httpapi.LoginTry{}
		httpapi.LoginPeer = map[string]*httpapi.LoginTry{}
		httpapi.LoginMu.Unlock()
	})
}

func TestLoginPeerLimitDoesNotDependOnUsername(t *testing.T) {
	resetLoginAttemptsForTest(t)
	for i := 0; i < httpapi.LoginMaxFails; i++ {
		httpapi.LoginFail(fmt.Sprintf("192.0.2.1|user-%d", i))
		httpapi.LoginPeerFail("192.0.2.1")
	}
	if _, locked := httpapi.LoginPeerLocked("192.0.2.1"); !locked {
		t.Fatal("轮换用户名后，独立 IP 限流仍应生效")
	}
	if _, locked := httpapi.LoginLocked("192.0.2.1|user-0"); locked {
		t.Fatal("每个账号只失败一次，不应触发账号维度锁定")
	}
	if e := httpapi.CredentialLengthErrorC(strings.Repeat("u", httpapi.MaxUsernameBytes+1), "pass"); e == nil || e.Msg == "" {
		t.Fatal("超长账号必须被拒绝")
	}
	if e := httpapi.CredentialLengthErrorC("admin", strings.Repeat("p", httpapi.MaxPasswordBytes+1)); e == nil || e.Msg == "" {
		t.Fatal("超长密码必须被拒绝")
	}
}

func TestLoginAttemptCapacityIsStrict(t *testing.T) {
	resetLoginAttemptsForTest(t)
	now := time.Now()
	httpapi.LoginMu.Lock()
	for i := 0; i < httpapi.LoginMaxEntries; i++ {
		httpapi.LoginIP[fmt.Sprintf("key-%04d", i)] = &httpapi.LoginTry{First: now.Add(-time.Duration(i) * time.Nanosecond)}
	}
	httpapi.LoginMu.Unlock()
	httpapi.LoginFail("new-key")
	httpapi.LoginMu.Lock()
	gotLen := len(httpapi.LoginIP)
	_, oldestPresent := httpapi.LoginIP[fmt.Sprintf("key-%04d", httpapi.LoginMaxEntries-1)]
	for _, v := range httpapi.LoginIP {
		v.Lock = now.Add(time.Hour)
	}
	httpapi.LoginMu.Unlock()
	if gotLen != httpapi.LoginMaxEntries {
		t.Fatalf("容量达到上限后仍增长到 %d", gotLen)
	}
	if oldestPresent {
		t.Fatal("容量已满时应淘汰最旧的未锁定条目")
	}
	if _, locked := httpapi.LoginLocked("another-new-key"); !locked {
		t.Fatal("所有条目都在锁定期时，应拒绝新键而不是清除现有限流")
	}
	httpapi.LoginFail("another-new-key")
	httpapi.LoginMu.Lock()
	gotLen = len(httpapi.LoginIP)
	_, inserted := httpapi.LoginIP["another-new-key"]
	httpapi.LoginMu.Unlock()
	if gotLen != httpapi.LoginMaxEntries || inserted {
		t.Fatalf("全锁定时容量或条目异常：len=%d inserted=%v", gotLen, inserted)
	}
}

func TestUpdateAPIRequiresAuthentication(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	r := httptest.NewRequest(http.MethodPost, "/api/update?force=1", nil)
	w := httptest.NewRecorder()
	httpapi.Handler(webFS).ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("未登录强制更新检查状态码=%d，应为 401", w.Code)
	}
}

func TestUpdateAPIRejectsGET(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/api/update", nil)
	w := httptest.NewRecorder()
	httpapi.Handler(webFS).ServeHTTP(w, r)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/update 状态码=%d，应为 405", w.Code)
	}
	if allow := w.Header().Get("Allow"); allow != "POST" {
		t.Fatalf("GET /api/update Allow=%q，应为 POST", allow)
	}
}

func TestWecomOfficialURLAndSecretMasking(t *testing.T) {
	valid := "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=secret-key"
	if _, err := notify.ValidatedWecomURL(valid); err != nil {
		t.Fatalf("官方 webhook 被误拒：%v", err)
	}
	invalid := []string{
		"http://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=x",
		"https://example.com/cgi-bin/webhook/send?key=x",
		"https://qyapi.weixin.qq.com/other?key=x",
		"https://user:password@qyapi.weixin.qq.com/cgi-bin/webhook/send?key=x",
		"https://qyapi.weixin.qq.com/cgi-bin/webhook/send",
	}
	for _, raw := range invalid {
		if _, err := notify.ValidatedWecomURL(raw); err == nil {
			t.Fatalf("非官方或不完整 webhook 应被拒绝：%s", raw)
		} else if strings.Contains(err.Error(), "password") {
			t.Fatalf("校验错误泄露 userinfo：%v", err)
		}
	}
	u, _ := url.Parse(valid)
	err := notify.SanitizeWecomError(errors.New("Post "+valid+": network failed"), u)
	if err == nil || strings.Contains(err.Error(), "secret-key") {
		t.Fatalf("网络错误未脱敏 webhook key：%v", err)
	}
}

func TestWecomClientDoesNotFollowRedirects(t *testing.T) {
	targetHits := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits++
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redirect.Close()
	client := notify.WecomHTTPClient(notify.ConfigFromSnapshot(store.ConfigFromObj(map[string]any{"net": map[string]any{"prefer_ipv4": false}})).Net)
	defer client.CloseIdleConnections()
	resp, err := client.Get(redirect.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || targetHits != 0 {
		t.Fatalf("重定向被跟随：status=%d targetHits=%d", resp.StatusCode, targetHits)
	}
}

func TestWecomResponseRequiresErrcode(t *testing.T) {
	if err := notify.ParseWecomResponse([]byte(`{"errcode":0,"errmsg":"ok"}`)); err != nil {
		t.Fatalf("合法成功响应被误拒：%v", err)
	}
	for _, body := range []string{`not-json`, `{}`, `null`, `{"errcode":null}`, `{"errmsg":"ok"}`} {
		if err := notify.ParseWecomResponse([]byte(body)); err == nil {
			t.Fatalf("缺少有效 errcode 的响应应失败：%s", body)
		}
	}
	if err := notify.ParseWecomResponse([]byte(`{"errcode":93000,"errmsg":"bad key"}`)); err == nil {
		t.Fatal("非零 errcode 应返回错误")
	}
}

func plainSMTPServerWithoutExtensions(t *testing.T) (string, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		reader := bufio.NewReader(conn)
		_, _ = fmt.Fprint(conn, "220 localhost ESMTP\r\n")
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			switch {
			case strings.HasPrefix(line, "EHLO"), strings.HasPrefix(line, "HELO"):
				_, _ = fmt.Fprint(conn, "250-localhost\r\n250 HELP\r\n")
			case strings.HasPrefix(line, "QUIT"):
				_, _ = fmt.Fprint(conn, "221 bye\r\n")
				return
			default:
				_, _ = fmt.Fprint(conn, "250 OK\r\n")
			}
		}
	}()
	return "127.0.0.1", ln.Addr().(*net.TCPAddr).Port
}

func TestSMTPDoesNotDowngradeTLSOrAuthentication(t *testing.T) {
	for _, tc := range []struct {
		name string
		tls  bool
		user string
		want string
	}{
		{name: "STARTTLS", tls: true, want: "STARTTLS"},
		{name: "AUTH", tls: false, user: "user@example.com", want: "AUTH"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, port := plainSMTPServerWithoutExtensions(t)
			cfg := map[string]any{"notify": map[string]any{
				"email_host": host, "email_port": port, "email_tls": tc.tls,
				"email_user": tc.user, "email_pass": "secret",
				"email_from": "from@example.com", "email_to": "to@example.com",
			}}
			err := notify.SendEmail(notify.ConfigFromSnapshot(store.ConfigFromObj(cfg)), "subject", "body")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("缺少 %s 时应明确失败，实际 %v", tc.want, err)
			}
		})
	}
}

func TestServeAudioUsesCorrectRanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audio.mp3")
	if err := os.WriteFile(path, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/api/audio", nil)
	r.Header.Set("Range", "bytes=2-5")
	w := httptest.NewRecorder()
	httpapi.ServeAudio(w, r, path)
	if w.Code != http.StatusPartialContent || w.Body.String() != "2345" ||
		w.Header().Get("Content-Length") != "4" || w.Header().Get("Content-Range") != "bytes 2-5/10" {
		t.Fatalf("Range 响应异常：code=%d headers=%v body=%q", w.Code, w.Header(), w.Body.String())
	}
	r = httptest.NewRequest(http.MethodGet, "/api/audio", nil)
	r.Header.Set("Range", "bytes=99-100")
	w = httptest.NewRecorder()
	httpapi.ServeAudio(w, r, path)
	if w.Code != http.StatusRequestedRangeNotSatisfiable || w.Header().Get("Content-Range") != "bytes */10" {
		t.Fatalf("不可满足 Range 应返回 416：code=%d headers=%v", w.Code, w.Header())
	}
}

func TestPlayCacheGCIncludesFastM4AAndKeepsNewFile(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	dir := filepath.Join(store.DataDir(), "playcache")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(dir, "old.nopic.flac")
	keepPath := filepath.Join(dir, "new.fast.m4a")
	const oldSize = int64(200 * 1024 * 1024)
	const keepSize = int64(400 * 1024 * 1024)
	for path, size := range map[string]int64{oldPath: oldSize, keepPath: keepSize} {
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Truncate(size); err != nil {
			f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := time.Now().Add(-time.Hour)
	if err := os.Chtimes(oldPath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	freed, saved := httpapi.PlayCacheGCKeep(keepPath)
	if freed != 1 || saved != oldSize {
		t.Fatalf("GC freed=%d saved=%d，应删除一个 200MiB 旧文件", freed, saved)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("旧缓存未被删除：%v", err)
	}
	if st, err := os.Stat(keepPath); err != nil || st.Size() != keepSize {
		t.Fatalf("本次新缓存被 GC 删除或改变：st=%v err=%v", st, err)
	}
}

func TestLocalLyricHelpersRejectOutsidePath(t *testing.T) {
	dataDir := t.TempDir()
	musicDir := t.TempDir()
	outsideDir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dataDir)
	store.InitPathsForTest()
	audio := filepath.Join(musicDir, "song.mp3")
	outside := filepath.Join(outsideDir, "secret.lrc")
	if err := os.WriteFile(audio, []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("[00:01.00]secret\n[00:02.00]outside\n[00:03.00]lyric"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveConfig(map[string]any{"music_dirs": []interface{}{musicDir}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !store.WaitDirCheckIdle(5 * time.Second) {
			t.Errorf("后台目录探测未在 5s 内收敛")
		}
	})
	rec := map[string]any{"path": audio, "lrc_path": outside}
	if got := jobs.PreviewLocalLyric(codec.TrackFromObj(rec), library.Tracks); got != "" {
		t.Fatalf("预览读到了音乐目录外歌词：%q", got)
	}
	if got := jobs.ReadVerifyBody(codec.TrackFromObj(rec), library.Tracks); got != "" {
		t.Fatalf("核对读到了音乐目录外歌词：%q", got)
	}
}

func TestRemoveStaleSocketRefusesNonSocket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.sock")
	if err := os.WriteFile(path, []byte("do-not-delete"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := removeStaleSocket(path); err == nil {
		t.Fatal("普通文件不应被当作旧 Socket 删除")
	}
	if body, err := os.ReadFile(path); err != nil || string(body) != "do-not-delete" {
		t.Fatalf("普通文件被修改或删除：body=%q err=%v", body, err)
	}
	link := filepath.Join(filepath.Dir(path), "link.sock")
	if err := os.Symlink(path, link); err != nil {
		t.Logf("当前平台不允许创建符号链接，跳过该子项：%v", err)
		return
	}
	if err := removeStaleSocket(link); err == nil {
		t.Fatal("Socket 路径上的符号链接必须拒绝")
	}
	if _, err := os.Lstat(link); err != nil {
		t.Fatalf("符号链接被删除：%v", err)
	}
}

func TestResolvePortPriorityAndRange(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	t.Setenv("TRIM_SERVICE_PORT", "1234")
	t.Setenv("PORT", "5678")
	if got := resolvePort(8899); got != 8899 {
		t.Fatalf("显式 CLI 端口被环境变量覆盖：%d", got)
	}
	if got := resolvePort(0); got != 1234 {
		t.Fatalf("TRIM_SERVICE_PORT 应优先：%d", got)
	}
	t.Setenv("TRIM_SERVICE_PORT", "")
	if got := resolvePort(0); got != 5678 {
		t.Fatalf("PORT 兜底失败：%d", got)
	}
	t.Setenv("PORT", "65536")
	if got := resolvePort(0); got != 8899 {
		t.Fatalf("越界环境端口未回退：%d", got)
	}
	if got := resolvePort(65536); got != 8899 {
		t.Fatalf("越界 CLI 端口未回退：%d", got)
	}
	// 首次设置/设置页写入的 port 文件应在独立启动时生效，且 CLI 显式端口仍优先。
	portFile := filepath.Join(store.DataDir(), "port")
	if err := os.WriteFile(portFile, []byte("4321\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := resolvePort(0); got != 4321 {
		t.Fatalf("port 文件应作为启动端口来源：%d", got)
	}
	if got := resolvePort(8899); got != 8899 {
		t.Fatalf("显式 CLI 端口应优先于 port 文件：%d", got)
	}
}

func TestSecureLogFileKeepsPrivateMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不提供 Unix 文件权限位")
	}
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	if err := os.WriteFile(store.LogFile(), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(store.LogFile(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := secureLogFile(); err != nil {
		t.Fatal(err)
	}
	store.Logf("INFO", "mode check")
	st, err := os.Stat(store.LogFile())
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Mode().Perm(); got != 0o600 {
		t.Fatalf("日志权限=%#o，应为 0600", got)
	}
}
