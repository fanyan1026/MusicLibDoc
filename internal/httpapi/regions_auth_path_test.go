package httpapi

// 地区分类接口与登录限流的路径测试。
//
// 地区表直接决定「新艺人落到哪个目录」，页面显示和实际落位必须同源；
// 登录限流决定「暴力破解能不能撑爆内存」，锁定/淘汰规则写错的代价是内存或安全。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/seed"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func postJSON(t *testing.T, path string, body string) *httptest.ResponseRecorder {
	t.Helper()
	return serveAdmin(t, http.MethodPost, path, body)
}

func getJSON(t *testing.T, path string) (int, map[string]interface{}) {
	t.Helper()
	rec := serveAdmin(t, http.MethodGet, path, "")
	var out map[string]interface{}
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("GET %s 应返回 JSON：%v（%q）", path, err, rec.Body.String())
		}
	}
	return rec.Code, out
}

// 地区表：内置清单只计数不铺到列表里；识别到的艺人要给出分类，
// 识别不出国家码的计入 unmapped，总数必须对得上。
func TestRegionsListFromCache(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	stubLibrary(t)

	key := organize.NormArtistKey("周杰伦")
	t.Cleanup(func() {
		_, _ = organize.UpdateRegionCache(func(cur map[string]seed.RegionEntry) {
			delete(cur, key)
			delete(cur, organize.NormArtistKey("ZZZ Unknown"))
		})
	})
	if _, err := organize.UpdateRegionCache(func(cur map[string]seed.RegionEntry) {
		cur[key] = seed.RegionEntry{Name: "周杰伦", Code: "CN", Area: "China", Source: "musicbrainz", At: 111}
		// 识别失败（没有国家码）且不是汉字名的条目必须被计入兜底，提醒用户手工处理。
		cur[organize.NormArtistKey("ZZZ Unknown")] = seed.RegionEntry{Name: "ZZZ Unknown", Source: "musicbrainz", At: 222}
	}); err != nil {
		t.Fatalf("写地区缓存失败：%v", err)
	}

	code, body := getJSON(t, "/api/artist-regions")
	if code != http.StatusOK {
		t.Fatalf("地区表应 200，实际 %d", code)
	}
	builtin := int(core.NumOr(body["builtin"], -1))
	total := int(core.NumOr(body["total"], -1))
	shown := int(core.NumOr(body["shown"], -1))
	if builtin < 0 || shown < 1 {
		t.Fatalf("列表应包含识别结果：builtin=%d total=%d shown=%d", builtin, total, shown)
	}
	// 内置清单条目只计数不铺到列表里，所以 total 等于列表长度（未截断时）。
	if total != shown {
		t.Fatalf("total 应等于未截断的列表长度：total=%d shown=%d", total, shown)
	}
	if builtin == 0 {
		t.Fatal("内置清单条目应被单独计数（不铺到列表里），builtin 不应为 0")
	}
	if int(core.NumOr(body["unmapped"], -1)) < 0 {
		t.Fatalf("unmapped 字段缺失：%v", body["unmapped"])
	}

	items, _ := body["items"].([]interface{})
	var jay, nameless map[string]interface{}
	for _, it := range items {
		m, _ := it.(map[string]interface{})
		switch m["name"] {
		case "周杰伦":
			jay = m
		case "ZZZ Unknown":
			nameless = m
		}
	}
	if jay == nil || nameless == nil {
		t.Fatalf("识别结果应出现在列表里：%v", items)
	}
	if jay["code"] != "CN" || jay["area"] != "China" || jay["manual"] != false {
		t.Fatalf("条目字段不符：%v", jay)
	}
	if core.Str(jay["base"]) == "" || core.Str(jay["category"]) == "" {
		t.Fatalf("CN 应能映射到类别：%v", jay)
	}
	// 没有国家码时落到兜底类别（default），页面才不会显示空白。
	if got := core.Str(nameless["base"]); got == "" || got != core.Str(body["default"]) {
		t.Fatalf("无国家码应落到兜底类别 %q，实际 %q", core.Str(body["default"]), got)
	}
}

// 手工归类：写到配置 regions.manual 后列表立即显示 manual=true，传空类别即清除；
// 名字/类别带斜杠必须拒绝（会被当成路径分隔符落到意外目录）。
func TestRegionManualClassify(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	stubLibrary(t)

	key := organize.NormArtistKey("周杰伦")
	t.Cleanup(func() {
		_, _ = organize.UpdateRegionCache(func(cur map[string]seed.RegionEntry) { delete(cur, key) })
		_ = store.UpdateConfig(func(cfg map[string]any) error {
			cfg["organize"] = map[string]any{}
			return nil
		})
	})
	if _, err := organize.UpdateRegionCache(func(cur map[string]seed.RegionEntry) {
		cur[key] = seed.RegionEntry{Name: "周杰伦", Code: "CN", Source: "musicbrainz"}
	}); err != nil {
		t.Fatalf("写地区缓存失败：%v", err)
	}

	// 名字带斜杠是合作歌手的正常写法（如 Edward Maya/Violet Light），必须允许归类。
	rec := postJSON(t, "/api/artist-regions/manual", `{"artist":"a/b","category":"华语"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("带斜杠艺人名应可手工归类，实际 %d：%s", rec.Code, rec.Body.String())
	}
	rec = postJSON(t, "/api/artist-regions/manual", `{"artist":"a/b","category":""}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("清除带斜杠艺人归类应 200，实际 %d", rec.Code)
	}
	// 超长艺人名拒绝。
	longArtist := strings.Repeat("艺", 121)
	bodyLongArtist, _ := json.Marshal(map[string]string{"artist": longArtist, "category": "华语"})
	rec = postJSON(t, "/api/artist-regions/manual", string(bodyLongArtist))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("超长艺人名应 400，实际 %d", rec.Code)
	}
	if got := decodeErrCode(t, rec); got != "region_artist_invalid" {
		t.Fatalf("code=%q", got)
	}
	// 类别超长同样拒绝。
	longCat := ""
	for i := 0; i < 41; i++ {
		longCat += "华"
	}
	body, _ := json.Marshal(map[string]string{"artist": "周杰伦", "category": longCat})
	rec = postJSON(t, "/api/artist-regions/manual", string(body))
	if got := decodeErrCode(t, rec); got != "region_category_invalid" {
		t.Fatalf("超长类别应 region_category_invalid，实际 %q（%d）", got, rec.Code)
	}
	// 归一化后为空的艺人名（全是空格/符号）不能写进 manual map。
	rec = postJSON(t, "/api/artist-regions/manual", `{"artist":"---","category":"华语"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("归一化为空的艺人名应 400，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if got := decodeErrCode(t, rec); got != "region_artist_invalid" {
		t.Fatalf("归一化为空应 region_artist_invalid，实际 %q", got)
	}
	// 类别名必须能安全作为目录段：拒绝 . / .. 与控制字符。
	for _, badCat := range []string{".", "..", "华语\n恶意", "华语\x00"} {
		body, _ := json.Marshal(map[string]string{"artist": "周杰伦", "category": badCat})
		rec = postJSON(t, "/api/artist-regions/manual", string(body))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("非法类别 %q 应 400，实际 %d：%s", badCat, rec.Code, rec.Body.String())
		}
		if got := decodeErrCode(t, rec); got != "region_category_invalid" {
			t.Fatalf("非法类别 %q 应 region_category_invalid，实际 %q", badCat, got)
		}
	}

	// 正常归类：配置里存的是原始写法，键是归一化后的名字。
	rec = postJSON(t, "/api/artist-regions/manual", `{"artist":" 周杰伦 ","category":"华语"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("归类应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	cfg := store.LoadConfig()
	reg, _ := cfg["organize"].(map[string]any)["regions"].(map[string]any)
	man, _ := reg["manual"].(map[string]any)
	if core.Str(man["周杰伦"]) != "华语" {
		t.Fatalf("手工归类未写入配置：%#v", man)
	}

	_, body2 := getJSON(t, "/api/artist-regions")
	items, _ := body2["items"].([]interface{})
	found := false
	for _, it := range items {
		m, _ := it.(map[string]interface{})
		if m["name"] == "周杰伦" {
			found = true
			if m["manual"] != true || core.Str(m["category"]) != "华语" {
				t.Fatalf("列表应反映手工归类：%v", m)
			}
		}
	}
	if !found {
		t.Fatal("手工归类的艺人应出现在列表里")
	}

	// 传空类别 = 恢复自动判定。
	rec = postJSON(t, "/api/artist-regions/manual", `{"artist":"周杰伦","category":""}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("清除归类应 200，实际 %d", rec.Code)
	}
	reg, _ = store.LoadConfig()["organize"].(map[string]any)["regions"].(map[string]any)
	man, _ = reg["manual"].(map[string]any)
	if _, has := man["周杰伦"]; has {
		t.Fatalf("清除后不应还留着归类：%#v", man)
	}
}

// 忘记一条识别结果：缓存里没有要 404；空艺人名 400；删除后列表不再出现。
func TestRegionForget(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	stubLibrary(t)

	key := organize.NormArtistKey("遗忘我")
	if _, err := organize.UpdateRegionCache(func(cur map[string]seed.RegionEntry) {
		cur[key] = seed.RegionEntry{Name: "遗忘我", Code: "JP", Source: "musicbrainz"}
	}); err != nil {
		t.Fatalf("写地区缓存失败：%v", err)
	}

	if got := decodeErrCode(t, postJSON(t, "/api/artist-regions/forget", `{"artist":"  "}`)); got != "region_artist_missing" {
		t.Fatalf("空艺人名应 region_artist_missing，实际 %q", got)
	}
	rec := postJSON(t, "/api/artist-regions/forget", `{"artist":"不存在的艺人"}`)
	if rec.Code != http.StatusNotFound || decodeErrCode(t, rec) != "region_artist_not_cached" {
		t.Fatalf("未缓存应 404 region_artist_not_cached，实际 %d：%s", rec.Code, rec.Body.String())
	}

	rec = postJSON(t, "/api/artist-regions/forget", `{"artist":"遗忘我"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("删除应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if _, has := organize.LoadRegionCache()[key]; has {
		t.Fatal("删除后缓存里不应再有该艺人")
	}

	// 内置清单（source=local）里的艺人删缓存会自己回来：必须记进 regions.skip。
	cache := organize.LoadRegionCache()
	localKey := ""
	localName := ""
	keys := make([]string, 0, len(cache))
	for k := range cache {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if e := cache[k]; e.Source == "local" && e.Name != "" {
			localKey, localName = k, e.Name
			break
		}
	}
	if localKey == "" {
		t.Skip("内置清单为空，跳过 regions.skip 分支")
	}
	body, _ := json.Marshal(map[string]string{"artist": localName})
	rec = postJSON(t, "/api/artist-regions/forget", string(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("删除内置条目应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	reg, _ := store.LoadConfig()["organize"].(map[string]any)["regions"].(map[string]any)
	skip := core.ParseStringList(reg["skip"])
	if len(skip) == 0 || organize.NormArtistKey(skip[len(skip)-1]) != localKey {
		t.Fatalf("内置条目应记进 regions.skip：%#v", reg["skip"])
	}
	if _, has := organize.LoadRegionCache()[localKey]; has {
		t.Fatal("记进 skip 后不应再被清单补回来")
	}
}

// 库根一层文件夹名：跳过隐藏目录、排除目录与非目录，结果排序后给前端做候选。
func TestLibraryTopDirs(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	stubLibrary(t)

	root := t.TempDir()
	for _, name := range []string{"B", "A", ".hidden", "1"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["organize"] = map[string]any{"root": root}
		cfg["exclude_dirs"] = []interface{}{"1"}
		return nil
	}); err != nil {
		t.Fatalf("写配置失败：%v", err)
	}

	code, body := getJSON(t, "/api/library/top-dirs")
	if code != http.StatusOK {
		t.Fatalf("应 200，实际 %d", code)
	}
	names, _ := body["names"].([]interface{})
	got := make([]string, 0, len(names))
	for _, n := range names {
		got = append(got, core.Str(n))
	}
	if len(got) != 2 || got[0] != "A" || got[1] != "B" {
		t.Fatalf("一层目录=%v，应为 [A B]", got)
	}
	roots, _ := body["roots"].([]interface{})
	if len(roots) != 1 || core.Str(roots[0]) != root {
		t.Fatalf("roots=%v，应为 [%s]", roots, root)
	}

	// 根目录不存在时返回空名单而不是报错（配置写错不该让设置页崩）。
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["organize"] = map[string]any{"root": filepath.Join(root, "gone")}
		cfg["exclude_dirs"] = []interface{}{}
		return nil
	}); err != nil {
		t.Fatalf("写配置失败：%v", err)
	}
	code, body = getJSON(t, "/api/library/top-dirs")
	if code != http.StatusOK {
		t.Fatalf("根不存在也应 200，实际 %d", code)
	}
	if names, _ := body["names"].([]interface{}); len(names) != 0 {
		t.Fatalf("根不存在时应给空名单：%v", names)
	}
}

// 登录限流：连续失败到阈值即锁定；过窗口后记录被清理；表满且全锁定时
// 宁可拒绝新来源也不能清掉记录（否则换账号就能绕过限流）。
func TestLoginThrottleMap(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	m := map[string]*LoginTry{}
	for i := 0; i < LoginMaxFails; i++ {
		LoginFailMap(m, "u1")
		if i < LoginMaxFails-1 {
			if _, locked := LoginLockedMap(m, "u1"); locked {
				t.Fatalf("第 %d 次失败不应锁定", i+1)
			}
		}
	}
	if d, locked := LoginLockedMap(m, "u1"); !locked || d <= 0 {
		t.Fatalf("达到阈值应锁定，实际 locked=%v d=%v", locked, d)
	}

	// 登录成功清掉记录，解锁后立即可以再试。
	loginOKMap(m, "u1")
	if _, locked := LoginLockedMap(m, "u1"); locked {
		t.Fatal("登录成功后应清除失败记录")
	}

	// 窗口过期的记录会被 pruneLoginAttempts 清掉。
	stale := map[string]*LoginTry{"old": {First: time.Now().Add(-2 * loginWindow)}}
	pruneLoginAttempts(stale, time.Now())
	if len(stale) != 0 {
		t.Fatalf("过期记录应被清理：%#v", stale)
	}

	// 全部处于锁定期时 evictOldestUnlocked 必须返回 false。
	locked := map[string]*LoginTry{"a": {First: time.Now(), Lock: time.Now().Add(time.Hour)}}
	if evictOldestUnlocked(locked, time.Now()) {
		t.Fatal("锁定中的记录不能被淘汰")
	}
	// 有未锁定的旧记录时淘汰它。
	mixed := map[string]*LoginTry{
		"old":  {First: time.Now().Add(-time.Minute)},
		"new":  {First: time.Now()},
		"lock": {First: time.Now(), Lock: time.Now().Add(time.Hour)},
	}
	if !evictOldestUnlocked(mixed, time.Now()) {
		t.Fatal("应淘汰最旧的未锁定记录")
	}
	if _, has := mixed["old"]; has {
		t.Fatalf("淘汰的应是最旧条目：%#v", mixed)
	}
	if _, has := mixed["lock"]; !has {
		t.Fatal("锁定中的条目不能被淘汰")
	}

	// 表已满且新 key 未命中：不新增记录（避免被大量伪造账号撑爆内存）。
	full := map[string]*LoginTry{}
	for i := 0; i < LoginMaxEntries; i++ {
		full[core.Str(i)] = &LoginTry{First: time.Now(), Lock: time.Now().Add(time.Hour)}
	}
	LoginFailMap(full, "brand-new")
	if _, has := full["brand-new"]; has {
		t.Fatal("表满且全锁定时不应新增记录")
	}
	if _, locked := LoginLockedMap(full, "brand-new"); !locked {
		t.Fatal("表满且全锁定时新来源应被视为锁定")
	}
}

// 客户端 IP：Unix Socket（无 host:port）退化为 gateway；可信代理才采信 XFF，
// 且从右往左跳过可信代理，取第一跳真实地址。
func TestClientIPResolution(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "8.8.4.4:1234"
	if got := ClientIP(r); got != "8.8.4.4" {
		t.Fatalf("普通连接 ClientIP=%q", got)
	}
	r.RemoteAddr = ""
	if got := ClientIP(r); got != "gateway" {
		t.Fatalf("无 RemoteAddr 应为 gateway，实际 %q", got)
	}
	r.RemoteAddr = "unix-socket"
	if got := ClientIP(r); got != "gateway" {
		t.Fatalf("unix socket 应为 gateway，实际 %q", got)
	}

	r.RemoteAddr = "127.0.0.1:5000"
	r.Header.Set("X-Forwarded-For", "203.0.113.9, 127.0.0.1")
	if got := ClientIP(r); got != "203.0.113.9" {
		t.Fatalf("可信代理应采信 XFF 第一跳真实地址，实际 %q", got)
	}
	// 不可信来源带 XFF 也不能被采信（否则限流可被伪造）。
	r.RemoteAddr = "8.8.4.4:1234"
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	if got := ClientIP(r); got != "8.8.4.4" {
		t.Fatalf("不可信来源不应采信 XFF，实际 %q", got)
	}

	if got := LoginPeerKey(r); got != "8.8.4.4" {
		t.Fatalf("登录限流键应带 IP，实际 %q", got)
	}
	// 网关模式下 RemoteAddr 为空（Unix Socket）：限流桶必须换成网关用户，
	// 否则任意一个用户连错几次就锁死全站登录。
	gw := httptest.NewRequest(http.MethodGet, "/", nil)
	gw.RemoteAddr = ""
	gw.Header.Set("X-Trim-Userid", "1000")
	gw = gw.WithContext(context.WithValue(gw.Context(), gatewayCtxKey{}, true))
	if got := LoginPeerKey(gw); got != "gw:1000" {
		t.Fatalf("网关请求应按用户维度限流，实际 %q", got)
	}
}

// Cookie 属性：HttpOnly/Path 必须始终一致，SameSite 必须是 Lax；
// 登录 Cookie 在 HTTPS 下才加 Secure。
func TestSetCookieAttributes(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "http://example.com/api/login", nil)
	rec := httptest.NewRecorder()
	setCookie(rec, r, "ml_session", "tok", 3600)
	raw := rec.Header().Get("Set-Cookie")
	for _, want := range []string{"HttpOnly", "SameSite=Lax", "Path=/"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("Set-Cookie 应包含 %s：%q", want, raw)
		}
	}
	if strings.Contains(raw, "Secure") {
		t.Fatalf("HTTP 下不应加 Secure：%q", raw)
	}

	// 可信代理标记了 X-Forwarded-Proto: https 时按 HTTPS 处理。
	r.Header.Set("X-Forwarded-Proto", "https")
	r.RemoteAddr = "127.0.0.1:5000"
	if !SecureCookie(r) {
		t.Fatal("可信代理的 https 转发应视为安全连接")
	}

	// MaxAge<=0 的删除 Cookie 也要带同样的属性。
	rec = httptest.NewRecorder()
	setCookie(rec, httptest.NewRequest(http.MethodPost, "/", nil), "ml_session", "", -1)
	if !strings.Contains(rec.Header().Get("Set-Cookie"), "HttpOnly") {
		t.Fatalf("删除 Cookie 也应带 HttpOnly：%q", rec.Header().Get("Set-Cookie"))
	}
}

// 只读访客能看文件夹名，但不能看到音乐目录的 NAS 绝对路径（roots）。
func TestLibraryTopDirsRedactsRootsForViewer(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	stubLibrary(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "A"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["organize"] = map[string]any{"root": root}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/library/top-dirs", nil)
	req.Header.Set("X-Trim-Userid", "1001")
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, req.WithContext(
		context.WithValue(req.Context(), gatewayCtxKey{}, true)))
	if rec.Code != http.StatusOK {
		t.Fatalf("应 200，实际 %d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if roots, _ := body["roots"].([]interface{}); len(roots) != 0 {
		t.Fatalf("访客不该看到绝对路径，实际 %v", roots)
	}
	if names, _ := body["names"].([]interface{}); len(names) == 0 {
		t.Fatalf("文件夹名仍应给访客：%v", body)
	}
}

// 地区识别任务写入磁盘缓存不会改动配置或曲库版本，统计缓存键必须包含
// 地区缓存版本，否则分类统计会一直返回识别前的旧结果。
func TestLibraryStatsCacheKeyTracksRegionCache(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	cfg := store.LoadConfig()
	before := libraryStatsCacheKey(cfg)
	if _, err := organize.UpdateRegionCache(func(cur map[string]seed.RegionEntry) {
		cur["test-cache-version-artist"] = seed.RegionEntry{Code: "CN", Source: "musicbrainz"}
	}); err != nil {
		t.Fatal(err)
	}
	after := libraryStatsCacheKey(cfg)
	if before == after {
		t.Fatalf("地区缓存更新后统计缓存键未变化：%s", before)
	}
}
