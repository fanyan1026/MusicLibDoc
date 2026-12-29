package httpapi

// 待整理预览缓存：短 TTL 命中时不再重复遍历；文件变化过期或显式失效后要重新收集；
// 管理员与访客/不同用户的缓存 key 必须隔离，不能把管理员路径误发给访客。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestOrganizePreviewCacheHitExpireAndInvalidate(t *testing.T) {
	env := setupIntakeEnv(t, false)
	oldTTL := organizePreviewTTL
	organizePreviewTTL = 5 * time.Second
	invalidateOrganizePreview()
	t.Cleanup(func() {
		organizePreviewTTL = oldTTL
		invalidateOrganizePreview()
	})

	previewTotal := func() int {
		rec := serveAdmin(t, "GET", "/api/organize/preview", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("预览应 200，实际 %d：%s", rec.Code, rec.Body.String())
		}
		var body struct {
			Summary struct {
				Total int `json:"total"`
			} `json:"summary"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("响应应为 JSON：%v", err)
		}
		return body.Summary.Total
	}

	if got := previewTotal(); got != 0 {
		t.Fatalf("初始空目录 total 应为 0，实际 %d", got)
	}
	writeFile(t, env.inbox+"/fresh.mp3", "x")
	if got := previewTotal(); got != 0 {
		t.Fatalf("TTL 内应命中缓存保持 0，实际 %d", got)
	}

	// 把缓存时间拨到过期，模拟 TTL 到期后重新扫盘。
	organizePreviewCache.mu.Lock()
	organizePreviewCache.at = time.Now().Add(-time.Hour)
	organizePreviewCache.mu.Unlock()
	if got := previewTotal(); got != 1 {
		t.Fatalf("缓存过期后应看到新文件 total=1，实际 %d", got)
	}

	invalidateOrganizePreview()
	writeFile(t, env.inbox+"/second.mp3", "x")
	if got := previewTotal(); got != 2 {
		t.Fatalf("显式失效后应重新收集 total=2，实际 %d", got)
	}
}

func TestOrganizePreviewCacheKeyIsolatesIdentityAndConfig(t *testing.T) {
	httpapiEnv(t)
	invalidateOrganizePreview()
	t.Cleanup(invalidateOrganizePreview)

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
