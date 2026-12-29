package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/trimapi"
)

// 试听路径自愈后必须对新路径复查 ACL：同名文件被重定位到无权目录时，
// 即使旧路径通过了校验，也不能直接播放（越权缺口回归测试）。
func TestRelocateAllowedRechecksACL(t *testing.T) {
	dir := filepath.ToSlash(t.TempDir())
	f := filepath.Join(dir, "重新定位.flac")
	if err := os.WriteFile(f, []byte("fLaC"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldAvail, oldCheck := trimAPIAvailable, checkUserACL
	trimAPIAvailable = func() bool { return true }
	defer func() { trimAPIAvailable, checkUserACL = oldAvail, oldCheck }()

	// 普通网关用户，checkUserACL 对新路径返回不可读，且不在共享授权根下。
	checkUserACL = func(_ context.Context, uid int, paths []string) ([]trimapi.ACL, error) {
		return []trimapi.ACL{{Path: paths[0], Readable: false}}, nil
	}
	oldShared := getSharedFolders
	getSharedFolders = func(context.Context) ([]string, error) { return nil, nil }
	defer func() { getSharedFolders = oldShared }()
	resetACLGate(t)

	r := httptest.NewRequest(http.MethodGet, "/api/audio?track=1", nil)
	r = r.WithContext(context.WithValue(r.Context(), gatewayCtxKey{}, true))
	r.Header.Set("X-Trim-Userid", "1001")

	if relocateAllowed(r, f, store.NewRootPolicy([]string{dir})) {
		t.Fatal("自愈后的新路径在 checkUserACL 返回不可读时应被拦截")
	}
}

// 自愈到共享授权根内、OS 可读的文件：ACL 兜底放行，不能误伤。
func TestRelocateAllowedSharedRootFallback(t *testing.T) {
	dir := filepath.ToSlash(t.TempDir())
	f := filepath.Join(dir, "重新定位.flac")
	if err := os.WriteFile(f, []byte("fLaC"), 0o644); err != nil {
		t.Fatal(err)
	}
	mockACL(t, []string{dir}, false)

	r := httptest.NewRequest(http.MethodGet, "/api/audio?track=1", nil)
	r = r.WithContext(context.WithValue(r.Context(), gatewayCtxKey{}, true))
	r.Header.Set("X-Trim-Userid", "1000")

	if !relocateAllowed(r, f, store.NewRootPolicy([]string{dir})) {
		t.Fatal("共享授权目录内、OS 可读的自愈路径应放行")
	}
}

// 即使 ACL 允许，重定位结果也必须落在音乐目录内，不能借自愈逃出安全根。
func TestRelocateAllowedRejectsOutsideLibrary(t *testing.T) {
	dir := filepath.ToSlash(t.TempDir())
	outside := filepath.ToSlash(t.TempDir())
	f := filepath.Join(outside, "越界.flac")
	if err := os.WriteFile(f, []byte("fLaC"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/api/audio?track=1", nil)
	// 本地直连请求在 aclAllows 中放行，确保拦截来自目录边界而不是 ACL。
	if relocateAllowed(r, f, store.NewRootPolicy([]string{dir})) {
		t.Fatal("音乐目录之外的重定位结果必须拒绝")
	}
}
