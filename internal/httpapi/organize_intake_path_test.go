package httpapi

// 整理预览 / 手动入库 / 入库账本接口的路径测试。
//
// 这条链路是「文件真正被搬动与删除」的地方：预览的路径边界、手动入库的源范围、
// 撤销的可行条件写错，都会造成搬错目录或误删源文件。测试用临时目录里的假音频
// 驱动，不需要真实音频内容。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type intakeEnv struct {
	root  string
	inbox string
}

// setupIntakeEnv 建立「目标音乐库 + 待整理目录」的最小配置。
func setupIntakeEnv(t *testing.T, verifyIntegrity bool) intakeEnv {
	t.Helper()
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	stubLibrary(t)
	root := t.TempDir()
	inbox := t.TempDir()
	org := map[string]any{"root": root, "inbox": inbox, "verify_integrity": verifyIntegrity}
	// 完整性校验用「找不到 ffmpeg」的路径：手动入库只降级为警告，不会真跑 ffmpeg。
	org["ffmpeg_path"] = filepath.Join(t.TempDir(), "no-ffmpeg")
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["organize"] = org
		cfg["music_dirs"] = []interface{}{root}
		return nil
	}); err != nil {
		t.Fatalf("写配置失败：%v", err)
	}
	waitDirCheckIdle(t)
	return intakeEnv{root: root, inbox: inbox}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeMP3Fixture 写一个带合法 MPEG Layer III 帧头的最小 MP3 夹具。
// 手动入库/改路径会重读音频校验容器，纯文本占位会被判成「复制后读不出音频」。
func writeMP3Fixture(t *testing.T, path string) {
	t.Helper()
	body := make([]byte, 1028)
	copy(body, []byte{0xFF, 0xFB, 0x90, 0x64})
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
}

// jsonStr 把路径安全地放进 JSON 字符串字面量（Windows 反斜杠必须转义）。
func jsonStr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// 预览成功分支：目录为空时给出空清单与全 0 汇总，且明确是 dry_run。
func TestOrganizePreviewEmptyAndStyle(t *testing.T) {
	env := setupIntakeEnv(t, false)

	rec := serveAdmin(t, "GET", "/api/organize/preview", "")
	if rec.Code != 200 {
		t.Fatalf("预览应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("预览应返回 JSON：%v", err)
	}
	if body["dry_run"] != true {
		t.Fatalf("预览必须标记 dry_run：%v", body)
	}
	if items, _ := body["items"].([]interface{}); len(items) != 0 {
		t.Fatalf("空目录不应有计划项：%v", items)
	}
	sum, _ := body["summary"].(map[string]interface{})
	if sum["total"] != float64(0) || sum["truncated"] != false {
		t.Fatalf("汇总应为 0 且未截断：%v", sum)
	}
	if core.Str(body["inbox"]) != env.inbox || core.Str(body["root"]) != env.root {
		t.Fatalf("应回显当前生效目录：%v", body)
	}

	// 风格接口只读：必须 200 且带内置预设。
	rec = serveAdmin(t, "GET", "/api/organize/style", "")
	if rec.Code != 200 {
		t.Fatalf("风格接口应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var style map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &style); err != nil {
		t.Fatalf("风格接口应返回 JSON：%v", err)
	}
	presets, _ := style["presets"].([]interface{})
	if len(presets) == 0 {
		t.Fatalf("应返回内置命名风格：%v", style)
	}
}

// 目录没配置好时要 400 organize_bad_config，不能 500 也不能静默给空清单。
func TestOrganizePreviewBadConfig(t *testing.T) {
	setupIntakeEnv(t, false)
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["organize"] = map[string]any{"root": "", "inbox": ""}
		return nil
	}); err != nil {
		t.Fatalf("写配置失败：%v", err)
	}
	rec := serveAdmin(t, "GET", "/api/organize/preview", "")
	if rec.Code != 400 {
		t.Fatalf("配置缺失应 400，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "organize_bad_config" {
		t.Fatalf("code=%q，应为 organize_bad_config", code)
	}
}

// 请求没带 delete_source 时必须沿用已保存设置：默认保留源文件，用户开了删源才删。
func TestOrganizeOneHonorsSavedDeleteSource(t *testing.T) {
	env := setupIntakeEnv(t, false)
	src1 := filepath.Join(env.inbox, "保留.mp3")
	writeMP3Fixture(t, src1)
	dst1 := filepath.Join(env.root, "专辑", "保留.mp3")
	rec := postJSON(t, "/api/organize/one", `{"src":`+jsonStr(src1)+`,"dst":`+jsonStr(dst1)+`}`)
	if rec.Code != 200 {
		t.Fatalf("入库应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(src1); err != nil {
		t.Fatalf("默认应保留源文件：%v", err)
	}
	if _, err := os.Stat(dst1); err != nil {
		t.Fatalf("目标文件应存在：%v", err)
	}

	if err := store.UpdateConfig(func(cfg map[string]any) error {
		org, _ := cfg["organize"].(map[string]any)
		if org == nil {
			org = map[string]any{}
			cfg["organize"] = org
		}
		org["delete_source"] = true
		return nil
	}); err != nil {
		t.Fatalf("写配置失败：%v", err)
	}
	src2 := filepath.Join(env.inbox, "删除.mp3")
	writeMP3Fixture(t, src2)
	dst2 := filepath.Join(env.root, "专辑", "删除.mp3")
	rec = postJSON(t, "/api/organize/one", `{"src":`+jsonStr(src2)+`,"dst":`+jsonStr(dst2)+`}`)
	if rec.Code != 200 {
		t.Fatalf("入库应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(src2); !os.IsNotExist(err) {
		t.Fatalf("已开启删源时源文件应消失：%v", err)
	}
}

// 手动入库：搬文件 + 搬同名歌词 + 记账；随后能在最近入库里找到并可忽略/撤销被拒。
func TestOrganizeOneMovesFileAndRecordsLedger(t *testing.T) {
	env := setupIntakeEnv(t, true)
	src := filepath.Join(env.inbox, "歌.mp3")
	writeMP3Fixture(t, src)
	writeFile(t, filepath.Join(env.inbox, "歌.lrc"), "[00:01.00]歌词")
	dst := filepath.Join(env.root, "华语", "专辑", "歌.mp3")

	rec := postJSON(t, "/api/organize/one", `{"src":`+jsonStr(src)+`,"dst":`+jsonStr(dst)+`,"delete_source":true}`)
	if rec.Code != 200 {
		t.Fatalf("入库应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("应返回 JSON：%v", err)
	}
	if core.Str(body["status"]) != "placed" || core.Str(body["dst"]) != dst {
		t.Fatalf("应落位到目标路径：%v", body)
	}
	if core.NumOr(body["sidecars"], 0) != 1 {
		t.Fatalf("同名歌词应一同入库：%v", body)
	}
	if core.Str(body["ledger_warning"]) != "" {
		t.Fatalf("账本应写入成功：%v", body["ledger_warning"])
	}
	// 找不到 ffmpeg 时只降级为警告，人已确认的入库不能被拦。
	if core.Str(body["integrity_warning_code"]) != "integrity_ffmpeg_missing" {
		t.Fatalf("应给出缺 ffmpeg 的警告：%v", body)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("默认删源，源文件应消失：%v", err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("目标文件应存在：%v", err)
	}
	if _, err := os.Stat(filepath.Join(env.root, "华语", "专辑", "歌.lrc")); err != nil {
		t.Fatalf("歌词应跟着搬走：%v", err)
	}

	// 最近入库应能看到这条记录。
	rec = serveAdmin(t, "GET", "/api/intake/recent?limit=10", "")
	if rec.Code != 200 {
		t.Fatalf("最近入库应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var recent map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &recent); err != nil {
		t.Fatalf("应返回 JSON：%v", err)
	}
	items, _ := recent["items"].([]interface{})
	if len(items) != 1 {
		t.Fatalf("最近入库应有 1 条：%v", recent)
	}
	entry, _ := items[0].(map[string]interface{})
	id := core.Str(entry["id"])
	if id == "" || core.Str(entry["dst"]) != dst {
		t.Fatalf("账本记录字段不符：%v", entry)
	}

	// 忽略后再撤销必须被拒（409），否则会把已结案的记录再搬一次。
	rec = postJSON(t, "/api/intake/forget", `{"id":`+jsonStr(id)+`}`)
	if rec.Code != 200 {
		t.Fatalf("忽略应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	rec = postJSON(t, "/api/intake/revert", `{"id":`+jsonStr(id)+`}`)
	if rec.Code != 409 || decodeErrCode(t, rec) != "intake_record_handled" {
		t.Fatalf("已结案记录撤销应 409 intake_record_handled，实际 %d：%s", rec.Code, rec.Body.String())
	}
}

// 撤销：把文件搬回源位置，并把记录标成 reverted。
func TestIntakeRevertMovesFileBack(t *testing.T) {
	env := setupIntakeEnv(t, false)
	src := filepath.Join(env.inbox, "回滚.mp3")
	writeMP3Fixture(t, src)
	dst := filepath.Join(env.root, "专辑", "回滚.mp3")
	if rec := postJSON(t, "/api/organize/one", `{"src":`+jsonStr(src)+`,"dst":`+jsonStr(dst)+`,"delete_source":true}`); rec.Code != 200 {
		t.Fatalf("入库应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}

	led, err := intake.Default()
	if err != nil {
		t.Fatalf("账本不可用：%v", err)
	}
	rec := postJSON(t, "/api/intake/revert", `{"id":`+jsonStr(singleEntryID(t, led))+`}`)
	if rec.Code != 200 {
		t.Fatalf("撤销应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("撤销后文件应回到待整理目录：%v", err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("撤销后目标位置不应还有文件：%v", err)
	}
}

// 撤销部分成功后提示“可重试撤销”：用户重试时若原位置已有相同内容、库内副本还在，
// 应完成续作并结案，而不是 500“目标已存在”。
func TestIntakeRevertResumesAfterPartial(t *testing.T) {
	env := setupIntakeEnv(t, false)
	src := filepath.Join(env.inbox, "部分撤销.mp3")
	writeMP3Fixture(t, src)
	dst := filepath.Join(env.root, "专辑", "部分撤销.mp3")
	if rec := postJSON(t, "/api/organize/one", `{"src":`+jsonStr(src)+`,"dst":`+jsonStr(dst)+`,"delete_source":true}`); rec.Code != 200 {
		t.Fatalf("入库应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	led, err := intake.Default()
	if err != nil {
		t.Fatalf("账本不可用：%v", err)
	}
	// 模拟上次撤销已把音频写回原位置，但库内源文件尚未清理。
	data, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, data, 0o644); err != nil {
		t.Fatal(err)
	}
	rec := postJSON(t, "/api/intake/revert", `{"id":`+jsonStr(singleEntryID(t, led))+`}`)
	if rec.Code != 200 {
		t.Fatalf("部分撤销重试应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("撤销后文件应在待整理目录：%v", err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("重试后库内残留应清理：%v", err)
	}
}

func singleEntryID(t *testing.T, led *intake.Ledger) string {
	t.Helper()
	entries := led.List(0, "", "")
	if len(entries) != 1 {
		t.Fatalf("应只有 1 条账本记录，实际 %d", len(entries))
	}
	return entries[0].ID
}

// 手动入库的边界校验：源必须在允许目录内、目标必须是库内文件路径、
// 不能把同一个文件互相覆盖。
func TestOrganizeOneGuards(t *testing.T) {
	env := setupIntakeEnv(t, false)
	outside := filepath.Join(t.TempDir(), "外部.mp3")
	writeFile(t, outside, "audio")
	dst := filepath.Join(env.root, "专辑", "x.mp3")

	rec := postJSON(t, "/api/organize/one", `{"src":`+jsonStr(outside)+`,"dst":`+jsonStr(dst)+`}`)
	if rec.Code != 400 || decodeErrCode(t, rec) != "organize_source_outside_roots" {
		t.Fatalf("库外源应 400 organize_source_outside_roots，实际 %d：%s", rec.Code, rec.Body.String())
	}

	src := filepath.Join(env.inbox, "x.mp3")
	writeFile(t, src, "audio")
	rec = postJSON(t, "/api/organize/one", `{"src":`+jsonStr(src)+`,"dst":`+jsonStr(t.TempDir())+`}`)
	if rec.Code != 400 || decodeErrCode(t, rec) != "organize_target_outside_root" {
		t.Fatalf("库外目标应 400 organize_target_outside_root，实际 %d：%s", rec.Code, rec.Body.String())
	}

	// 目标路径其实是一个同名目录：必须按「目标是目录」拒绝，避免把它当文件覆盖。
	dirAsDst := filepath.Join(env.root, "x.mp3")
	if err := os.MkdirAll(dirAsDst, 0o755); err != nil {
		t.Fatal(err)
	}
	rec = postJSON(t, "/api/organize/one", `{"src":`+jsonStr(src)+`,"dst":`+jsonStr(dirAsDst)+`}`)
	if rec.Code != 400 || decodeErrCode(t, rec) != "organize_target_is_dir" {
		t.Fatalf("目标是目录应 400 organize_target_is_dir，实际 %d：%s", rec.Code, rec.Body.String())
	}

	// 源文件缺失时错误体保留 params.path；没有参数的失败不输出空 params。
	missing := filepath.Join(env.inbox, "不存在.mp3")
	rec = postJSON(t, "/api/organize/one", `{"src":`+jsonStr(missing)+`,"dst":`+jsonStr(filepath.Join(env.root, "专辑", "不存在.mp3"))+`}`)
	if rec.Code != 400 || decodeErrCode(t, rec) != "source_file_missing" {
		t.Fatalf("缺源文件应 400 source_file_missing，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var errBody struct {
		Params map[string]string `json:"params"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil {
		t.Fatalf("错误响应应为 JSON：%v", err)
	}
	if errBody.Params["path"] != missing {
		t.Fatalf("缺源文件错误应带 params.path=%q，实际 %v", missing, errBody)
	}
	rec = postJSON(t, "/api/organize/one", `{"src":`+jsonStr(src)+`,"dst":`+jsonStr(dirAsDst)+`}`)
	var dirBody map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &dirBody); err != nil {
		t.Fatalf("错误响应应为 JSON：%v", err)
	}
	if _, has := dirBody["params"]; has {
		t.Fatalf("无附加参数的失败不应输出 params：%v", dirBody)
	}
}

// 最近入库的分页/范围参数：非法值回落默认，offset 越界给空列表且 has_more=false。
func TestIntakeRecentPaging(t *testing.T) {
	env := setupIntakeEnv(t, false)
	for _, name := range []string{"a.mp3", "b.mp3", "c.mp3"} {
		src := filepath.Join(env.inbox, name)
		writeMP3Fixture(t, src)
		dst := filepath.Join(env.root, "专辑", name)
		if rec := postJSON(t, "/api/organize/one", `{"src":`+jsonStr(src)+`,"dst":`+jsonStr(dst)+`}`); rec.Code != 200 {
			t.Fatalf("%s 入库应 200，实际 %d：%s", name, rec.Code, rec.Body.String())
		}
	}

	rec := serveAdmin(t, "GET", "/api/intake/recent?limit=1", "")
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("应返回 JSON：%v", err)
	}
	if items, _ := body["items"].([]interface{}); len(items) != 1 {
		t.Fatalf("limit=1 应只回 1 条：%v", body)
	}
	if body["has_more"] != true {
		t.Fatalf("还有剩余记录时 has_more 应为 true：%v", body)
	}

	rec = serveAdmin(t, "GET", "/api/intake/recent?limit=abc&offset=-5", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("应返回 JSON：%v", err)
	}
	if items, _ := body["items"].([]interface{}); len(items) != 3 {
		t.Fatalf("非法 limit 应回落默认（3 条全部返回）：%v", body)
	}

	rec = serveAdmin(t, "GET", "/api/intake/recent?offset=99", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("应返回 JSON：%v", err)
	}
	if items, _ := body["items"].([]interface{}); len(items) != 0 || body["has_more"] != false {
		t.Fatalf("offset 越界应给空列表：%v", body)
	}

	// scope=queue：已落位未结案的记录都属于待确认队列。
	rec = serveAdmin(t, "GET", "/api/intake/recent?scope=queue", "")
	if rec.Code != 200 {
		t.Fatalf("scope=queue 应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("应返回 JSON：%v", err)
	}
	if items, _ := body["items"].([]interface{}); len(items) != 3 {
		t.Fatalf("待确认队列应有 3 条：%v", body)
	}
}

// 账本接口的失败分支：缺 id 400、找不到 404。
func TestIntakeEndpointsRejectUnknownRecords(t *testing.T) {
	setupIntakeEnv(t, false)
	if _, err := intake.Default(); err != nil {
		t.Fatalf("账本不可用：%v", err)
	}
	for _, path := range []string{"/api/intake/revert", "/api/intake/forget", "/api/intake/mark"} {
		rec := postJSON(t, path, `{}`)
		if rec.Code != 400 || decodeErrCode(t, rec) != "intake_record_id_missing" {
			t.Errorf("%s 缺 id 应 400 intake_record_id_missing，实际 %d：%s", path, rec.Code, rec.Body.String())
		}
	}
	// 移动接口要同时给 id 与新路径，缺字段的 code 与前三个不同。
	if rec := postJSON(t, "/api/intake/move", `{}`); rec.Code != 400 || decodeErrCode(t, rec) != "intake_move_fields_missing" {
		t.Errorf("/api/intake/move 缺字段应 400 intake_move_fields_missing，实际 %d：%s", rec.Code, rec.Body.String())
	}
	rec := postJSON(t, "/api/intake/revert", `{"id":"no-such-id"}`)
	if rec.Code != 404 || decodeErrCode(t, rec) != "intake_record_not_found" {
		t.Fatalf("未知记录应 404，实际 %d：%s", rec.Code, rec.Body.String())
	}
}

// 分页/来源判定的纯函数边界。
func TestIntakePageAndSourceAllowed(t *testing.T) {
	all := []intake.Entry{{ID: "1"}, {ID: "2"}, {ID: "3"}}
	if page, more := app.New().Intake.Page(all, 0, 0); len(page) != 3 || more {
		t.Fatalf("limit=0 应返回全部且无更多：%v %v", page, more)
	}
	if page, more := app.New().Intake.Page(all, 2, 5); len(page) != 1 || more {
		t.Fatalf("offset 到末尾应返回 1 条：%v %v", page, more)
	}
	if page, more := app.New().Intake.Page(all, 9, 5); len(page) != 0 || more {
		t.Fatalf("offset 越界应返回空：%v %v", page, more)
	}
	if page, more := app.New().Intake.Page(nil, 0, 5); len(page) != 0 || more {
		t.Fatalf("空集合应返回空：%v %v", page, more)
	}
	if got := app.New().Intake.AlbumKey(filepath.Join("vol", "专辑", "a.mp3")); got != "vol/专辑" {
		t.Fatalf("专辑键应为目录的斜杠形式，实际 %q", got)
	}

	base := t.TempDir()
	root := filepath.Join(base, "lib")
	inbox := filepath.Join(base, "inbox")
	other := filepath.Join(base, "other")
	inInbox := filepath.Join(inbox, "a.mp3")
	inRoot := filepath.Join(root, "a.mp3")
	inOther := filepath.Join(other, "a.mp3")
	for _, p := range []string{inInbox, inRoot, inOther} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := store.Obj{"organize": store.Obj{"inbox": inbox}}
	if !intakeSourceAllowed(cfg, root, inInbox) {
		t.Fatal("待整理目录内的源应允许")
	}
	if !intakeSourceAllowed(cfg, root, inRoot) {
		t.Fatal("库内的源应允许")
	}
	if intakeSourceAllowed(cfg, root, inOther) {
		t.Fatal("库外源必须拒绝")
	}
}

// 结构化告警参数为空时响应省略字段；有内容时保持 snake_case JSON 形状。
func TestRawParamsJSONOmitsZeroStruct(t *testing.T) {
	if raw := rawParamsJSON(intake.IntegrityParams{}); raw != nil {
		t.Fatalf("空结构体应返回 nil 以便 omitempty，实际 %s", raw)
	}
	raw := rawParamsJSON(intake.IntegrityParams{Detail: "原因"})
	if string(raw) != `{"detail":"原因"}` {
		t.Fatalf("参数 JSON 形状不符：%s", raw)
	}
}
