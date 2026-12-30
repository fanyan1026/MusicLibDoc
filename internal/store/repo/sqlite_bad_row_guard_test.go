package repo

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 加载时跳过坏行后，全量重写必须被拒，否则清空四张表会把坏行永久删掉。
func TestSaveAllRefusedAfterSkippedBadRow(t *testing.T) {
	repo := seedPageTestRepo(t)
	db, err := sql.Open("sqlite", repo.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE tracks SET extra_json='{bad' WHERE tkey='k2'`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	loadedRepo := &sqliteRepo{path: repo.path, jsonPath: filepath.Join(filepath.Dir(repo.path), "tracks.json")}
	lib, err := loadedRepo.Load()
	if err != nil {
		t.Fatalf("加载坏行应跳过而不是失败：%v", err)
	}
	if len(lib.Tracks) != 4 {
		t.Fatalf("应加载 4 首正常曲目，实际 %d", len(lib.Tracks))
	}
	if err := loadedRepo.Save(nil, lib); err == nil || !strings.Contains(err.Error(), "损坏记录") {
		t.Fatalf("存在跳过行时全量重写应返回明确错误，实际：%v", err)
	}

	db, err = sql.Open("sqlite", repo.path)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM tracks`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if n != 5 {
		t.Fatalf("被拒绝后原始 5 行（含坏行）必须原样保留，实际 %d", n)
	}
}

// 存在跳过坏行时，SaveChange 里的 DropTables 也必须被拒，不能借清表绕过损坏行保护。
func TestSaveChangeDropTableRefusedAfterSkippedBadRow(t *testing.T) {
	repo := seedPageTestRepo(t)
	db, err := sql.Open("sqlite", repo.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO album_meta(k,json) VALUES('bad-meta','{broken')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	loadedRepo := &sqliteRepo{path: repo.path, jsonPath: filepath.Join(filepath.Dir(repo.path), "tracks.json")}
	if _, err := loadedRepo.Load(); err != nil {
		t.Fatalf("加载坏行应跳过而不是失败：%v", err)
	}
	if loadedRepo.loadSkipped == 0 {
		t.Fatal("应记录到被跳过的损坏行")
	}
	ch := &Change{}
	ch.DropTable("album_meta")
	if err := loadedRepo.SaveChange(nil, ch); err == nil || !strings.Contains(err.Error(), "损坏记录") {
		t.Fatalf("存在跳过行时 DropTable 应返回明确错误，实际：%v", err)
	}

	db, err = sql.Open("sqlite", repo.path)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM album_meta`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if n != 1 {
		t.Fatalf("被拒绝后 album_meta 原始 1 行（含坏行）必须保留，实际 %d", n)
	}
}

// 正常读取后没有跳过坏行，全量重写应继续可用。
func TestSaveAllAllowedAfterCleanLoad(t *testing.T) {
	repo := seedPageTestRepo(t)
	reload := &sqliteRepo{path: repo.path, jsonPath: filepath.Join(filepath.Dir(repo.path), "tracks.json")}
	lib, err := reload.Load()
	if err != nil {
		t.Fatal(err)
	}
	lib.Tracks = map[string]model.Track{}
	if err := reload.Save(nil, lib); err != nil {
		t.Fatalf("无跳过行时全量重写不应被拦：%v", err)
	}
}
