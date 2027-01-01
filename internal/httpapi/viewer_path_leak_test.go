package httpapi

// 访客路径脱敏回归：最近入库的 album_key 与试听错误响应都不能泄露绝对路径。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func viewerGetRequest(path string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Header.Set("X-Trim-Userid", "2000")
	return r.WithContext(context.WithValue(r.Context(), gatewayCtxKey{}, true))
}

func TestIntakeRecentHidesAlbumPathFromViewer(t *testing.T) {
	httpapiEnv(t)
	stubLibrary(t)

	root := t.TempDir()
	albumDir := filepath.Join(root, "歌手", "专辑")
	dst := filepath.Join(albumDir, "歌.mp3")
	led, err := intake.Default()
	if err != nil {
		t.Fatalf("账本不可用：%v", err)
	}
	if _, err := led.Add(intake.Entry{
		Source: intake.SourceAuto, Src: filepath.Join(root, "inbox", "歌.mp3"), Dst: dst,
		Status: intake.StatusPlaced,
	}); err != nil {
		t.Fatalf("写入账本失败：%v", err)
	}

	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, viewerGetRequest("/api/intake/recent?limit=10"))
	if rec.Code != http.StatusOK {
		t.Fatalf("访客读取最近入库应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应应为 JSON：%v", err)
	}
	items, _ := body["items"].([]interface{})
	if len(items) != 1 {
		t.Fatalf("应返回 1 条最近入库：%v", body)
	}
	item, _ := items[0].(map[string]interface{})
	key := core.Str(item["album_key"])
	if key == "" || !strings.HasPrefix(key, "album-") {
		t.Fatalf("访客 album_key 应为脱敏哈希，实际 %q：%v", key, item)
	}
	if strings.Contains(key, root) || strings.Contains(key, string(filepath.Separator)) {
		t.Fatalf("访客 album_key 不应包含路径：%q", key)
	}
	if item["album_count"] != float64(1) {
		t.Fatalf("album_count 仍应按原目录统计：%v", item)
	}

	// 管理员仍拿完整目录路径，保持旧前端行为不变。
	admin := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(admin, newAdminRequest(http.MethodGet, "/api/intake/recent?limit=10", ""))
	if admin.Code != http.StatusOK {
		t.Fatalf("管理员读取最近入库应 200，实际 %d：%s", admin.Code, admin.Body.String())
	}
	var adminBody map[string]interface{}
	if err := json.Unmarshal(admin.Body.Bytes(), &adminBody); err != nil {
		t.Fatalf("管理员响应应为 JSON：%v", err)
	}
	adminItems, _ := adminBody["items"].([]interface{})
	if len(adminItems) != 1 {
		t.Fatalf("管理员应返回 1 条最近入库：%v", adminBody)
	}
	adminItem, _ := adminItems[0].(map[string]interface{})
	if got := core.Str(adminItem["album_key"]); got != filepath.ToSlash(albumDir) {
		t.Fatalf("管理员 album_key 应保持完整目录，实际 %q", got)
	}
}

// 最近入库的备注文本与结构化参数也不能向只读访客泄露绝对路径：
// 顶层 src/dst/path 已脱敏，note 与 note_parts 里嵌入的路径必须一并收掉。
func TestIntakeNoteHidesPathFromViewer(t *testing.T) {
	httpapiEnv(t)
	root := t.TempDir()
	src := filepath.Join(root, "inbox", "歌.mp3")
	dst := filepath.Join(root, "lib", "歌.mp3")
	e := intake.Entry{
		Src:    src,
		Dst:    dst,
		Status: intake.StatusPlaced,
		Note:   "歌词没复制过去（源文件不存在）：" + src,
		NoteParts: []intake.NotePart{
			{Text: "歌词没复制过去：" + src, Code: "organize_lyric_source_missing",
				Params: map[string]any{"path": src}},
			{Text: "目标不可写：" + dst, Code: "organize_lyric_copy_failed",
				Params: map[string]any{"detail": "打开 " + dst + " 权限不足"}},
		},
	}

	viewer := viewerGetRequest("/api/intake/recent")
	vItem := app.New().Intake.BuildItem(e, nil, nil, GatewayViewer(viewer))
	vRaw, _ := json.Marshal(vItem)
	if strings.Contains(string(vRaw), root) {
		t.Fatalf("访客备注/参数泄露根目录：%s", vRaw)
	}
	vNote := vItem.Note
	if strings.Contains(vNote, root) {
		t.Fatalf("访客 note 泄露根目录：%q", vNote)
	}
	if !strings.HasSuffix(vNote, filepath.Base(src)) {
		t.Fatalf("访客 note 路径应替换为文件名，实际 %q", vNote)
	}
	if len(vItem.NoteParts) != 2 {
		t.Fatalf("访客应保留两段备注，实际 %v", vItem.NoteParts)
	}
	for _, part := range vItem.NoteParts {
		for _, v := range part.NoteParams {
			if strings.Contains(core.Str(v), root) {
				t.Fatalf("访客 note_params 泄露路径：%v", part.NoteParams)
			}
		}
	}

	// 管理员保留完整路径用于排障。
	admin := newAdminRequest(http.MethodGet, "/api/intake/recent", "")
	aItem := app.New().Intake.BuildItem(e, nil, nil, GatewayViewer(admin))
	if aItem.Note != e.Note {
		t.Fatalf("管理员 note 应保留原文，实际 %q", aItem.Note)
	}
	if len(aItem.NoteParts) != 2 {
		t.Fatalf("管理员应保留两段备注，实际 %v", aItem.NoteParts)
	}
	if core.Str(aItem.NoteParts[0].NoteParams["path"]) != src {
		t.Fatalf("管理员 note_params.path 应保留完整路径，实际 %v", aItem.NoteParts[0].NoteParams)
	}
}

// sidecar 失败的新目标路径不在 Src/Dst/Sidecars（未落位），hints 覆盖不到；
// 备注文本与结构化参数必须按任意绝对路径形态脱敏，不能把新目标目录漏给只读访客。
func TestIntakeNoteHidesUnlistedTargetFromViewer(t *testing.T) {
	httpapiEnv(t)
	root := t.TempDir()
	newDir := filepath.Join(root, "newlib")
	newDst := filepath.Join(newDir, "歌.lrc")
	e := intake.Entry{
		Src:    filepath.Join(root, "inbox", "歌.mp3"),
		Dst:    filepath.Join(root, "lib", "歌.mp3"),
		Status: intake.StatusPlaced,
		Note:   "封面复制失败，新目标：" + newDst,
		NoteParts: []intake.NotePart{
			{Text: "封面复制失败：" + newDst, Code: "organize_cover_target_appeared",
				Params: map[string]any{
					"detail": "打开 " + newDst + " 时目标已存在",
					"dir":    newDir,
					"nested": map[string]any{"path": newDst},
					"alt":    []interface{}{newDst},
				}},
		},
	}

	viewer := viewerGetRequest("/api/intake/recent")
	vItem := app.New().Intake.BuildItem(e, nil, nil, GatewayViewer(viewer))
	vRaw, _ := json.Marshal(vItem)
	if strings.Contains(string(vRaw), newDir) {
		t.Fatalf("访客泄露未落位新目标目录：%s", vRaw)
	}
	if !strings.Contains(string(vRaw), filepath.Base(newDst)) {
		t.Fatalf("访客应保留文件名，实际 %s", vRaw)
	}

	// 管理员保留完整新目标路径用于排障。
	admin := newAdminRequest(http.MethodGet, "/api/intake/recent", "")
	aItem := app.New().Intake.BuildItem(e, nil, nil, GatewayViewer(admin))
	if !strings.Contains(aItem.Note, newDst) {
		t.Fatalf("管理员 note 应保留新目标路径：%q", aItem.Note)
	}
}

// CUE 列表的错误分支也不能把配置的完整目录路径回给只读访客。
func TestCueListErrorHidesPathFromViewer(t *testing.T) {
	httpapiEnv(t)
	stubLibrary(t)
	root := t.TempDir()
	missing := filepath.Join(root, "private-inbox", "missing")
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		org, _ := cfg["organize"].(map[string]any)
		if org == nil {
			org = map[string]any{}
			cfg["organize"] = org
		}
		org["inbox"] = missing
		cfg["music_dirs"] = []interface{}{root}
		return nil
	}); err != nil {
		t.Fatalf("写配置失败：%v", err)
	}
	waitDirCheckIdle(t)

	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, viewerGetRequest("/api/cue/list"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("不存在的待整理目录应 400，实际 %d：%s", rec.Code, rec.Body.String())
	}
	raw := rec.Body.String()
	if strings.Contains(raw, root) || strings.Contains(raw, filepath.ToSlash(root)) || strings.Contains(raw, "private-inbox") {
		t.Fatalf("访客错误响应泄露绝对目录：%s", raw)
	}

	admin := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(admin, newAdminRequest(http.MethodGet, "/api/cue/list", ""))
	if admin.Code != http.StatusBadRequest || !strings.Contains(admin.Body.String(), "private-inbox") {
		t.Fatalf("管理员应仍能看到完整目录诊断，实际 %d：%s", admin.Code, admin.Body.String())
	}
}

func TestAudioErrorHidesPathFromViewer(t *testing.T) {
	httpapiEnv(t)
	stubLibrary(t)

	root := t.TempDir()
	albumDir := filepath.Join(root, "歌手", "专辑")
	missing := filepath.Join(albumDir, "缺失.flac")
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["music_dirs"] = []interface{}{root}
		return nil
	}); err != nil {
		t.Fatalf("写配置失败：%v", err)
	}
	waitDirCheckIdle(t)
	tid := scan.TrackID(missing)
	if err := saveHTTPTestTracks([]map[string]any{{
		"id": tid, "name": "缺失.flac", "path": missing, "album_dir": albumDir,
	}}, nil); err != nil {
		t.Fatalf("造曲库失败：%v", err)
	}
	t.Cleanup(func() {
		_ = store.UpdateTracksChange(func(_ map[string]model.Track, ch *store.Change) { ch.DelTrack(tid) })
	})
	mockACL(t, nil, true)

	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, viewerGetRequest("/api/audio?track="+url.QueryEscape(tid)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("访客播放缺失文件应 404，实际 %d：%s", rec.Code, rec.Body.String())
	}
	raw := rec.Body.String()
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("错误响应应为 JSON：%v", err)
	}
	if body["code"] != "audio_path_stale_viewer" {
		t.Fatalf("code 应为 audio_path_stale_viewer：%v", body)
	}
	if _, ok := body["params"]; ok {
		t.Fatalf("访客错误响应不应带 params 诊断路径：%v", body)
	}
	for _, field := range []string{"error", "message"} {
		msg := core.Str(body[field])
		if strings.Contains(msg, root) || strings.Contains(msg, filepath.ToSlash(root)) ||
			strings.Contains(msg, "缺失.flac") || strings.Contains(raw, "缺失.flac") {
			t.Fatalf("访客错误响应泄露路径（%s=%q）：%s", field, msg, raw)
		}
	}

	// 管理员仍保留绝对路径用于权限排障。
	admin := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(admin, newAdminRequest(http.MethodGet, "/api/audio?track="+url.QueryEscape(tid), ""))
	if admin.Code != http.StatusNotFound {
		t.Fatalf("管理员播放缺失文件应 404，实际 %d：%s", admin.Code, admin.Body.String())
	}
	var adminBody map[string]interface{}
	if err := json.Unmarshal(admin.Body.Bytes(), &adminBody); err != nil {
		t.Fatalf("管理员错误响应应为 JSON：%v", err)
	}
	params, _ := adminBody["params"].(map[string]interface{})
	if core.Str(params["path"]) != missing {
		t.Fatalf("管理员错误响应应保留 path，实际 %v", adminBody)
	}
}

// 访客对无 ACL 授权的目录枚举 CUE：目录边界通过后仍须按逐用户 ACL 拦截，
// 不能只靠 SafeInside 白名单就放出文件名/专辑/艺人等元数据。
func TestCueListDeniesViewerWithoutACL(t *testing.T) {
	httpapiEnv(t)
	stubLibrary(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "专辑.cue"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["music_dirs"] = []interface{}{root}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	waitDirCheckIdle(t)
	// 共享授权根指向另一个目录，root 不在授权范围内，checkUserACL 兜底 false → 拒绝。
	mockACL(t, []string{t.TempDir()}, false)

	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, viewerGetRequest("/api/cue/list?dir="+url.QueryEscape(root)))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("访客对无 ACL 目录枚举 CUE 应 403，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("错误响应应为 JSON：%v", err)
	}
	if core.Str(body["code"]) != "cue_dir_access_denied" {
		t.Fatalf("错误码应为 cue_dir_access_denied：%v", body)
	}
}

// 备注脱敏必须跨平台：含空格的目录不能被空格切成两段后留下目录名；
// Windows 路径在 Linux 上取 Base 不能原样返回（生产 NAS 是 Linux）。
func TestMaskViewerNoteTextCrossPlatform(t *testing.T) {
	r := viewerGetRequest("/api/intake/recent")

	// 含空格：只剩文件名，目录片段不能出现。
	spaceNote := "歌词没复制过去：/vol1/My Music/Adele/secret.lrc"
	if got := maskViewerNoteText(r, spaceNote); strings.Contains(got, "My Music") || !strings.HasSuffix(got, "secret.lrc") {
		t.Fatalf("含空格路径脱敏不完整：%q", got)
	}

	// Windows 路径在 Linux 语义下也要取到文件名。
	winNote := `标签写回失败：C:\Music\Adele\secret.flac`
	if got := maskViewerNoteText(r, winNote); strings.Contains(got, `Music`) || !strings.HasSuffix(got, "secret.flac") {
		t.Fatalf("Windows 路径脱敏不完整：%q", got)
	}

	// UNC 同样要收成文件名。
	uncNote := `备份失败：\\nas\share\secret.bak`
	if got := maskViewerNoteText(r, uncNote); strings.Contains(got, "share") || !strings.HasSuffix(got, "secret.bak") {
		t.Fatalf("UNC 路径脱敏不完整：%q", got)
	}

	// 普通备注不能被当成路径改写，URL 也不能被吃掉路径部分。
	plain := "下载完成 3 首，跳过 1 首"
	if got := maskViewerNoteText(r, plain); got != plain {
		t.Fatalf("普通备注被改写：%q -> %q", plain, got)
	}
	withURL := "连通性失败：https://example.com/api/v1/ping 返回 404"
	if got := maskViewerNoteText(r, withURL); got != withURL {
		t.Fatalf("URL 被误当路径改写：%q -> %q", withURL, got)
	}

	// 数字里的斜杠不是路径：`320/44100`、`3/4` 必须原样保留。
	for _, numeric := range []string{"码率 320/44100 正常", "比例 3/4 拍，时长 4:05/5:12"} {
		if got := maskViewerNoteText(r, numeric); got != numeric {
			t.Fatalf("数字斜杠被误当路径改写：%q -> %q", numeric, got)
		}
	}

	// 中文紧贴路径必须脱敏：前导汉字不能把整段路径漏出去。
	hanNote := "见/vol1/1000/欧美/secret/01.flac 不存在"
	if got := maskViewerNoteText(r, hanNote); strings.Contains(got, "vol1") || !strings.HasSuffix(got, "01.flac 不存在") {
		t.Fatalf("汉字前缀路径脱敏不完整：%q", got)
	}

	// 管理员原样保留。
	if got := maskViewerNoteText(newAdminRequest(http.MethodGet, "/api/intake/recent", ""), spaceNote); got != spaceNote {
		t.Fatalf("管理员备注应原样返回：%q", got)
	}
}

// 具名切片参数也必须递归脱敏，不能落进 default 原样返回路径。
func TestMaskViewerParamValueNamedSlices(t *testing.T) {
	r := viewerGetRequest("/api/intake/recent")
	got := maskViewerParamValue(r, "path", []string{"/vol1/My Music/secret.flac", "/vol1/My Music/other.lrc"})
	list, ok := got.([]string)
	if !ok || len(list) != 2 {
		t.Fatalf("[]string 应保留类型与长度，实际 %#v", got)
	}
	for _, item := range list {
		if strings.Contains(item, "My Music") || strings.Contains(item, "vol1") || !strings.HasSuffix(item, filepath.Ext(item)) {
			t.Fatalf("[]string 路径脱敏不完整：%q", item)
		}
	}
	notes := []model.NoteParams{{"path": "/vol1/My Music/secret.flac"}}
	got = maskViewerParamValue(r, "items", notes)
	masked, ok := got.([]model.NoteParams)
	if !ok || len(masked) != 1 {
		t.Fatalf("[]model.NoteParams 应保留类型与长度，实际 %#v", got)
	}
	if p := core.Str(masked[0]["path"]); strings.Contains(p, "My Music") || strings.Contains(p, "vol1") {
		t.Fatalf("[]model.NoteParams 路径脱敏不完整：%q", p)
	}
}

// pathBaseName 是跨平台取文件名的唯一口径：Windows 分隔符必须先归一。
func TestPathBaseNameNormalizesSeparators(t *testing.T) {
	cases := map[string]string{
		`C:\Music\Adele\secret.lrc`: "secret.lrc",
		`\\nas\share\secret.bak`:    "secret.bak",
		"/vol1/My Music/secret.lrc": "secret.lrc",
		"/vol1/My Music/":           "My Music",
		"":                          "",
		"/":                         "/",
		"only.lrc":                  "only.lrc",
	}
	for in, want := range cases {
		if got := pathBaseName(in); got != want {
			t.Fatalf("pathBaseName(%q) = %q，期望 %q", in, got, want)
		}
	}
}

func TestIntakeItemViewerMasksTrackIssues(t *testing.T) {
	root := t.TempDir()
	dst := filepath.Join(root, "歌手", "专辑", "歌.mp3")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	tracks := map[string]model.Track{
		dst: codec.TrackFromObj(map[string]any{
			"id": "t1",
			"issues": []interface{}{
				map[string]any{"label": "歌词路径", "extra": map[string]any{"target_lrc": filepath.Join(root, "歌手", "专辑", "歌.lrc")}},
			},
		}),
	}
	e := intake.Entry{ID: "e1", Source: intake.SourceAuto, Src: dst, Dst: dst, Status: intake.StatusPlaced}
	viewerReq := viewerGetRequest("/api/intake/recent")
	viewerItem := app.New().Intake.BuildItem(e, nil, tracks, GatewayViewer(viewerReq))
	if viewerItem.Issues == nil {
		t.Fatal("访客条目应带 issues 字段")
	}
	issueRaw, _ := json.Marshal(*viewerItem.Issues)
	text := string(issueRaw)
	if strings.Contains(text, root) || strings.Contains(text, filepath.ToSlash(root)) {
		t.Fatalf("访客的最近入库 issues 仍泄露绝对路径：%q", text)
	}
	if !strings.Contains(text, "歌.lrc") {
		t.Fatalf("脱敏后应保留文件名：%q", text)
	}
}
