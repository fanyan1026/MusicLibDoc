package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"testing/fstest"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestConfigCorruptHealthAndSetupBlock(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()

	if err := os.WriteFile(store.ConfigFile(), []byte(`{"username":"alice","access_token_hash":"hash"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store.LoadConfig() // 生成 lastgood 快照
	if err := os.WriteFile(store.ConfigFile(), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	store.LoadConfig()
	if !store.ConfigCorrupt() {
		t.Fatal("测试前置：配置应处于损坏状态")
	}

	h := Handler(fstest.MapFS{})

	health := httptest.NewRecorder()
	h.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	var hj map[string]interface{}
	if err := json.Unmarshal(health.Body.Bytes(), &hj); err != nil {
		t.Fatalf("健康检查不是 JSON：%v", err)
	}
	if hj["config_corrupt"] != true {
		t.Fatalf("健康检查应暴露 config_corrupt，实际 %v", hj["config_corrupt"])
	}

	loginBody := []byte(`{"username":"admin","password":"12345678"}`)
	login := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(loginBody))
	login.Header.Set("Content-Type", "application/json")
	login.RemoteAddr = "127.0.0.1:12345"
	lw := httptest.NewRecorder()
	h.ServeHTTP(lw, login)
	if lw.Code != http.StatusConflict {
		t.Fatalf("配置损坏时首设应返回 409，实际 %d：%s", lw.Code, lw.Body.String())
	}

	// 跨站表单式 POST（非 application/json）必须被拒绝，且不能消耗恢复机会。
	csrf := httptest.NewRequest(http.MethodPost, "/api/config/restore-corrupt", nil)
	csrf.RemoteAddr = "127.0.0.1:12345"
	csrf.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	crw := httptest.NewRecorder()
	h.ServeHTTP(crw, csrf)
	if crw.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("非 JSON 恢复请求应 415，实际 %d：%s", crw.Code, crw.Body.String())
	}
	if !store.ConfigCorrupt() {
		t.Fatal("被拒绝的恢复请求不应改变损坏状态")
	}

	restore := httptest.NewRequest(http.MethodPost, "/api/config/restore-corrupt", nil)
	restore.RemoteAddr = "127.0.0.1:12345"
	restore.Header.Set("Content-Type", "application/json")
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, restore)
	if rw.Code != http.StatusOK {
		t.Fatalf("本机回环恢复应成功，实际 %d：%s", rw.Code, rw.Body.String())
	}
	if store.ConfigCorrupt() {
		t.Fatal("恢复后损坏状态应清除")
	}
	// 恢复配置绕过 RequireAuth，必须自己补审计，不能因为不经过中间件就静默。
	audit := store.ListAudit(10)
	found := false
	for _, item := range audit {
		if item.Action == "恢复损坏配置" && item.ActionCode == "config_restore_corrupt" && item.Status == http.StatusOK {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("恢复配置后应留下审计记录，实际 %v", audit)
	}
}

func TestConfigReadFailedHealthAndFirstSetupBlock(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()

	// config.json 位置变成目录：可 stat 但读失败（非 NotExist）。
	if err := os.Mkdir(store.ConfigFile(), 0o700); err != nil {
		t.Fatal(err)
	}

	h := Handler(fstest.MapFS{})

	health := httptest.NewRecorder()
	h.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	var hj map[string]interface{}
	if err := json.Unmarshal(health.Body.Bytes(), &hj); err != nil {
		t.Fatalf("健康检查不是 JSON：%v", err)
	}
	if hj["config_read_failed"] != true {
		t.Fatalf("健康检查应暴露 config_read_failed，实际 %v", hj["config_read_failed"])
	}
	if hj["first_setup"] == true || hj["setup_required"] == true {
		t.Fatalf("读失败时不能提示首次设置：%v", hj)
	}

	loginBody := []byte(`{"username":"admin","password":"12345678"}`)
	login := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(loginBody))
	login.Header.Set("Content-Type", "application/json")
	login.RemoteAddr = "127.0.0.1:12345"
	lw := httptest.NewRecorder()
	h.ServeHTTP(lw, login)
	if lw.Code != http.StatusConflict {
		t.Fatalf("读失败时首设应返回 409，实际 %d：%s", lw.Code, lw.Body.String())
	}
	var lj map[string]interface{}
	if err := json.Unmarshal(lw.Body.Bytes(), &lj); err != nil {
		t.Fatalf("登录错误不是 JSON：%v", err)
	}
	if lj["code"] != "first_setup_config_read_failed" {
		t.Fatalf("应返回 first_setup_config_read_failed，实际 %v", lj["code"])
	}
}
