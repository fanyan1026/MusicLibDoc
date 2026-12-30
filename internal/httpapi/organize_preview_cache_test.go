package httpapi

// 待整理预览缓存 key 隔离：管理员与访客/不同用户的缓存 key 必须隔离；
// TTL 命中、过期与显式失效由 app.Service 缓存测试覆盖。

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestOrganizePreviewCacheKeyIsolatesIdentityAndConfig(t *testing.T) {
	httpapiEnv(t)

	local := httptest.NewRequest(http.MethodGet, "/api/organize/preview", nil)
	viewer := viewerReq("1001", false)
	otherAdmin := viewerReq("1002", true)
	localKey := organizePreviewCacheKey(local)
	viewerKey := organizePreviewCacheKey(viewer)
	otherKey := organizePreviewCacheKey(otherAdmin)
	if localKey == viewerKey || localKey == otherKey || viewerKey == otherKey {
		t.Fatalf("不同身份缓存 key 不应相同：local=%q viewer=%q other=%q", localKey, viewerKey, otherKey)
	}
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		org, _ := cfg["organize"].(map[string]any)
		if org == nil {
			org = map[string]any{}
		}
		org["inbox"] = "/inbox2"
		org["root"] = "/lib"
		cfg["organize"] = org
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if changed := organizePreviewCacheKey(local); changed == localKey {
		t.Fatalf("整理配置变化后缓存 key 应变化：%q", changed)
	}
}
