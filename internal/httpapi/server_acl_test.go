package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/trimapi"
)

// 开放 API 不可用时（测试环境没有 TRIM_API_TOKEN / 网关 socket），
// 权限校验必须失败关闭：不能因为「查不了 ACL」就把文件交给任何网关用户。
func TestACLAllowsDeniesWhenAPIMissing(t *testing.T) {
	t.Setenv("TRIM_API_TOKEN", "")
	r := httptest.NewRequest(http.MethodGet, "/api/audio?track=1", nil)
	r = r.WithContext(context.WithValue(r.Context(), gatewayCtxKey{}, true))
	r.Header.Set("X-Trim-Userid", "1000")
	if aclAllows(r, "/vol1/1000/音乐/a.flac") {
		t.Fatal("开放 API 不可用时不能降级放行")
	}
}

// UID 缺失或非法、ACL 查询报错、返回空列表，一律视为无法校验 → 拒绝。
func TestACLAllowsDeniesWhenUnverifiable(t *testing.T) {
	oldAvailable, oldCheck := trimAPIAvailable, checkUserACL
	defer func() { trimAPIAvailable, checkUserACL = oldAvailable, oldCheck }()

	newReq := func(uid string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/api/audio?track=1", nil)
		r = r.WithContext(context.WithValue(r.Context(), gatewayCtxKey{}, true))
		if uid != "" {
			r.Header.Set("X-Trim-Userid", uid)
		}
		return r
	}
	trimAPIAvailable = func() bool { return true }

	checkUserACL = func(_ context.Context, uid int, paths []string) ([]trimapi.ACL, error) {
		return nil, errors.New("gateway down")
	}
	if aclAllows(newReq("1001"), "/vol1/1000/音乐/a.flac") {
		t.Fatal("ACL 查询报错时必须拒绝")
	}

	checkUserACL = func(_ context.Context, uid int, paths []string) ([]trimapi.ACL, error) { return nil, nil }
	if aclAllows(newReq("1001"), "/vol1/1000/音乐/a.flac") {
		t.Fatal("ACL 返回空列表时必须拒绝")
	}

	trimAPIAvailable = func() bool { return true }
	if aclAllows(newReq(""), "/vol1/1000/音乐/a.flac") {
		t.Fatal("网关身份缺 UID 时必须拒绝")
	}
	if aclAllows(newReq("abc"), "/vol1/1000/音乐/a.flac") {
		t.Fatal("网关身份 UID 非法时必须拒绝")
	}
}

// 非网关请求（本地直连/局域网端口）不参与该校验，沿用应用自身身份。
func TestACLAllowsSkipsNonGateway(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/api/audio?track=1", nil)
	if !aclAllows(r, "/vol1/1000/音乐/a.flac") {
		t.Fatal("非网关请求不应被 ACL 校验拦截")
	}
}

// 歌词类接口必须走逐用户 ACL：核对音频与歌词两个路径，任一不可读即拒绝。
func TestTrackACLAllowsCoversAudioAndLyric(t *testing.T) {
	oldAvailable := trimAPIAvailable
	defer func() { trimAPIAvailable = oldAvailable }()
	trimAPIAvailable = func() bool { return false }

	r := httptest.NewRequest(http.MethodGet, "/api/preview?track_id=x", nil)
	r = r.WithContext(context.WithValue(r.Context(), gatewayCtxKey{}, true))
	r.Header.Set("X-Trim-Userid", "1001")
	rec := map[string]any{"path": "/vol1/1000/音乐/a.flac", "lrc_path": "/vol1/1000/音乐/a.lrc"}
	if TrackACLAllows(r, codec.TrackFromObj(rec)) {
		t.Fatal("无法校验权限时歌词接口必须拒绝")
	}
	// 本地直连（无网关身份）沿用应用自身登录，不做逐用户 ACL。
	local := httptest.NewRequest(http.MethodGet, "/api/preview?track_id=x", nil)
	if !TrackACLAllows(local, codec.TrackFromObj(rec)) {
		t.Fatal("本地直连不应被网关 ACL 拦截")
	}
}

// 飞牛管理员不应被 checkUserACL 的误报拦截；普通用户仍按接口结果拦截。
func TestACLAllowsAdminBypassAndUserDeny(t *testing.T) {
	oldAvailable, oldCheck := trimAPIAvailable, checkUserACL
	trimAPIAvailable = func() bool { return true }
	checkUserACL = func(_ context.Context, uid int, paths []string) ([]trimapi.ACL, error) {
		return []trimapi.ACL{{Path: paths[0], Readable: false}}, nil
	}
	defer func() { trimAPIAvailable, checkUserACL = oldAvailable, oldCheck }()

	adminReq := httptest.NewRequest(http.MethodGet, "/api/lyrics?track=1", nil)
	adminReq = adminReq.WithContext(context.WithValue(adminReq.Context(), gatewayCtxKey{}, true))
	adminReq.Header.Set("X-Trim-Userid", "1000")
	adminReq.Header.Set("X-Trim-Isadmin", "true")
	if !aclAllows(adminReq, "/vol1/1000/音乐/a.flac") {
		t.Fatal("网关管理员不应被 checkUserACL 拦截")
	}

	userReq := httptest.NewRequest(http.MethodGet, "/api/lyrics?track=1", nil)
	userReq = userReq.WithContext(context.WithValue(userReq.Context(), gatewayCtxKey{}, true))
	userReq.Header.Set("X-Trim-Userid", "1001")
	if aclAllows(userReq, "/vol1/1000/音乐/a.flac") {
		t.Fatal("普通用户在 checkUserACL 返回不可读时必须被拦截")
	}
}

// 库内软链指向根外私有文件：ACL 必须同时校验逻辑路径与真实目标，不能只查逻辑
// 路径就放行，否则访客对音乐根有读权限时能跟随软链读到根外文件。
func TestACLAllowsDeniesSymlinkRealTarget(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.flac")
	if err := os.WriteFile(secret, []byte("fLaC"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link.flac")
	if err := os.Symlink(secret, link); err != nil {
		t.Skipf("本机不能建软链: %v", err)
	}

	oldAvail, oldCheck, oldShared, oldEnv := trimAPIAvailable, checkUserACL, getSharedFolders, authorizedPathEnv
	trimAPIAvailable = func() bool { return true }
	getSharedFolders = func(context.Context) ([]string, error) { return nil, nil }
	authorizedPathEnv = func() []string { return nil }
	defer func() {
		trimAPIAvailable, checkUserACL, getSharedFolders, authorizedPathEnv = oldAvail, oldCheck, oldShared, oldEnv
		resetACLGate(t)
	}()

	newReq := func() *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/api/audio?track=1", nil)
		r = r.WithContext(context.WithValue(r.Context(), gatewayCtxKey{}, true))
		r.Header.Set("X-Trim-Userid", "1001")
		return r
	}

	// 逻辑路径（root 内）放行、真实目标（outside 内）拒绝：必须拦截。
	// Windows 8.3 短名临时目录下，EvalSymlinks 返回的长名与 outside 字面不同，
	// 模拟网关时要同时按短名与展开后的真实路径判断。
	outsideReal, err := filepath.EvalSymlinks(outside)
	if err != nil {
		outsideReal = outside
	}
	underOutside := func(p string) bool {
		if abs, aerr := filepath.Abs(p); aerr == nil {
			p = abs
		}
		for _, base := range []string{outside, outsideReal} {
			if core.SamePath(p, base) || core.PathHasPrefix(p, base) {
				return true
			}
		}
		return false
	}
	checkUserACL = func(_ context.Context, uid int, paths []string) ([]trimapi.ACL, error) {
		p := paths[0]
		return []trimapi.ACL{{Path: p, Readable: !underOutside(p)}}, nil
	}
	resetACLGate(t)
	if aclAllows(newReq(), link) {
		t.Fatal("软链真实目标在根外且 ACL 拒绝时必须拦截，不能只查逻辑路径放行")
	}

	// 真实目标也放行：才允许。
	checkUserACL = func(_ context.Context, uid int, paths []string) ([]trimapi.ACL, error) {
		return []trimapi.ACL{{Path: paths[0], Readable: true}}, nil
	}
	resetACLGate(t)
	if !aclAllows(newReq(), link) {
		t.Fatal("软链真实目标 ACL 放行时应允许")
	}
}
