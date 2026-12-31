package jobs

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func resetPreviewCache(t *testing.T) {
	t.Helper()
	previewCache.Lock()
	previewCache.m = map[string]previewCacheEntry{}
	previewCache.lastPrune = time.Time{}
	previewCache.Unlock()
}

// 同一专辑、同一 forceAll、同一数据版本应命中缓存；平台开关变化应失效。
func TestPreviewCacheKeyAndHit(t *testing.T) {
	resetPreviewCache(t)
	cfg := map[string]any{"providers": map[string]any{"lrclib": true, "netease": true}}
	k := previewCacheKey("al1", false, testRuntime(cfg))
	if k != previewCacheKey("al1", false, testRuntime(map[string]any{"providers": map[string]any{"lrclib": true, "netease": true}})) {
		t.Fatal("同样的键参数应生成相同键")
	}
	if k == previewCacheKey("al1", true, testRuntime(cfg)) {
		t.Fatal("forceAll 不同应换键")
	}
	if k == previewCacheKey("al2", false, testRuntime(cfg)) {
		t.Fatal("专辑不同应换键")
	}
	off := map[string]any{"providers": map[string]any{"lrclib": true, "netease": false}}
	if k == previewCacheKey("al1", false, testRuntime(off)) {
		t.Fatal("平台开关变化应换键")
	}

	val := albumPreview{OK: true, Items: []trackPreviewItem{{ID: "x"}}}
	previewCachePut(k, val)
	got, ok := previewCacheGet(k)
	if !ok {
		t.Fatal("写入后应命中")
	}
	if len(got.Items) != 1 {
		t.Fatalf("缓存内容被破坏：%v", got.Items)
	}
	// 返回的是深拷贝：调用方改返回值不应污染缓存。
	got.Items[0].ID = "changed"
	again, _ := previewCacheGet(k)
	if again.Items[0].ID != "x" {
		t.Fatal("缓存应返回深拷贝")
	}
}

// 过期项应失效。
func TestPreviewCacheExpiry(t *testing.T) {
	resetPreviewCache(t)
	k := "exp|k"
	previewCachePut(k, albumPreview{OK: true})
	previewCache.Lock()
	e := previewCache.m[k]
	e.at = time.Now().Add(-2 * previewCacheTTL)
	previewCache.m[k] = e
	previewCache.Unlock()
	if _, ok := previewCacheGet(k); ok {
		t.Fatal("过期项不应命中")
	}
}

// 过期项按时间窗口批量清理，不再每次 Put 都遍历整表；条目数超过上限时收缩。
func TestPreviewCachePruneWindowAndBound(t *testing.T) {
	resetPreviewCache(t)
	now := time.Now()
	previewCache.Lock()
	previewCache.m["expired"] = previewCacheEntry{at: now.Add(-2 * previewCacheTTL), val: albumPreview{OK: true}}
	previewCache.m["fresh"] = previewCacheEntry{at: now, val: albumPreview{OK: true}}
	previewCache.lastPrune = now
	previewCache.Unlock()

	// 窗口内且未超上限：Put 不应触发全表遍历。
	previewCachePut("new", albumPreview{OK: true})
	previewCache.Lock()
	if _, ok := previewCache.m["expired"]; !ok {
		previewCache.Unlock()
		t.Fatal("清理窗口内不应每次 Put 都遍历整表")
	}
	previewCache.lastPrune = now.Add(-2 * previewCachePruneInterval)
	previewCache.Unlock()

	previewCachePut("new2", albumPreview{OK: true})
	previewCache.Lock()
	_, expiredOK := previewCache.m["expired"]
	_, freshOK := previewCache.m["fresh"]
	if expiredOK || !freshOK {
		previewCache.Unlock()
		t.Fatalf("清理窗口到达后应只删过期项：expired=%v fresh=%v", expiredOK, freshOK)
	}
	previewCache.Unlock()

	resetPreviewCache(t)
	for i := 0; i < previewCacheMaxEntries+16; i++ {
		previewCachePut(fmt.Sprintf("k%d", i), albumPreview{OK: true})
	}
	previewCache.Lock()
	n := len(previewCache.m)
	_, latestOK := previewCache.m[fmt.Sprintf("k%d", previewCacheMaxEntries+15)]
	previewCache.Unlock()
	if n > previewCacheMaxEntries {
		t.Fatalf("缓存条目应有权重上限：%d > %d", n, previewCacheMaxEntries)
	}
	if !latestOK {
		t.Fatal("上限收缩后应保留刚写入的条目")
	}
}

// 预览契约：类型化后 JSON 字段名、可选字段省略规则与任务摘要保持一致。
func TestPreviewJSONContract(t *testing.T) {
	p := albumPreview{
		OK: true, AlbumID: "al1", AlbumName: "专辑", Artist: "歌手", Matched: true, State: "matched", Tracks: 1,
		Platform: &previewPlatform{Source: "netease", ID: "1", Name: "专辑", SongsTotal: 1},
		Items: []trackPreviewItem{{
			ID: "t1", Name: "歌", Status: "existing", Action: "cover", Reason: "差异较大",
			Local:     &previewLocal{Text: "[00:01.00]词", Lines: 1, Coverage: 1, Sync: true},
			Candidate: &previewCandidate{Source: "netease", ID: "c1", Title: "歌", Lines: 2, Text: "词"},
			Diff:      &previewDiff{Sim: 0.5, LineDelta: 1, CandLines: 2},
		}},
		Counts: &albumPreviewCounts{Total: 1, Cover: 1},
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"ok", "album_id", "album_name", "artist", "matched", "state", "tracks", "platform", "items", "counts"} {
		if _, ok := got[k]; !ok {
			t.Fatalf("缺少顶层字段 %q：%s", k, raw)
		}
	}
	for _, k := range []string{"cached", "message"} {
		if _, ok := got[k]; ok {
			t.Fatalf("空字段 %q 应省略：%s", k, raw)
		}
	}
	item := got["items"].([]any)[0].(map[string]any)
	for _, k := range []string{"id", "name", "status", "action", "reason", "local", "candidate", "diff"} {
		if _, ok := item[k]; !ok {
			t.Fatalf("缺少曲目字段 %q：%s", k, raw)
		}
	}
	if got["platform"].(map[string]any)["songs_total"] != float64(1) {
		t.Fatalf("platform 字段序列化错误：%s", raw)
	}
	sum := previewSummary(p)
	if sum["album_id"] != "al1" || sum["counts"] == nil || sum["items"] == nil {
		t.Fatalf("摘要转换错误：%v", sum)
	}

	// 未匹配：不应出现 platform/items/counts，message 保留。
	unmatched := albumPreview{OK: true, AlbumID: "al2", Matched: false, Message: "未匹配", Tracks: 1}
	raw, _ = json.Marshal(unmatched)
	got = nil
	_ = json.Unmarshal(raw, &got)
	if got["message"] != "未匹配" {
		t.Fatalf("未匹配提示丢失：%s", raw)
	}
	for _, k := range []string{"platform", "items", "counts"} {
		if _, ok := got[k]; ok {
			t.Fatalf("未匹配不应输出 %q：%s", k, raw)
		}
	}
}
