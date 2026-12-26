package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 首次直接访问曲库分页时也必须先迁移旧 JSON，不能只建空表就返回空页。
func TestTrackPageFirstCallMigratesJSON(t *testing.T) {
	withRepo(t, "")
	writeJSONFile(t, dbFile, `{"tracks":{"x":{"id":"x","title":"歌"}},"albums":{},"album_meta":{}}`)
	res, err := TrackPage(TrackPageQuery{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("首次分页失败：%v", err)
	}
	if res.Total != 1 || len(res.Tracks) != 1 {
		t.Fatalf("首次分页应读到迁移后的曲目：total=%d tracks=%d", res.Total, len(res.Tracks))
	}
	if _, jerr := os.Stat(dbFile); !os.IsNotExist(jerr) {
		t.Fatalf("迁移后 tracks.json 应改名留档：%v", jerr)
	}
}

// 旧 bug 已留下空 SQLite 和未迁移 tracks.json 时，Load 也要补迁移，
// 不能继续读空库让旧曲目在界面上消失。
func TestLoadMigratesWhenSQLiteIsEmptyAndJSONPending(t *testing.T) {
	dir := withRepo(t, "")
	repo := activeRepo()
	if err := repo.Save(nil, emptyLibrary()); err != nil {
		t.Fatalf("预建空库失败：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "tracks.sqlite")); err != nil {
		t.Fatalf("应已预建 sqlite：%v", err)
	}
	writeJSONFile(t, dbFile, `{"tracks":{"y":{"id":"y","title":"旧歌"}},"albums":{},"album_meta":{}}`)
	ResetRepo()
	lib, err := activeRepo().Load()
	if err != nil {
		t.Fatalf("空库应补迁移：%v", err)
	}
	if _, ok := lib.Tracks["y"]; !ok || len(lib.Tracks) != 1 {
		t.Fatalf("空库补迁移丢了旧曲目：%+v", lib.Tracks)
	}
}

// 单行扩展 JSON 损坏只跳过该行，不能把整库判成损坏/进入写保护。
func TestLoadSkipsSingleCorruptRow(t *testing.T) {
	dir := t.TempDir()
	repo := &sqliteRepo{path: filepath.Join(dir, "tracks.sqlite"), jsonPath: filepath.Join(dir, "tracks.json")}
	lib := model.LibraryFromObj(map[string]any{
		"tracks": map[string]any{
			"a": map[string]any{"id": "a", "title": "好曲目"},
			"b": map[string]any{"id": "b", "title": "坏记录"},
		},
		"albums": map[string]any{
			"good": map[string]any{"id": "good", "name": "好专辑"},
			"bad":  map[string]any{"id": "bad", "name": "坏专辑"},
		},
		"album_meta": map[string]any{},
	})
	if err := repo.Save(nil, lib); err != nil {
		t.Fatalf("写入测试库失败：%v", err)
	}
	db, err := sql.Open("sqlite", repo.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE tracks SET extra_json='{bad' WHERE tkey='b'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE albums SET json='{bad' WHERE k='bad'`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	pageRepo := &sqliteRepo{path: repo.path, jsonPath: repo.jsonPath}
	loaded, err := pageRepo.Load()
	if err != nil {
		t.Fatalf("单行坏 JSON 不应导致整库读取失败（ErrRepoCorrupt）：%v", err)
	}
	if _, ok := loaded.Tracks["a"]; !ok || len(loaded.Tracks) != 1 {
		t.Fatalf("好曲目应保留、坏行应跳过：%+v", loaded.Tracks)
	}
	if _, ok := loaded.Albums["good"]; !ok || len(loaded.Albums) != 1 {
		t.Fatalf("好专辑应保留、坏行应跳过：%+v", loaded.Albums)
	}
	page, err := pageRepo.queryTrackPage(TrackPageQuery{Page: 1, PageSize: 50})
	if err != nil {
		t.Fatalf("分页查询遇到单个坏行不应整页失败：%v", err)
	}
	if len(page.Tracks) != 1 || page.Tracks[0].ID != "a" {
		t.Fatalf("分页查询应跳过坏行并返回好曲目：%+v", page.Tracks)
	}
	if page.Skipped != 1 {
		t.Fatalf("分页应报告跳过的坏行数，实际 %d", page.Skipped)
	}
	if page.HasMore {
		t.Fatal("跳过的坏行不能让最后一页误判为还有下一页")
	}
}

// 非空但全部非法的分类/地区表不能把旧配置清空；真正保存空表仍可清空。
func TestConfigPatchAllInvalidKeepsOldTables(t *testing.T) {
	cfg := defaultConfig()
	org := cfg["organize"].(Obj)
	reg := org["regions"].(Obj)
	reg["map"] = Obj{"CN": "华语"}
	reg["dirs"] = Obj{"华语": "中文"}

	patch := SanitizeConfigPatch(Obj{"organize": Obj{
		"categories": []interface{}{
			Obj{"dir": "../越界"},
			Obj{"dir": "a/b"},
		},
		"regions": Obj{
			"map":  Obj{"C/1": "华语"},
			"dirs": Obj{"华语": "a/b"},
		},
	}})
	got := MergeObj(cfg, patch)
	gotOrg := got["organize"].(Obj)
	if cats, ok := gotOrg["categories"].([]interface{}); !ok || len(cats) == 0 {
		t.Fatalf("全部非法的 categories 不应清空旧分类：%#v", gotOrg["categories"])
	}
	gotReg := gotOrg["regions"].(Obj)
	if m := gotReg["map"].(Obj); m["CN"] != "华语" {
		t.Fatalf("全部非法的 map 不应清空旧映射：%#v", m)
	}
	if d := gotReg["dirs"].(Obj); d["华语"] != "中文" {
		t.Fatalf("全部非法的 dirs 不应清空旧目录映射：%#v", d)
	}

	clear := SanitizeConfigPatch(Obj{"organize": Obj{"regions": Obj{"map": Obj{}, "map_explicit": true}}})
	cleared := MergeObj(cfg, clear)
	clearedMap := cleared["organize"].(Obj)["regions"].(Obj)["map"].(Obj)
	if len(clearedMap) != 0 {
		t.Fatalf("用户主动保存空 map 应允许清空：%#v", clearedMap)
	}
}

// 被截断/残缺的哈希字符串必须 fail-closed，不能落到明文比较分支。
func TestVerifyPasswordTruncatedHashFailsClosed(t *testing.T) {
	for _, stored := range []string{
		"pbkdf2-hmac-sha256$600000$abcd",
		"pbkdf2-hmac-sha256$",
		"iter-sha256$120000$abcd",
		"pbkdf2-sha256$broken",
	} {
		if verifyPassword(stored, stored) {
			t.Fatalf("残缺哈希值不应按明文匹配通过：%q", stored)
		}
	}
	if !verifyPassword("legacy-plain", "legacy-plain") {
		t.Fatal("真正的老明文密码仍应允许登录")
	}
	if !verifyPassword(hashPassword("s3cret"), "s3cret") {
		t.Fatal("正常 PBKDF2 哈希应校验通过")
	}
}
