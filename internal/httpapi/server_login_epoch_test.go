package httpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// 登录校验期间发生改密时，旧版本凭据签发的会话必须被拒绝；
// 改密本身会递增凭据版本并清空会话表。
func TestLoginSessionEpochRejectsStaleCredentialLogin(t *testing.T) {
	loginPlainFixture(t, "oldpass123")
	saveSessions(t)

	r := httptest.NewRequest(http.MethodPost, "/api/login", nil)
	r.RemoteAddr = "192.168.1.20:1234"
	staleEpoch := currentAuthEpoch()

	if _, err := passwordApply(r, "admin", "newpass123", "admin", "oldpass123", false, true); err != nil {
		t.Fatalf("改密失败：%v", err)
	}
	if cookie, err := newLoginSessionCookie(r, "admin", staleEpoch); !errors.Is(err, errAuthEpochChanged) || cookie != nil {
		t.Fatalf("旧凭据版本不应签发会话：cookie=%v err=%v", cookie, err)
	}
	sessMu.Lock()
	left := len(sessions)
	sessMu.Unlock()
	if left != 0 {
		t.Fatalf("改密后会话表应为空，实际 %d 条", left)
	}

	cookie, err := newLoginSessionCookie(r, "admin", currentAuthEpoch())
	if err != nil || cookie == nil {
		t.Fatalf("当前凭据版本应可签发会话：cookie=%v err=%v", cookie, err)
	}
	sessMu.Lock()
	left = len(sessions)
	sessMu.Unlock()
	if left != 1 {
		t.Fatalf("签发后应有 1 条会话，实际 %d 条", left)
	}
}
