package httpapi

// 歌词编辑三个写接口的契约：/api/lrc/edit 读、/api/lrc/save 覆盖写、
// /api/lrc/offset 整体偏移。它们直接改磁盘上的 .lrc，是「一按就改坏数据」的入口，
// 覆盖预检不写盘、空文本拒绝、越界偏移拒绝、偏移折算后落库
// 这几条路径。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// lrcFixture 造一首曲目：音频文件必有，歌词按 lrc 是否为空决定。
func lrcFixture(t *testing.T, name, lrc string) (trackID, dir string) {
	t.Helper()
	httpapiEnv(t)
	stubLibrary(t)
	cfg := store.LoadConfig()
	dir = t.TempDir()
	cfg["music_dirs"] = []interface{}{dir}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}
	waitDirCheckIdle(t)
	audio := filepath.Join(dir, name+".mp3")
	if err := os.WriteFile(audio, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// id 必须用扫描侧的推导值，否则 RecheckTrack 重算后会对不上。
	rec := map[string]any{"id": scan.TrackID(audio), "name": name, "path": audio}
	if lrc != "" {
		p := filepath.Join(dir, name+".lrc")
		if err := os.WriteFile(p, []byte(lrc), 0o644); err != nil {
			t.Fatal(err)
		}
		rec["lrc_path"] = p
	}
	if err := saveHTTPTestTracks([]map[string]any{rec}, nil); err != nil {
		t.Fatalf("造曲库失败：%v", err)
	}
	// 内存曲库跨用例共享：用例结束后删掉，避免后面按曲目遍历的任务
	// （地区识别等）在这些临时路径上多做一轮网络查询。
	t.Cleanup(func() {
		_ = store.UpdateTracksChange(func(_ map[string]model.Track, ch *store.Change) { ch.DelTrack(core.Str(rec["id"])) })
	})
	return core.Str(rec["id"]), dir
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应应为 JSON：%q", rec.Body.String())
	}
	return body
}

// /api/lrc/save：预检只回结果不写盘，真写才落文件与 lrc_path。
func TestLrcSaveDryRunThenCommit(t *testing.T) {
	tid, dir := lrcFixture(t, "save", "")
	lrcPath := filepath.Join(dir, "save.lrc")

	rec := serveAdmin(t, http.MethodPost, "/api/lrc/save", postJSONBody(t, map[string]any{
		"id": tid, "text": "[00:01.00]hello\n[00:02.00]world\n",
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("默认预检应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if core.Str(body["message_code"]) != "lyrics_dry_run_precheck" || body["dry_run"] != true {
		t.Fatalf("不传 dry_run 必须按预检回：%v", body)
	}
	if core.NumOr(body["lines"], -1) != 2 {
		t.Fatalf("应回时间轴行数：%v", body)
	}
	if _, err := os.Stat(lrcPath); err == nil {
		t.Fatal("预检不该写出 .lrc")
	}

	rec = serveAdmin(t, http.MethodPost, "/api/lrc/save", postJSONBody(t, map[string]any{
		"id": tid, "text": "[00:01.00]hello\n[00:02.00]world\n", "dry_run": false,
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("真写应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body = decodeBody(t, rec)
	if core.Str(body["message_code"]) != "lyrics_saved" || body["dry_run"] != false {
		t.Fatalf("真写的 code 不对：%v", body)
	}
	raw, err := os.ReadFile(lrcPath)
	if err != nil {
		t.Fatalf("歌词文件没落盘：%v", err)
	}
	if !strings.Contains(string(raw), "hello") {
		t.Fatalf("歌词内容不对：%q", raw)
	}
	got := httpTestTrackObj(tid)
	if core.Str(got["lrc_path"]) != lrcPath {
		t.Fatalf("lrc_path 没落库：%v", got["lrc_path"])
	}
	if editedAt(got) <= 0 {
		t.Fatalf("手动保存应记 edited_at：%v", got["edited_at"])
	}
}

// 空文本、未知曲目、坏请求体都要拿到稳定 code，不能写出 0 字节 .lrc。
func TestLrcSaveRejections(t *testing.T) {
	tid, _ := lrcFixture(t, "savereject", "")

	cases := []struct {
		name string
		id   string
		text string
		want int
		code string
	}{
		{"空文本", tid, "   \n\t", http.StatusBadRequest, "lyrics_text_empty"},
		{"未知曲目", "no-such-track", "[00:01.00]x", http.StatusNotFound, "track_not_found"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := serveAdmin(t, http.MethodPost, "/api/lrc/save", postJSONBody(t, map[string]any{
				"id": c.id, "text": c.text, "dry_run": false,
			}))
			if rec.Code != c.want {
				t.Fatalf("应 %d，实际 %d：%s", c.want, rec.Code, rec.Body.String())
			}
			if got := decodeErrCode(t, rec); got != c.code {
				t.Fatalf("code=%q，应为 %q", got, c.code)
			}
		})
	}

	// 空请求体没有 id，按「曲目不存在」拒绝；请求体不是 JSON 才算坏请求。
	if rec := serveAdmin(t, http.MethodPost, "/api/lrc/save", ""); rec.Code != http.StatusNotFound ||
		decodeErrCode(t, rec) != "track_not_found" {
		t.Fatalf("空请求体应按缺 id 回 404，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if rec := serveAdmin(t, http.MethodPost, "/api/lrc/save", "{"); rec.Code != http.StatusBadRequest {
		t.Fatalf("坏 JSON 应 400，实际 %d：%s", rec.Code, rec.Body.String())
	}
}

// editedAt 读曲目上的 edited_at：进程内写的是 int64，core.NumOr 只认 float64/int，
// 所以这里自己按类型取值（接口序列化后前端拿到的是 JSON number，不受影响）。
func editedAt(rec map[string]any) int64 {
	switch v := rec["edited_at"].(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	}
	return 0
}

// /api/lrc/edit：读回正文、统计坏行，访客看不到磁盘路径（由 GatewayViewer 摘掉）。
func TestLrcEditReadsTextAndStats(t *testing.T) {
	lrc := "[00:01.00]第一行\n[00:02.00]第二行\n坏行\ufffd\n"
	tid, _ := lrcFixture(t, "edit", lrc)

	rec := serveAdmin(t, http.MethodGet, "/api/lrc/edit?track_id="+tid, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if !strings.Contains(core.Str(body["text"]), "第一行") {
		t.Fatalf("应回歌词正文：%v", body["text"])
	}
	stats, _ := body["stats"].(map[string]any)
	if stats == nil || core.NumOr(stats["lines"], -1) != 2 {
		t.Fatalf("时间轴行数统计不对：%v", body["stats"])
	}
	if core.NumOr(stats["bad_lines"], 0) != 1 {
		t.Fatalf("替换字符行应计入 bad_lines：%v", stats)
	}
	if core.Str(body["path"]) == "" {
		t.Fatalf("管理员应能拿到歌词路径：%v", body)
	}

	if rec := serveAdmin(t, http.MethodGet, "/api/lrc/edit?track_id=missing", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("未知曲目应 404，实际 %d", rec.Code)
	}
}

// /api/lrc/offset：把偏移折进时间戳并落库；越界/无时间轴/非法参数逐条拒绝。
func TestLrcOffsetFoldsAndGuards(t *testing.T) {
	lrc := "[00:01.00]a\n[00:02.00]b\n[00:03.00]c\n"
	tid, dir := lrcFixture(t, "offset", lrc)
	lrcPath := filepath.Join(dir, "offset.lrc")

	rec := serveAdmin(t, http.MethodPost, "/api/lrc/offset", postJSONBody(t, map[string]any{
		"id": tid, "offset_ms": float64(500),
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("正常偏移应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if core.Str(body["message_code"]) != "lyrics_offset_saved" || body["folded"] != true {
		t.Fatalf("偏移保存的响应不对：%v", body)
	}
	// 时长没探测到时只校验下界，必须给出明确警告而不是假装校验过上界。
	if core.Str(body["warning_code"]) != "lyrics_offset_upper_unknown" {
		t.Fatalf("时长未知时应警告上界无法校验：%v", body)
	}
	raw, err := os.ReadFile(lrcPath)
	if err != nil {
		t.Fatalf("读歌词失败：%v", err)
	}
	if !strings.Contains(string(raw), "[00:01.50]") {
		t.Fatalf("时间戳没折算：%q", raw)
	}
	if got := httpTestTrackObj(tid); editedAt(got) <= 0 {
		t.Fatalf("偏移也算手动改动，应记 edited_at：%v", got["edited_at"])
	}

	// 上界：给了时长之后，往后推太多要拒绝。必须在换音乐目录之前做，
	// 因为下面重新造 fixture 会把配置里的 music_dirs 换掉，旧曲目会变成库外路径。
	cur := httpTestTrackObj(tid)
	cur["duration"] = float64(4)
	if err := saveHTTPTestTracks([]map[string]any{cur}, nil); err != nil {
		t.Fatal(err)
	}
	rec = serveAdmin(t, http.MethodPost, "/api/lrc/offset", postJSONBody(t, map[string]any{
		"id": tid, "offset_ms": float64(30000),
	}))
	if rec.Code != http.StatusBadRequest || decodeErrCode(t, rec) != "lyrics_offset_infeasible" {
		t.Fatalf("超过时长应 400 infeasible，实际 %d：%s", rec.Code, rec.Body.String())
	}

	// 越界（下界）：换一份没被偏移过的歌词，第一条 1 秒，往前推 1.5 秒会出负数。
	lowerID, _ := lrcFixture(t, "offsetlower", lrc)
	rec = serveAdmin(t, http.MethodPost, "/api/lrc/offset", postJSONBody(t, map[string]any{
		"id": lowerID, "offset_ms": float64(-1500),
	}))
	if rec.Code != http.StatusBadRequest || decodeErrCode(t, rec) != "lyrics_offset_infeasible" {
		t.Fatalf("越界偏移应 400 infeasible，实际 %d：%s", rec.Code, rec.Body.String())
	}

	// 参数形态：非整数 / 超出接口上限。
	for _, v := range []interface{}{1.5, float64(4000000)} {
		rec = serveAdmin(t, http.MethodPost, "/api/lrc/offset", postJSONBody(t, map[string]any{
			"id": tid, "offset_ms": v,
		}))
		if rec.Code != http.StatusBadRequest || decodeErrCode(t, rec) != "lyrics_offset_invalid" {
			t.Fatalf("offset_ms=%v 应 400 invalid，实际 %d：%s", v, rec.Code, rec.Body.String())
		}
	}
}

// dry_run 等布尔字段只接受 JSON bool：字符串 "true" 不能静默变成 false
// 把预检变成真实写盘。
func TestLrcSaveRejectsNonBoolDryRun(t *testing.T) {
	tid, dir := lrcFixture(t, "strict", "[00:01.00]old\n")
	lrcPath := filepath.Join(dir, "strict.lrc")
	before, _ := os.ReadFile(lrcPath)
	rec := serveAdmin(t, http.MethodPost, "/api/lrc/save", postJSONBody(t, map[string]any{
		"id": tid, "text": "[00:02.00]new\n", "dry_run": "true",
	}))
	if rec.Code != http.StatusBadRequest || decodeErrCode(t, rec) != "invalid_bool_field" {
		t.Fatalf("字符串 dry_run 应 400 invalid_bool_field，实际 %d：%s", rec.Code, rec.Body.String())
	}
	after, _ := os.ReadFile(lrcPath)
	if string(after) != string(before) {
		t.Fatalf("非法布尔字段不应写盘：%q", after)
	}
}

// 带 [offset:500] 的歌词：请求 +200 应把生效时间从 1.5 推到 1.7（总偏移 +700），
// 而不是当成绝对 200ms 把歌词往前挪 300ms；offset_ms=0 不写盘并返回明确错误。
func TestLrcOffsetExistingTagDeltaAndZeroNoWrite(t *testing.T) {
	tid, dir := lrcFixture(t, "tagged", "[offset:500]\n[00:01.00]a\n[00:03.00]b\n")
	lrcPath := filepath.Join(dir, "tagged.lrc")
	rec := serveAdmin(t, http.MethodPost, "/api/lrc/offset", postJSONBody(t, map[string]any{
		"id": tid, "offset_ms": float64(200),
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("已有 offset 再偏移应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	raw, err := os.ReadFile(lrcPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(strings.ToLower(text), "[offset:") || !strings.Contains(text, "[00:01.70]a") || !strings.Contains(text, "[00:03.70]b") {
		t.Fatalf("已有 offset 应叠加本次增量后折叠：%q", text)
	}

	before := append([]byte(nil), raw...)
	rec = serveAdmin(t, http.MethodPost, "/api/lrc/offset", postJSONBody(t, map[string]any{
		"id": tid, "offset_ms": float64(0),
	}))
	if rec.Code != http.StatusBadRequest || decodeErrCode(t, rec) != "lyrics_offset_no_change" {
		t.Fatalf("0 偏移应 400 no_change，实际 %d：%s", rec.Code, rec.Body.String())
	}
	after, _ := os.ReadFile(lrcPath)
	if string(after) != string(before) {
		t.Fatalf("0 偏移不应改写文件：%q", after)
	}
}

// 没有时间轴、没有歌词文件的曲目不能偏移。
func TestLrcOffsetRejectsNoTimelineAndNoLyrics(t *testing.T) {
	plainID, _ := lrcFixture(t, "plain", "只有正文没有时间轴\n")
	rec := serveAdmin(t, http.MethodPost, "/api/lrc/offset", postJSONBody(t, map[string]any{
		"id": plainID, "offset_ms": float64(500),
	}))
	if rec.Code != http.StatusBadRequest || decodeErrCode(t, rec) != "lyrics_offset_no_timeline" {
		t.Fatalf("无时间轴应 400 no_timeline，实际 %d：%s", rec.Code, rec.Body.String())
	}

	noLrcID, _ := lrcFixture(t, "nolrc", "")
	rec = serveAdmin(t, http.MethodPost, "/api/lrc/offset", postJSONBody(t, map[string]any{
		"id": noLrcID, "offset_ms": float64(500),
	}))
	if rec.Code != http.StatusBadRequest || decodeErrCode(t, rec) != "track_lyrics_missing" {
		t.Fatalf("没有歌词文件应 400 track_lyrics_missing，实际 %d：%s", rec.Code, rec.Body.String())
	}
}
