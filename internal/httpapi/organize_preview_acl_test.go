package httpapi

// 整理预览的逐文件 ACL 必须作用在收集阶段：summary/inbox_total 与 items
// 使用同一份可见文件集合，不能把无权目录的数量从汇总里带出去。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fanyan1026/MusicLibDoc/internal/trimapi"
)

func TestOrganizePreviewACLScopesSummary(t *testing.T) {
	env := setupIntakeEnv(t, false)
	allowed := filepath.Join(env.inbox, "allowed.mp3")
	secret := filepath.Join(env.inbox, "secret.mp3")
	writeFile(t, allowed, "x")
	writeFile(t, secret, "x")

	oldAvail, oldCheck, oldShared, oldEnv := trimAPIAvailable, checkUserACL, getSharedFolders, authorizedPathEnv
	trimAPIAvailable = func() bool { return true }
	getSharedFolders = func(context.Context) ([]string, error) { return nil, nil }
	authorizedPathEnv = func() []string { return nil }
	// ACL 会先查逻辑路径再查解析后的真实路径；Windows 8.3 短名临时目录下
	// 两者字面不同，模拟网关时要同时认这两个写法。
	variants := func(p string) []string {
		out := []string{filepath.Clean(p)}
		if real, err := filepath.EvalSymlinks(p); err == nil {
			out = append(out, filepath.Clean(real))
		}
		return out
	}
	inboxPaths := append(variants(env.inbox), variants(allowed)...)
	checkUserACL = func(_ context.Context, uid int, paths []string) ([]trimapi.ACL, error) {
		p := filepath.Clean(paths[0])
		allow := false
		for _, cand := range inboxPaths {
			if strings.EqualFold(p, cand) {
				allow = true
				break
			}
		}
		return []trimapi.ACL{{Path: paths[0], Readable: allow}}, nil
	}
	resetACLGate(t)
	t.Cleanup(func() {
		trimAPIAvailable, checkUserACL, getSharedFolders, authorizedPathEnv = oldAvail, oldCheck, oldShared, oldEnv
		resetACLGate(t)
	})

	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, viewerReq("1000", false))
	if rec.Code != http.StatusOK {
		t.Fatalf("访客预览应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应应为 JSON：%v", err)
	}
	items, _ := body["items"].([]interface{})
	if len(items) != 1 {
		t.Fatalf("无权文件应被过滤，实际 items=%v", items)
	}
	item, _ := items[0].(map[string]interface{})
	if got := stringField(item, "src"); got != "allowed.mp3" {
		t.Fatalf("访客应只看到文件名 allowed.mp3，实际 %q", got)
	}
	sum, _ := body["summary"].(map[string]interface{})
	if sum["total"] != float64(1) || sum["inbox_total"] != float64(1) {
		t.Fatalf("summary 必须只统计可见文件，实际 %v", sum)
	}
	bucketSum := 0.0
	for _, k := range []string{"ready", "warned", "conflicts", "uncertain"} {
		if n, ok := sum[k].(float64); ok {
			bucketSum += n
		}
	}
	if bucketSum != 1 {
		t.Fatalf("分类计数合计应与 total 一致，实际 %v", sum)
	}
}

func stringField(m map[string]interface{}, key string) string {
	v, _ := m[key].(string)
	return v
}
