package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func trustedGatewayRequest(path, userID string, admin bool) *http.Request {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req = req.WithContext(context.WithValue(req.Context(), gatewayCtxKey{}, true))
	req.Header.Set("X-Trim-Userid", userID)
	if admin {
		req.Header.Set("X-Trim-Isadmin", "1")
	}
	return req
}

func TestLibraryCacheKeyDimensions(t *testing.T) {
	anon := httptest.NewRequest(http.MethodGet, "/api/library", nil)
	base := libraryViewCacheKey("rev1", false, false, false, anon)
	if base != libraryViewCacheKey("rev1", false, false, false, anon) {
		t.Fatal("相同输入应生成相同缓存键")
	}
	if got := libraryViewCacheKey("rev2", false, false, false, anon); got == base {
		t.Fatal("曲库 revision 必须进入缓存键")
	}
	if got := libraryViewCacheKey("rev1", true, false, false, anon); got == base {
		t.Fatal("viewer 必须进入缓存键")
	}
	if got := libraryViewCacheKey("rev1", false, true, false, anon); got == base {
		t.Fatal("skeleton 必须进入缓存键")
	}
	if got := libraryViewCacheKey("rev1", false, true, true, anon); got == libraryViewCacheKey("rev1", false, true, false, anon) {
		t.Fatal("compact 必须进入缓存键")
	}
	user1 := trustedGatewayRequest("/api/library", "u1", true)
	user2 := trustedGatewayRequest("/api/library", "u2", true)
	user1Key := libraryViewCacheKey("rev1", false, false, false, user1)
	if user1Key == base || user1Key == libraryViewCacheKey("rev1", false, false, false, user2) {
		t.Fatal("网关用户必须进入缓存键")
	}
}

func TestTracksCacheKeyDimensions(t *testing.T) {
	anon := httptest.NewRequest(http.MethodGet, "/api/tracks", nil)
	base := tracksViewCacheKey(false, anon)
	if base != tracksViewCacheKey(false, anon) {
		t.Fatal("相同输入应生成相同缓存键")
	}
	if got := tracksViewCacheKey(true, anon); got == base {
		t.Fatal("viewer 必须进入曲目缓存键")
	}
	user1 := trustedGatewayRequest("/api/tracks", "u1", true)
	user2 := trustedGatewayRequest("/api/tracks", "u2", true)
	user1Key := tracksViewCacheKey(false, user1)
	if user1Key == base || user1Key == tracksViewCacheKey(false, user2) {
		t.Fatal("网关用户必须进入曲目缓存键")
	}
	if tracksViewCacheKey(false, anon) == libraryViewCacheKey("rev1", false, false, false, anon) {
		t.Fatal("library 与 tracks 不应共用缓存命名空间")
	}
}
