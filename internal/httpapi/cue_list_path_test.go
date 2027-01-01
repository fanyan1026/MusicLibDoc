package httpapi

// CUE 列表接口的路径测试。
//
// 这个接口决定「哪些 cue 能被前端看到、整轨文件配不配得上」：目录白名单写松
// 会把库外目录暴露出去，写紧会把最常见的「cue 躺在待整理目录」挡掉。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 待整理目录里的 cue：要能解析出专辑/艺人/曲目数，并给出可分割的整轨候选。
func TestCueListParsesInbox(t *testing.T) {
	env := setupIntakeEnv(t, false)
	if err := os.WriteFile(filepath.Join(env.inbox, "整轨.flac"), []byte("fLaC"), 0o644); err != nil {
		t.Fatal(err)
	}
	cueText := "REM GENRE Pop\n" +
		"PERFORMER \"歌手A\"\n" +
		"TITLE \"专辑B\"\n" +
		"FILE \"整轨.flac\" WAVE\n" +
		"  TRACK 01 AUDIO\n    TITLE \"第一首\"\n    PERFORMER \"歌手A\"\n    INDEX 01 00:00:00\n" +
		"  TRACK 02 AUDIO\n    TITLE \"第二首\"\n    INDEX 01 03:00:00\n"
	if err := os.WriteFile(filepath.Join(env.inbox, "专辑.cue"), []byte(cueText), 0o644); err != nil {
		t.Fatal(err)
	}

	rec := serveAdmin(t, "GET", "/api/cue/list", "")
	if rec.Code != 200 {
		t.Fatalf("cue 列表应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("应返回 JSON：%v", err)
	}
	items, _ := body["items"].([]interface{})
	if len(items) != 1 {
		t.Fatalf("应列出 1 个 cue：%v", body)
	}
	it, _ := items[0].(map[string]interface{})
	if it["name"] != "专辑.cue" || it["album"] != "专辑B" || it["artist"] != "歌手A" {
		t.Fatalf("解析字段不符：%v", it)
	}
	if core.NumOr(it["tracks"], 0) != 2 {
		t.Fatalf("曲目数应为 2：%v", it)
	}
	if it["multi"] == true || it["mode"] != "split" {
		t.Fatalf("整轨 cue 应走分割模式：%v", it)
	}
	// 整轨文件必须被识别出来，否则前端没法提交分割。
	if core.Str(it["audio"]) == "" {
		t.Fatalf("应给出候选整轨文件：%v", it)
	}

	// 显式传 dir（库内其它目录）也要能列。
	rec = serveAdmin(t, "GET", "/api/cue/list?dir="+env.inbox, "")
	if rec.Code != 200 {
		t.Fatalf("显式 dir 应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
}

// 一轨一文件走补标签模式：缺 FILE 时逐条报错，files 仍输出空数组而不是 null。
func TestCueListTagModeKeepsEmptyFilesArray(t *testing.T) {
	env := setupIntakeEnv(t, false)
	cueText := "PERFORMER \"歌手A\"\nTITLE \"单曲\"\nFILE \"missing.flac\" WAVE\n" +
		"  TRACK 01 AUDIO\n    TITLE \"唯一一首\"\n    INDEX 01 00:00:00\n"
	if err := os.WriteFile(filepath.Join(env.inbox, "单曲.cue"), []byte(cueText), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := serveAdmin(t, "GET", "/api/cue/list", "")
	if rec.Code != 200 {
		t.Fatalf("cue 列表应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("应返回 JSON：%v", err)
	}
	items, _ := body["items"].([]interface{})
	if len(items) != 1 {
		t.Fatalf("应列出 1 个 cue：%v", body)
	}
	it, _ := items[0].(map[string]interface{})
	if it["multi"] != true || it["mode"] != "tag" || it["error_code"] != "cue_files_missing" {
		t.Fatalf("单曲 cue 应走补标签并报缺文件：%v", it)
	}
	if files, ok := it["files"].([]interface{}); !ok || len(files) != 0 {
		t.Fatalf("files 应输出空数组：%v", it["files"])
	}
}

// 坏 cue 不能整体失败：逐条给出 error_code，其余 cue 照常列出。
func TestCueListReportsParseError(t *testing.T) {
	env := setupIntakeEnv(t, false)
	if err := os.WriteFile(filepath.Join(env.inbox, "坏.cue"), []byte("这不是 cue"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := serveAdmin(t, "GET", "/api/cue/list", "")
	if rec.Code != 200 {
		t.Fatalf("坏 cue 不应让接口失败，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("应返回 JSON：%v", err)
	}
	items, _ := body["items"].([]interface{})
	if len(items) != 1 {
		t.Fatalf("坏 cue 也应出现在列表里：%v", body)
	}
	it, _ := items[0].(map[string]interface{})
	if it["error_code"] != "cue_parse_failed" || core.Str(it["error"]) == "" {
		t.Fatalf("应逐条报解析失败：%v", it)
	}
}

// 目录参数的三个失败分支：没配置、库外、不存在。
func TestCueListDirGuards(t *testing.T) {
	setupIntakeEnv(t, false)
	// 没有待整理目录且不带 dir。
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["organize"] = map[string]any{"root": "", "inbox": ""}
		cfg["music_dirs"] = []interface{}{}
		return nil
	}); err != nil {
		t.Fatalf("写配置失败：%v", err)
	}
	rec := serveAdmin(t, "GET", "/api/cue/list", "")
	if rec.Code != 400 || decodeErrCode(t, rec) != "cue_inbox_unset" {
		t.Fatalf("没有待整理目录应 400 cue_inbox_unset，实际 %d：%s", rec.Code, rec.Body.String())
	}

	outside := t.TempDir()
	rec = serveAdmin(t, "GET", "/api/cue/list?dir="+outside, "")
	if rec.Code != 403 || decodeErrCode(t, rec) != "cue_dir_outside_library" {
		t.Fatalf("库外目录应 403，实际 %d：%s", rec.Code, rec.Body.String())
	}

	// 库内但不存在：要 400 并带上具体目录，方便用户改配置。
	root := t.TempDir()
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["music_dirs"] = []interface{}{root}
		return nil
	}); err != nil {
		t.Fatalf("写配置失败：%v", err)
	}
	waitDirCheckIdle(t)
	gone := filepath.Join(root, "不存在")
	rec = serveAdmin(t, "GET", "/api/cue/list?dir="+gone, "")
	if rec.Code != 400 || decodeErrCode(t, rec) != "cue_dir_not_found" {
		t.Fatalf("不存在的目录应 400 cue_dir_not_found，实际 %d：%s", rec.Code, rec.Body.String())
	}
}
